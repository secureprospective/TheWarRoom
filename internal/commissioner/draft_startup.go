package commissioner

import (
	"cmp"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/engine/rookiedraft"
	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

// DraftKey names one draft: its season, and whether it is the league's startup draft rather than that
// season's rookie draft.
// Side names which side's draft in a league with a player pool per side; empty with one pool.
type DraftKey struct {
	Season  int
	Startup bool
	Side    string `json:",omitempty"`
}

func rookieDraft(season int) DraftKey { return DraftKey{Season: season} }

func (d *RawDraftArgs) key() DraftKey {
	return DraftKey{Season: d.Season, Startup: d.Startup, Side: d.Side}
}

func (d *RawDraftArgs) noun() string { return d.key().noun() }

// noun is the draft as a sentence names it.
func (k DraftKey) noun() string {
	if k.Startup && k.Side != "" {
		return fmt.Sprintf("%d %s startup draft", k.Season, k.Side)
	}
	if k.Startup {
		return fmt.Sprintf("%d startup draft", k.Season)
	}
	if k.Side != "" {
		return fmt.Sprintf("%d %s rookie draft", k.Season, k.Side)
	}
	return fmt.Sprintf("%d rookie draft", k.Season)
}

// ofDraft says whether a record is a command for one draft.
func ofDraft(r Record, k DraftKey) bool {
	d := r.Command.Args.Draft
	return d != nil && d.key() == k
}

// startupKey is the league's startup draft: it is run in the league's first season.
func startupKey(records []Record) DraftKey {
	return DraftKey{Season: records[0].Command.Args.Season, Startup: true}
}

// startupKeys are the league's startup drafts: one, or with a player pool per side one for each side.
func startupKeys(records []Record) []DraftKey {
	sides, err := snapshotSides(records)
	if err != nil || len(sides) == 0 {
		return []DraftKey{startupKey(records)}
	}
	keys := []DraftKey{}
	for _, side := range sideNames(sides) {
		key := startupKey(records)
		key.Side = side
		keys = append(keys, key)
	}
	return keys
}

// startupKeyOf is the startup draft a franchise drafts in: its side's.
func startupKeyOf(records []Record, franchise string) DraftKey {
	key := startupKey(records)
	if sides, err := snapshotSides(records); err == nil {
		key.Side = sides[franchise]
	}
	return key
}

// startupOpened is the open in force for the startup draft. One opening opens every side's draft.
func startupOpened(records []Record, key DraftKey) (Record, bool) {
	active := Replay(records).Active
	key.Side = ""
	for _, r := range records {
		if r.Command.Command == DraftStartupOpen && active[r.Receipt.Entry] && ofDraft(r, key) {
			return r, true
		}
	}
	return Record{}, false
}

// startedEmpty says the league recorded its start with no player on any roster.
func startedEmpty(records []Record) bool {
	active := Replay(records).Active
	i := slices.IndexFunc(records, func(r Record) bool { return r.Command.Command == NativeSeed && active[r.Receipt.Entry] })
	return i >= 0 && records[i].Command.Args.Native != nil && len(records[i].Command.Args.Native.Players) == 0
}

// draftsFirstRosters says the league's first rosters are drafted: a league that started with empty
// rosters, whose rules choose a draft for them. Where the league came from does not enter into it.
func draftsFirstRosters(records []Record, rules leaguerules.RuleSet) bool {
	v := rules.League.InitialRosters
	return v.State == leaguerules.IsKnown && v.Value == leaguerules.ByDraft &&
		startedEmpty(records)
}

// readStartupDraft replays the startup draft. Its picks are its own, one a round for every franchise; its
// settings are read as they stood when it opened, with the rounds and seed the open recorded.
func readStartupDraft(records []Record, key DraftKey, at time.Time) (draftBasis, error) {
	basis, ready, err := startupBasis(records, key, at)
	if err != nil || !ready {
		return basis, err
	}
	if words, wait := auctionHoldsPicks(records, key); wait {
		reading, ok, readErr := readAuctionWithBasis(records, basis, at)
		if readErr == nil {
			basis.auctionChecked = true
			if ok {
				basis.auction = &reading
			}
		}
		finish, left, done := auctionFinishedWithReading(records, key, at, reading, ok, readErr)
		basis.auctionFinish, basis.auctionLeft, basis.auctionDone = finish, left, done
		switch {
		case !done:
			basis.words, basis.started = words, false
			return basis, nil
		case left == 0:
			basis.draft = rookiedraft.Draft{Exhausted: true}
			return basis, nil
		}
		if basis, err = picksAfterAuction(records, key, basis, finish, left); err != nil || basis.words != "" {
			return basis, err
		}
	} else {
		basis.auctionChecked = true
	}
	return replayStartupPicks(records, key, at, basis)
}

// picksAfterAuction is a hybrid startup draft's picks phase: the rounds the auction left, in the startup
// draft's own order, on the clock from the moment the auction finished.
func picksAfterAuction(records []Record, key DraftKey, basis draftBasis, finish time.Time,
	left int) (draftBasis, error) {
	franchises, err := draftFranchises(records, key)
	if err != nil {
		return basis, err
	}
	basis.rules.Draft.Rounds.Value = left
	basis.start = finish
	basis.order, err = rookiedraft.Order(basis.rules.Draft, franchises, rookiedraft.StartupPicks(franchises, left), nil)
	if err != nil {
		basis.words = draftWords(err)
	}
	return basis, nil
}

// startupBasis is the startup draft's rules, pool and order as it opened; ready is false with words when
// it cannot run yet.
func startupBasis(records []Record, key DraftKey, at time.Time) (draftBasis, bool, error) {
	rules, err := RulesNow(records, at)
	if err != nil {
		return draftBasis{}, false, err
	}
	rules, closed, err := closedDraftRules(records, key, rules)
	if err != nil {
		return draftBasis{}, false, err
	}
	basis := draftBasis{key: key, rules: rules, owners: draftOwners(records)}
	open, ok := startupOpened(records, key)
	if !ok {
		basis.words = "The startup draft has not been opened."
		return basis, false, nil
	}
	franchises, err := draftFranchises(records, key)
	if err != nil {
		return basis, false, err
	}
	draft, pool, err := startupDraftRules(records, open, rules.Draft, key)
	if err != nil {
		basis.words = draftWords(err)
		return basis, false, nil
	}
	basis.rules.Draft, basis.pool, basis.start = draft, pool, open.Receipt.RecordedAt
	basis.started = !at.Before(basis.start)
	basis.order, err = rookiedraft.Order(draft, franchises, rookiedraft.StartupPicks(franchises, draft.Rounds.Value), nil)
	if err != nil {
		basis.words = draftWords(err)
		return basis, false, nil
	}
	basis.closed = closed
	return basis, true, nil
}

// replayStartupPicks replays the startup draft's picks on its basis.
func replayStartupPicks(records []Record, key DraftKey, at time.Time, basis draftBasis) (draftBasis, error) {
	var err error
	// A hybrid's picks begin when its auction ends: a pause or resume of the auction is not theirs.
	acts := slices.DeleteFunc(draftActs(records, key), func(a rookiedraft.Act) bool { return a.At.Before(basis.start) })
	basis.draft, err = rookiedraft.ReplayActs(basis.rules.Draft, basis.order, basis.start, at, acts,
		holdVacantDraftTurn(records))
	if err != nil {
		return basis, fmt.Errorf("replay the startup draft: %w", err)
	}
	return basis, nil
}

// startupDraftRules are the startup draft's rules: its settings as they stood when it opened, its recorded
// rounds and first round, and the league's pick clock as it stands; and its pool, as it stood when it opened.
func startupDraftRules(records []Record, open Record, now leaguerules.DraftRules,
	key DraftKey) (leaguerules.DraftRules, rookiedraft.Pool, error) {
	o := open.Command.Args.DraftOutcome
	if o == nil {
		return leaguerules.DraftRules{}, "", errors.New("the startup draft's opening recorded no seed")
	}
	seed, err := startupSeed(o.Seed)
	if err != nil {
		return leaguerules.DraftRules{}, "", err
	}
	then, err := RulesNow(records, open.Receipt.RecordedAt)
	if err != nil {
		return leaguerules.DraftRules{}, "", err
	}
	s, err := rookiedraft.ResolveStartup(then)
	if err != nil {
		//nolint:wrapcheck // The engine's words are the draft room's: they say which setting needs a ruling.
		return leaguerules.DraftRules{}, "", err
	}
	s.Rounds = o.Rounds
	franchises, err := draftFranchises(records, key)
	if err != nil {
		return leaguerules.DraftRules{}, "", err
	}
	s.List = slices.DeleteFunc(s.List, func(id string) bool { return !slices.Contains(franchises, id) })
	first, err := rookiedraft.StartupFirstRound(s, franchises, sideSeed(seed, key.Side))
	if err != nil {
		//nolint:wrapcheck // The engine's words are the draft room's: they say what is wrong with the order.
		return leaguerules.DraftRules{}, "", err
	}
	return rookiedraft.StartupRules(now, s, first), s.Pool, nil
}

// sideSeed is the side's own draw from the opening's seed, so the sides' first rounds are independent; a
// league with one pool draws from the seed itself.
func sideSeed(seed uint64, side string) uint64 {
	if side == "" {
		return seed
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(side))
	return seed ^ h.Sum64()
}

// draftFranchises are the franchises a draft orders: the league's, or with a pool per side its side's.
func draftFranchises(records []Record, key DraftKey) ([]string, error) {
	ids := LeagueFranchises(records)
	if key.Side == "" {
		return ids, nil
	}
	sides, err := snapshotSides(records)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return sides[id] != key.Side }), nil
}

func startupSeed(hex string) (uint64, error) {
	seed, err := strconv.ParseUint(hex, 16, 64)
	if err != nil || len(hex) != 16 {
		return 0, errors.New("the startup draft's seed is not a recorded seed")
	}
	return seed, nil
}

// checkStartupOpen holds the opening to a league whose first rosters are drafted, once, in its first
// season, with settings the draft can run on.
func checkStartupOpen(raw RawCommand, records []Record, at time.Time) error {
	rules, err := RulesNow(records, at)
	if err != nil {
		return err
	}
	key := raw.Args.Draft.key()
	switch {
	case !draftsFirstRosters(records, rules):
		return errors.New("only an app league that started with empty rosters and drafts its first rosters runs a startup draft")
	case key != startupKey(records):
		return fmt.Errorf("open the startup draft for the league's first season, %d", startupKey(records).Season)
	}
	if err := checkStartupSides(records); err != nil {
		return err
	}
	if _, open := startupOpened(records, key); open {
		return errors.New("the startup draft has already been opened")
	}
	// The check runs before Go fixes the seed, so it tries the opening with one of its own.
	trial := raw
	if err := prepareStartupOpen(&trial, records, at); err != nil {
		return err
	}
	for _, key := range startupKeys(records) {
		// The basis (rules, pool, order) must run; an auction's held picks are not a reason to refuse.
		basis, ready, err := startupBasis(withProposed(trial, records, at), key, at)
		if err != nil {
			return err
		}
		if !ready || basis.words != "" {
			return errors.New(strings.TrimSuffix(basis.words, "."))
		}
	}
	return nil
}

// checkStartupSides holds a per-side league's startup drafts to a side for every team, as play begins.
func checkStartupSides(records []Record) error {
	sides, err := snapshotSides(records)
	if err != nil || len(sides) == 0 {
		return err
	}
	return completeSides(sides, LeagueFranchises(records))
}

// prepareStartupOpen records the seed the random first round is drawn from, unpredictably, and the rounds.
func prepareStartupOpen(raw *RawCommand, records []Record, now time.Time) error {
	rules, err := RulesNow(records, now)
	if err != nil {
		return err
	}
	s, err := rookiedraft.ResolveStartup(rules)
	if err != nil {
		//nolint:wrapcheck // The engine's words are the refusal: they say which setting needs a ruling.
		return err
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Errorf("draw the startup draft's seed: %w", err)
	}
	raw.Args.DraftOutcome = &DraftOutcome{Seed: fmt.Sprintf("%016x", binary.BigEndian.Uint64(b[:])), Rounds: s.Rounds}
	return nil
}

// startupDraftJob is the startup draft until it closes, for a league whose first rosters are drafted.
func startupDraftJob(records []Record, rules leaguerules.RuleSet) (Job, bool) {
	if !draftsFirstRosters(records, rules) {
		return Job{}, false
	}
	key := startupKey(records)
	if startupClosed(records) {
		return Job{}, false
	}
	job := Job{ID: "startup_draft", Name: "Run the startup draft", State: JobLive,
		Controls: []string{"CM-042", "CM-043", "CM-044", "CM-045"},
		Words:    "Open the startup draft to fill the empty rosters."}
	if _, open := startupOpened(records, key); open {
		job.Words = fmt.Sprintf("The %s is under way.", key.noun())
	}
	return job, true
}

// startupClosed says every startup draft of the league has closed.
func startupClosed(records []Record) bool {
	for _, key := range startupKeys(records) {
		if _, closed := closeRecord(records, key); !closed {
			return false
		}
	}
	return true
}

// sideNames are the distinct sides, in order.
func sideNames(sides map[string]string) []string {
	return RawNativeSnapshot{Sides: sides}.SideNames()
}

// startupPool is every held player still on no roster and undrafted; an O-Line card is never drafted.
// startupPool is every player the startup draft may still take, judged by the same pool rule a pick is
// (rookiedraft's admission, e.g. no incoming rookie class in a veterans-only startup), so the board and
// the automatic picker never offer a player the pick would refuse.
func startupPool(facts nativecheck.Facts, taken map[string]bool, pool rookiedraft.Pool, season int) []DraftPlayer {
	candidates := make([]rookiedraft.Candidate, 0, len(facts))
	for id := range facts {
		if !taken[id] {
			candidates = append(candidates, candidateFrom(facts, DraftPickInput{Player: id}))
		}
	}
	out := []DraftPlayer{}
	for _, id := range rookiedraft.Available(pool, season, candidates, nil, rookiedraft.Draft{}) {
		out = append(out, playerNamed(id, facts))
	}
	slices.SortFunc(out, func(a, b DraftPlayer) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// checkStartupList holds a commissioner's startup order, once set, to every franchise exactly once.
func checkStartupList(trial []Record, at time.Time) error {
	rules, err := RulesNow(trial, at)
	if err != nil {
		return err
	}
	list := rules.Draft.StartupList
	if list.State != leaguerules.IsKnown || len(list.Value) == 0 {
		return nil
	}
	if err := listsEveryFranchise(list.Value, LeagueFranchises(trial)); err != nil {
		return fmt.Errorf("the startup draft order must %w", err)
	}
	return nil
}

// auctionHoldsPicks keeps the startup draft's picks off the clock while its auction runs. A pure auction
// has no picks; after a hybrid's auction the picks are a later phase (auction step 5), held until then.
func auctionHoldsPicks(records []Record, key DraftKey) (string, bool) {
	open, _ := startupOpened(records, key)
	rules, err := RulesNow(records, open.Receipt.RecordedAt)
	if err != nil || !rookiedraft.Auctioned(rules.Draft) {
		return "", false
	}
	return "The startup draft is an auction: players are bought in the auction room.", true
}

// auctionFinished reports a startup auction that is over (every team has its auction players, none can
// afford another, or it was ended) with every sale a record, when it finished, and how many startup rounds
// it left to picks. None left (a pure auction) reads as a used-up draft, so it closes like a draft after its
// last pick: by the app on its own, or by the commissioner.
func auctionFinished(records []Record, key DraftKey, at time.Time) (time.Time, int, bool) {
	r, ok, err := ReadAuction(records, key, at)
	return auctionFinishedWithReading(records, key, at, r, ok, err)
}

func auctionFinishedWithReading(records []Record, key DraftKey, at time.Time, r AuctionReading, ok bool,
	err error) (time.Time, int, bool) {
	// A clock that ran out sells in the replay before the sale is a record; the next phase waits for it.
	if err != nil || !ok || !r.Auction.Done || r.Recorded != len(r.Auction.Sales) {
		return time.Time{}, 0, false
	}
	open, _ := startupOpened(records, key)
	finish := open.Receipt.RecordedAt
	through := RecordsThrough(records, at)
	active := Replay(through).Active
	for _, rec := range through {
		d := rec.Command.Args.Draft
		ended := rec.Command.Command == DraftTimer && d != nil && d.Act != nil && d.Act.Timer == TimerEnd
		if (rec.Command.Command == DraftSale || ended) && ofDraft(rec, key) && active[rec.Receipt.Entry] {
			finish = rec.Receipt.RecordedAt
		}
	}
	return finish, max(r.Setup.Spots-r.Setup.Quota, 0), true
}
