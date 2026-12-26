package commissioner

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

// DraftClockPrincipal is who the app itself acts as when it closes a draft at its last pick.
const DraftClockPrincipal = "native.draft.clock"

// DraftAutoPickPrincipal is who the app itself acts as when it picks for a vacant franchise.
const DraftAutoPickPrincipal = "native.draft.autopick"

// DraftPlayer is a rookie as the draft room names him.
type DraftPlayer struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Position string `json:"position"`
	Team     string `json:"team"`
}

// DraftCheckpoint is a point the commissioner may restore the draft to: the draft's start or any change since.
type DraftCheckpoint struct {
	Entry string    `json:"entry"`
	Words string    `json:"words"`
	At    time.Time `json:"at"`
}

// DraftClosed is a sealed draft: the rookies nobody took, now in the free-agent pool, and the picks it issued.
type DraftClosed struct {
	At        time.Time     `json:"at"`
	Automatic bool          `json:"automatic"`
	Pool      []DraftPlayer `json:"pool"`
	Issued    []DraftIssued `json:"issued"`
}

// DraftIssued is the picks issued for one season when a draft closed. Tradable says every one of them is
// in its franchise's hands, unused, and can be traded.
type DraftIssued struct {
	Season   int  `json:"season"`
	Rounds   int  `json:"rounds"`
	Picks    int  `json:"picks"`
	Tradable bool `json:"tradable"`
}

func playerNamed(id string, facts nativecheck.Facts) DraftPlayer {
	f := facts[id]
	name := f.Name
	if name == "" {
		name = "Player " + id
	}
	return DraftPlayer{ID: id, Name: name, Position: string(f.Position), Team: f.Team}
}

// pickTradable says whether a pick can be traded: it has not been used.
func pickTradable(p NativePick) bool { return p.Player == "" && !p.Skipped }

func roomAssets(league string, basis draftBasis, records []Record) (NativeAssets, error) {
	if basis.assets != nil {
		return *basis.assets, nil
	}
	return NativeAssetsReading(league, records)
}

// addRoom adds what the draft room shows beside the order: the names, the class still to be drafted, the
// closed draft's outcome and the points the draft may be restored to.
func (d *NativeDraft) addRoom(basis draftBasis, records []Record, facts nativecheck.Facts) error {
	taken := map[string]bool{}
	for _, pick := range d.Draft.Picks {
		if pick.Player != "" {
			taken[pick.Player] = true
			d.Players[pick.Player] = playerNamed(pick.Player, facts)
		}
	}
	assets, err := roomAssets(d.League, basis, records)
	if err != nil {
		return err
	}
	if assets.Seeded {
		seed := assets.Snapshot
		for _, p := range seed.Players {
			if seed.SideOf(p.Franchise) == basis.key.Side {
				taken[p.ID] = true
			}
		}
		for _, p := range seed.Pool {
			if p.Side == basis.key.Side {
				taken[p.Player] = true
			}
		}
	}
	switch {
	case basis.closed != nil:
		d.Closed = closedReading(*basis.closed, assets, facts)
		for _, p := range d.Closed.Pool {
			d.Players[p.ID] = p
		}
	case d.Startup:
		d.Available = startupPool(facts, taken, basis.pool, basis.key.Season)
	default:
		d.Available = classRookies(facts, d.Season, taken)
		for _, p := range d.Available {
			d.Players[p.ID] = p
		}
	}
	phase := auctionPhaseInfo{
		known:      basis.auctionChecked,
		hasAuction: basis.auction != nil || d.Auction != nil,
		finish:     basis.auctionFinish,
		done:       basis.auctionDone,
	}
	d.Checkpoints = draftCheckpoints(records, basis.key, facts, phase, basis.active)
	if on := Autodrafters(records, basis.key); len(on) > 0 {
		d.Autodraft = on
	}
	return nil
}

// classRookies are the held players whose draft year is the season, minus those already taken.
func classRookies(facts nativecheck.Facts, season int, taken map[string]bool) []DraftPlayer {
	out := []DraftPlayer{}
	for id, f := range facts {
		if f.DraftYearHeld && f.DraftYear == season && !taken[id] {
			out = append(out, playerNamed(id, facts))
		}
	}
	slices.SortFunc(out, func(a, b DraftPlayer) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	return out
}

func closedReading(r Record, assets NativeAssets, facts nativecheck.Facts) *DraftClosed {
	out := &DraftClosed{At: r.Receipt.RecordedAt, Automatic: r.Principal == DraftClockPrincipal,
		Pool: []DraftPlayer{}, Issued: []DraftIssued{}}
	outcome := r.Command.Args.DraftOutcome
	if outcome == nil {
		return out
	}
	for _, p := range outcome.Pool {
		player := playerNamed(p.Player, facts)
		if p.Name != "" {
			player.Name = p.Name
		}
		out.Pool = append(out.Pool, player)
	}
	seasons := map[int]*DraftIssued{}
	for _, pick := range outcome.Issued {
		row, ok := seasons[pick.Season]
		if !ok {
			row = &DraftIssued{Season: pick.Season, Tradable: true}
			seasons[pick.Season] = row
		}
		row.Picks++
		row.Rounds = max(row.Rounds, pick.Round)
		row.Tradable = row.Tradable && issuedTradable(pick, assets)
	}
	for _, row := range seasons {
		out.Issued = append(out.Issued, *row)
	}
	slices.SortFunc(out.Issued, func(a, b DraftIssued) int { return cmp.Compare(a.Season, b.Season) })
	return out
}

// issuedTradable says whether an issued pick is, in the franchise's assets now, an unused pick it holds.
func issuedTradable(issued NativePick, assets NativeAssets) bool {
	if !assets.Seeded {
		return false
	}
	return slices.ContainsFunc(assets.Snapshot.Picks, func(p NativePick) bool {
		return p.Season == issued.Season && p.Round == issued.Round && p.Original == issued.Original &&
			p.Owner == issued.Owner && pickTradable(p)
	})
}

// namedLabel is a live draft entry's ledger label with each rookie it names written by name, as the draft
// room shows him, where the ledger only holds his number.
func namedLabel(r Record, facts nativecheck.Facts) string {
	label := recordLabel(r)
	d := r.Command.Args.Draft
	ids := []string{}
	if d != nil && d.Pick != nil {
		ids = append(ids, d.Pick.Player)
	}
	if d != nil && d.Act != nil {
		ids = append(ids, d.Act.Player, d.Act.Replaces)
	}
	for _, id := range ids {
		if id != "" {
			label = strings.ReplaceAll(label, "player "+id, playerNamed(id, facts).Name)
		}
	}
	return label
}

type auctionPhaseInfo struct {
	known      bool
	hasAuction bool
	finish     time.Time
	done       bool
}

// draftCheckpoints lists, newest first, the draft's start and each change in force since.
func draftCheckpoints(records []Record, key DraftKey, facts nativecheck.Facts,
	phase auctionPhaseInfo, active map[string]bool) []DraftCheckpoint {
	if active == nil {
		active = Replay(records).Active
	}
	inAuction := auctionPhase(records, key, phase)
	out := []DraftCheckpoint{}
	for _, r := range records {
		opens := r.Command.Command == DraftStart || r.Command.Command == DraftStartupOpen
		// An auction's points are its sales: a nomination, a bid, a pause or an earlier undo is no place to
		// stand (Lab 11-30: a pause became the newest point, so "undo the last sale" undid nothing).
		lot := inAuction(r) && r.Command.Command != DraftSale
		if !draftCheckpointMatches(r, key) || !active[r.Receipt.Entry] || standingRule(r.Command.Command) ||
			(!liveDraftEntry(r.Command.Command) && !opens) || (lot && !opens) {
			continue
		}
		out = append(out, DraftCheckpoint{Entry: r.Receipt.Entry, Words: namedLabel(r, facts), At: r.Receipt.RecordedAt})
	}
	slices.Reverse(out)
	return out
}

// auctionPhase reports whether a record falls in the startup draft's auction: the draft is an auction, and
// the record came before the auction finished (a hybrid's snake rounds after it keep their usual points).
func auctionPhase(records []Record, key DraftKey, phase auctionPhaseInfo) func(Record) bool {
	never := func(Record) bool { return false }
	if !key.Startup || len(records) == 0 {
		return never
	}
	if phase.known {
		if !phase.hasAuction {
			return never
		}
		return func(r Record) bool { return !phase.done || !r.Receipt.RecordedAt.After(phase.finish) }
	}
	at := records[len(records)-1].Receipt.RecordedAt
	if !phase.hasAuction {
		if _, ok, err := ReadAuction(records, key, at); err != nil || !ok {
			return never
		}
	}
	finish, _, done := auctionFinished(records, key, at)
	return func(r Record) bool { return !done || !r.Receipt.RecordedAt.After(finish) }
}

// draftReadingKey honors an explicit draft. Otherwise it finds the next rookie draft with picks
// waiting to be ordered, or the viewer's startup draft if there is no rookie draft to run: still running, or
// closed, so the room shows how it finished (Lab 11-30: the room failed once the startup draft closed).
func draftReadingKey(scope RawNativeDraftScope, records, through []Record) (DraftKey, *NativeAssets, error) {
	key := pickKey(records, DraftPickInput{Season: scope.Season, Startup: scope.Startup, Franchise: scope.Franchise})
	if key.Season != 0 {
		return key, nil, nil
	}
	if key.Startup {
		key.Season = startupKey(records).Season
		return key, nil, nil
	}
	assets, err := NativeAssetsReading(scope.League, through)
	if err != nil {
		return DraftKey{}, nil, err
	}
	if !assets.Seeded {
		return DraftKey{}, nil, fmt.Errorf("record the starting snapshot's draft picks before opening the draft room")
	}
	if season, ok := draftSeasonPending(assets, through); ok {
		key.Season = season
		return key, &assets, nil
	}
	startup := startupKeyOf(through, scope.Franchise)
	if _, open := startupOpened(through, startup); open {
		return startup, &assets, nil
	}
	return DraftKey{}, nil, fmt.Errorf("this league has no rookie draft left to run")
}
