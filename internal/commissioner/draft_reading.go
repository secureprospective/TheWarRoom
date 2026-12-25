package commissioner

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/secureprospective/TheWarRoom/internal/engine/rookiedraft"
	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

// RawNativeDraftScope asks for one franchise's view of a draft. A season of zero asks for the next
// rookie draft, or the open startup draft if there is no rookie draft to run.
type RawNativeDraftScope struct {
	League    string    `json:"league"`
	Season    int       `json:"season"`
	Franchise string    `json:"franchise"`
	At        time.Time `json:"at"`
	// Startup asks for the league's startup draft instead of a rookie draft.
	Startup bool `json:"startup,omitempty"`
}

func (r RawNativeDraftScope) Validate() error {
	if !strings.HasPrefix(r.League, "native.") || r.League == "native." || strings.TrimSpace(r.League) != r.League ||
		r.Season < 0 || r.Season > 9999 || blank(r.Franchise) || r.At.IsZero() {
		return fmt.Errorf("choose an app league, draft season, franchise and reading time")
	}
	return nil
}

// NativeDraft is the rookie draft as a franchise sees it: the order with its owners, the picks made,
// who is on the clock until when (in the viewer's time) and the viewer's own next pick.
type NativeDraft struct {
	Corrections []Correction             `json:"corrections,omitempty"`
	League      string                   `json:"league"`
	Season      int                      `json:"season"`
	Startup     bool                     `json:"startup,omitempty"`
	Side        string                   `json:"side,omitempty"`
	Revision    int64                    `json:"revision"`
	Rules       []RuleLine               `json:"rules"`
	Owners      []DraftOwner             `json:"owners"`
	Order       []rookiedraft.RoundOrder `json:"order"`
	Words       string                   `json:"words"`
	Draft       rookiedraft.Draft        `json:"draft"`
	Next        *rookiedraft.Pick        `json:"nextOwnedPick"`
	// Closed is set once the draft is sealed. Players names every rookie the reading mentions, Available
	// lists those still undrafted, and Checkpoints are the points the commissioner may restore the draft to.
	Closed    *DraftClosed           `json:"closed"`
	Players   map[string]DraftPlayer `json:"players"`
	Available []DraftPlayer          `json:"available"`
	// Ranks orders Available the way the computer would pick: by this season's value and by dynasty
	// value. Nil when the host cannot rank (no model run and no projections).
	Ranks *DraftRanks `json:"ranks,omitempty"`
	// Values is the engine's reading of each available player the latest model run scored, by id.
	Values map[string]DraftValue `json:"values,omitempty"`
	// Depth is each available player's latest NFL depth chart spot, by id.
	Depth map[string]DraftDepth `json:"depth,omitempty"`
	// StatsSeason names the completed regular season behind Stats (for example, 2025).
	StatsSeason int `json:"statsSeason,omitempty"`
	// Stats is each available player's regular-season stat line for StatsSeason, by id.
	Stats       map[string]DraftStats `json:"stats,omitempty"`
	Checkpoints []DraftCheckpoint     `json:"checkpoints"`
	// Autodraft lists the franchises whose owners turned autodraft on for this draft.
	Autodraft []string `json:"autodraft,omitempty"`
	// Auction is the live startup auction, when the startup draft is one.
	Auction *DraftAuction `json:"auction,omitempty"`
}

type DraftOwner struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// draftBasis is one draft replayed from the ledger. words says why it cannot run yet, and is empty once
// the order is set and the clock can be read.
type draftBasis struct {
	key   DraftKey
	rules leaguerules.RuleSet
	// pool is who the draft may take; the zero value is the season's rookie class.
	pool           rookiedraft.Pool
	owners         []DraftOwner
	order          []rookiedraft.RoundOrder
	start          time.Time
	started        bool
	draft          rookiedraft.Draft
	words          string
	closed         *Record
	auction        *AuctionReading
	auctionChecked bool
	auctionFinish  time.Time
	auctionLeft    int
	auctionDone    bool
	assets         *NativeAssets
	active         map[string]bool
}

// readDraft replays the ledger up to an instant. A draft that cannot be read yet is explained in words; an
// error means the ledger holds a pick that contradicts the draft's own order or clock.
func readDraft(records []Record, key DraftKey, at time.Time, standings DraftStandings) (draftBasis, error) {
	if standings == nil {
		standings = NoDraftStandings{}
	}
	records = RecordsThrough(records, at)
	if len(records) == 0 {
		return draftBasis{}, fmt.Errorf("this app league has not been created")
	}
	if key.Startup {
		return readStartupDraft(records, key, at)
	}
	season := key.Season
	rules, err := draftRulesFor(records, season, at)
	if err != nil {
		return draftBasis{}, err
	}
	rules, closed, err := closedDraftRules(records, key, rules)
	if err != nil {
		return draftBasis{}, err
	}
	basis := draftBasis{key: key, rules: rules, owners: draftOwners(records)}
	basis.start, err = draftCalendarStart(records, rules, season, at)
	if err != nil {
		basis.words = draftWords(err)
		return basis, nil
	}
	basis.started = !at.Before(basis.start)
	// A first round that begins reads the standings as they stood when it began, so a result corrected
	// afterwards cannot move it; before then it follows the results as they are recorded.
	through := at
	if basis.started {
		through = basis.start
	}
	basis.order, err = rookieOrder(records, key, rules.Draft, standings.Final(records, season-1, through))
	if err != nil {
		basis.words = draftWords(err)
		return basis, nil
	}
	if words := rookieOrderWords(basis.order); words != "" {
		basis.words = words
		return basis, nil
	}

	replay := rookiedraft.ReplayActs
	if key.Side != "" {
		replay = rookiedraft.ReplaySideActs
	}
	basis.draft, err = replay(rules.Draft, basis.order, basis.start, at, draftActs(records, key), holdVacantDraftTurn(records))
	if err != nil {
		return basis, fmt.Errorf("replay the rookie draft: %w", err)
	}
	basis.closed = closed
	return basis, nil
}

// draftClockRuns says whether the draft's start has passed, so its clock is counting.
func draftClockRuns(records []Record, key DraftKey, at time.Time, standings DraftStandings) bool {
	basis, err := readDraft(records, key, at, standings)
	return err == nil && basis.started
}

func draftWords(err error) string {
	text := err.Error()
	first, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(first)) + text[size:] + "."
}

// NativeDraftReading is public: every owner may read the order, the picks and the clock. The facts name the
// rookies; without them a rookie reads as his number.
func NativeDraftReading(scope RawNativeDraftScope, records []Record, local *time.Location,
	standings DraftStandings, facts nativecheck.Facts) (NativeDraft, error) {
	if err := scope.Validate(); err != nil {
		return NativeDraft{}, err
	}
	if local == nil {
		return NativeDraft{}, fmt.Errorf("choose your local time zone")
	}
	if len(records) == 0 || !leagueFranchise(records, scope.Franchise) {
		return NativeDraft{}, fmt.Errorf("choose a franchise in this app league")
	}
	through := RecordsThrough(records, scope.At)
	key, assets, err := draftReadingKey(scope, records, through)
	if err != nil {
		return NativeDraft{}, err
	}
	basis, err := readDraft(through, key, scope.At, standings)
	if err != nil {
		return NativeDraft{}, err
	}
	basis.assets = assets
	basis.active = Replay(through).Active
	out := NativeDraft{League: scope.League, Season: key.Season, Startup: key.Startup,
		Side: basis.key.Side, Revision: int64(len(through)),
		Rules: namedRules(RuleLines(basis.rules, draftReadingFields()...), basis.owners), Owners: basis.owners, Order: basis.order,
		Words: basis.words, Draft: basis.draft, Players: map[string]DraftPlayer{}, Available: []DraftPlayer{},
		Checkpoints: []DraftCheckpoint{}}
	changes, err := CorrectionsReading(scope.League, records, scope.At)
	if err != nil {
		return NativeDraft{}, err
	}
	out.Corrections = changes.Items
	if out.Order == nil {
		out.Order = []rookiedraft.RoundOrder{}
	}
	if auctioned, err := out.addAuction(basis, records, through, scope.At, facts); err != nil || auctioned {
		return out, err
	}
	if basis.words != "" {
		out.Draft.Picks = []rookiedraft.Result{}
		return out, nil
	}
	out.Words = draftStatusWords(basis)
	if pick, ok := out.Draft.NextPick(scope.Franchise); ok {
		out.Next = &pick
	}
	if err := projectOwedPickContract(&out.Draft, basis, scope.Franchise); err != nil {
		return NativeDraft{}, err
	}
	if err := out.addRoom(basis, through, facts); err != nil {
		return NativeDraft{}, err
	}
	localizeDraft(&out.Draft, local)
	return out, nil
}

func projectOwedPickContract(draft *rookiedraft.Draft, basis draftBasis, franchise string) error {
	if basis.closed != nil || (basis.draft.OnClock != nil && basis.draft.OnClock.Paused) {
		return nil
	}
	for i := range draft.Picks {
		pick := &draft.Picks[i]
		if pick.Owner != franchise || !pick.Skipped || pick.How != rookiedraft.HowExpired ||
			pick.Player != "" {
			continue
		}
		terms, err := rookiedraft.SlotTerms(basis.rules.Draft, pick.Round, pick.Slot)
		if err != nil {
			return fmt.Errorf("read owed pick terms: %w", err)
		}
		pick.Contract = &terms
		break
	}
	return nil
}

// namedRules writes a franchise's name wherever a rule's words give its id, so the draft room never shows
// a code. The longest ids go first, so one id is never read as the start of another.
func namedRules(lines []RuleLine, owners []DraftOwner) []RuleLine {
	byLength := slices.SortedFunc(slices.Values(owners), func(a, b DraftOwner) int {
		return len(b.ID) - len(a.ID)
	})
	for i := range lines {
		for _, o := range byLength {
			lines[i].Words = strings.ReplaceAll(lines[i].Words, o.ID, o.Name)
		}
	}
	return lines
}

// draftStatusWords says where a readable draft stands.
func draftStatusWords(basis draftBasis) string {
	kind := "rookie"
	if basis.key.Startup {
		kind = "startup"
	}
	switch {
	case basis.closed != nil:
		return "The " + kind + " draft is closed."
	case basis.draft.Exhausted && basis.draft.Owed():
		return "All turns have ended; missed picks may still be made until the draft closes."
	case basis.draft.Exhausted:
		return "Every pick has been used; the draft has not been closed."
	case basis.draft.OnClock != nil && basis.draft.OnClock.Paused:
		return "The " + kind + " draft is running, and its clock is paused."
	case basis.draft.Started:
		return "The " + kind + " draft is running."
	}
	return "The " + kind + " draft is waiting to start."
}

func draftReadingFields() []string {
	return []string{"draft.mode", "draft.clock", "draft.onExpire", "draft.timeouts", "draft.rounds",
		"draft.maximumPicks", "draft.forfeitExtra", "draft.pricing", "draft.lengths", "draft.rfaAfter",
		"draft.orderSource", "draft.order", "draft.laterPattern", "draft.tieRule"}
}

func draftOwners(records []Record) []DraftOwner {
	ids := LeagueFranchises(records)
	seats := make([]PeopleSeat, len(ids))
	for i, id := range ids {
		seats[i] = PeopleSeat{Franchise: id, Name: fmt.Sprintf("Franchise %d", i+1)}
	}
	applyNativeNames(seats, records)
	out := make([]DraftOwner, len(seats))
	for i, seat := range seats {
		out[i] = DraftOwner{ID: seat.Franchise, Name: seat.Name}
	}
	return out
}

// draftOwnership lists who owns each of a draft's picks as the starting snapshot recorded it. A draft whose
// picks carry a held slot was run before this league began.
func draftOwnership(season int, records []Record) ([]rookiedraft.OwnedPick, error) {
	idx := slices.IndexFunc(records, func(r Record) bool { return r.Command.Command == NativeSeed })
	if idx < 0 {
		return nil, fmt.Errorf("record the starting snapshot's draft picks before ordering the draft")
	}
	for _, p := range records[idx].Command.Args.Native.Picks {
		if p.Season == season && p.Slot != 0 {
			return nil, fmt.Errorf("this draft was run before the league began; it cannot be run again here")
		}
	}
	owned := []rookiedraft.OwnedPick{}
	assets, err := NativeAssetsReading(records[0].Command.League, records)
	if err != nil {
		return nil, err
	}
	for _, p := range assets.Snapshot.Picks {
		if p.Season != season {
			continue
		}
		if p.Original == "" {
			return nil, fmt.Errorf("this draft was run before the league began; it cannot be run again here")
		}
		owned = append(owned, rookiedraft.OwnedPick{Round: p.Round, Original: p.Original, Owner: p.Owner})
	}
	if len(owned) == 0 {
		return nil, fmt.Errorf("no picks were recorded for the %d draft", season)
	}
	return owned, nil
}

// draftActs are the happenings in force for one draft, in ledger order: the picks, the tray, the restores
// and the close. A restore's checkpoint has set aside what came after it (see setAsideByDraftRestores).
func draftActs(records []Record, key DraftKey) []rookiedraft.Act {
	active := Replay(records).Active
	out := []rookiedraft.Act{}
	for _, r := range records {
		if !liveDraftEntry(r.Command.Command) || !active[r.Receipt.Entry] || !ofDraft(r, key) {
			continue
		}
		if r.Command.Command == DraftPick {
			p := r.Command.Args.Draft.Pick
			terms := p.Terms
			out = append(out, rookiedraft.Act{Kind: rookiedraft.Select, At: r.Receipt.RecordedAt,
				Pick: rookiedraft.PickRef{Round: p.Round, Original: p.Original}, Owner: p.Franchise, Player: p.Player,
				Terms: &terms})
			continue
		}
		if act, ok := trayAct(r); ok {
			if act.Kind == rookiedraft.Restart {
				act.Since = checkpointTime(records, r.Command.Args.Draft.Act.To)
			}
			out = append(out, act)
		}
	}
	return out
}

func localizeDraft(d *rookiedraft.Draft, local *time.Location) {
	d.Start = d.Start.In(local)
	if d.OnClock != nil {
		d.OnClock.OpenedAt, d.OnClock.Deadline = d.OnClock.OpenedAt.In(local), d.OnClock.Deadline.In(local)
	}
	for i := range d.Picks {
		if d.Picks[i].MadeAt != nil {
			at := d.Picks[i].MadeAt.In(local)
			d.Picks[i].MadeAt = &at
		}
	}
}

// checkpointTime is when the entry a restore names was recorded.
func checkpointTime(records []Record, entry string) time.Time {
	for _, r := range records {
		if r.Receipt.Entry == entry {
			return r.Receipt.RecordedAt
		}
	}
	return time.Time{}
}

// DraftValue is the engine's reading of one player: league points per game this season and over the
// dynasty horizon, the scouting prior on a 0-100 scale, and the effective games behind it.
type DraftValue struct {
	Season   float64 `json:"season"`
	Dynasty  float64 `json:"dynasty"`
	Scouting int     `json:"scouting"`
	Games    float64 `json:"games"`
}

// DraftRanks is the available pool's order by this season's value and by dynasty value, best first.
type DraftRanks struct {
	Season  []string `json:"season"`
	Dynasty []string `json:"dynasty"`
}

// DraftDepth is where a player sits on his NFL team's latest depth chart (e.g. QB1 = starter).
type DraftDepth struct {
	Pos  string `json:"pos"`
	Rank int    `json:"rank"`
}

// DraftStats is one player's completed regular-season stat line. Only fields that belong to his
// position group and have a valid value are set; missing data stays absent, never zero-filled.
type DraftStats struct {
	Games          int      `json:"games"`
	CmpPct         *float64 `json:"cmpPct,omitempty"`
	PassYds        *int     `json:"passYds,omitempty"`
	PassTD         *int     `json:"passTD,omitempty"`
	IntThrown      *int     `json:"intThrown,omitempty"`
	RushAtt        *int     `json:"rushAtt,omitempty"`
	RushYds        *int     `json:"rushYds,omitempty"`
	YdsPerCarry    *float64 `json:"ydsPerCarry,omitempty"`
	RushTD         *int     `json:"rushTD,omitempty"`
	Targets        *int     `json:"targets,omitempty"`
	Rec            *int     `json:"rec,omitempty"`
	RecYds         *int     `json:"recYds,omitempty"`
	YdsPerRec      *float64 `json:"ydsPerRec,omitempty"`
	TotalTD        *int     `json:"totalTD,omitempty"`
	Tackles        *int     `json:"tackles,omitempty"`
	Sacks          *float64 `json:"sacks,omitempty"`
	DefInt         *int     `json:"defInt,omitempty"`
	ForcedFumbles  *int     `json:"forcedFumbles,omitempty"`
	PassesDefended *int     `json:"passesDefended,omitempty"`
	FGMade         *int     `json:"fgMade,omitempty"`
	FGAtt          *int     `json:"fgAtt,omitempty"`
	FGLong         *int     `json:"fgLong,omitempty"`
	XPMade         *int     `json:"xpMade,omitempty"`
	XPAtt          *int     `json:"xpAtt,omitempty"`
	PtsPerGame     *float64 `json:"ptsPerGame,omitempty"`
}
