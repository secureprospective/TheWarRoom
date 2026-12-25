package commissioner

import (
	"errors"
	"fmt"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/governance"
	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

// AutoPickTurn is one open, unpaused draft with a pick eligible for computer selection.
type AutoPickTurn struct {
	Key       DraftKey
	Franchise string
	Round     int
	Slot      int
	Original  string
	Pool      []string
	Lineup    leaguerules.LineupRules
	Held      map[leaguerules.Position]int
	Ranking   leaguerules.AutoPickRanking
}

// AutomaticFranchise reports whether the franchise has no seated owner (vacant, caretaker or not).
func AutomaticFranchise(records []Record, franchise string) (bool, error) {
	state, err := GovernanceState(records)
	if err != nil {
		return false, fmt.Errorf("read league seats: %w", err)
	}
	f, ok := state.Franchise(governance.FranchiseID(franchise))
	return ok && f.Seat == "", nil
}

// DueAutoPick returns the first open, unpaused draft (excluding skip keys) whose franchise on the
// clock is vacant or due for human timeout autopick, with its available player pool IDs.
func DueAutoPick(records []Record, at time.Time, facts nativecheck.Facts,
	standings DraftStandings, skip map[DraftKey]bool) (AutoPickTurn, bool, error) {
	state, err := GovernanceState(records)
	if err != nil {
		return AutoPickTurn{}, false, fmt.Errorf("read league seats: %w", err)
	}
	for _, key := range draftSeasonsKnown(records) {
		if skip[key] {
			continue
		}
		basis, err := readDraft(records, key, at, standings)
		if err != nil || basis.words != "" || basis.closed != nil || !basis.started ||
			basis.draft.Exhausted || basis.draft.OnClock == nil || basis.draft.OnClock.Paused {
			continue
		}
		clock := basis.draft.OnClock
		f, ok := state.Franchise(governance.FranchiseID(clock.Owner))
		if !ok || !computerTurnDue(basis, records, f.Seat, at) {
			continue
		}
		pool, held, err := turnPoolAndHeld(basis, records, at, clock.Owner, facts)
		if err != nil {
			return AutoPickTurn{}, false, err
		}
		return AutoPickTurn{Key: key, Franchise: clock.Owner, Round: clock.Round, Slot: clock.Slot,
			Original: clock.Original, Pool: pool, Lineup: basis.rules.Lineup, Held: held,
			Ranking: basis.rules.Draft.AutoPickRanking.Value}, true, nil
	}
	return AutoPickTurn{}, false, nil
}

func turnPoolAndHeld(basis draftBasis, records []Record, at time.Time, franchise string,
	facts nativecheck.Facts) ([]string, map[leaguerules.Position]int, error) {
	through := RecordsThrough(records, at)
	assets, err := NativeAssetsReading(records[0].Command.League, through)
	if err != nil {
		return nil, nil, err
	}
	taken := draftTakenSet(basis, assets)
	var players []DraftPlayer
	if basis.key.Startup {
		players = startupPool(facts, taken, basis.pool, basis.key.Season)
	} else {
		players = classRookies(facts, basis.key.Season, taken)
	}
	ids := make([]string, len(players))
	for i, p := range players {
		ids[i] = p.ID
	}
	return ids, franchiseHeldPositions(basis, assets, franchise, facts), nil
}

func franchiseHeldPositions(basis draftBasis, assets NativeAssets, franchise string,
	facts nativecheck.Facts) map[leaguerules.Position]int {
	seen := map[string]bool{}
	held := map[leaguerules.Position]int{}
	add := func(id string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		if pf, ok := facts.Of(id); ok && pf.Position != "" {
			held[pf.Position]++
		}
	}
	if assets.Seeded {
		for _, p := range assets.Snapshot.Players {
			if p.Franchise == franchise {
				add(p.ID)
			}
		}
	}
	for _, pick := range basis.draft.Picks {
		if pick.Owner == franchise && pick.Player != "" {
			add(pick.Player)
		}
	}
	return held
}

func draftTakenSet(basis draftBasis, assets NativeAssets) map[string]bool {
	taken := map[string]bool{}
	for _, pick := range basis.draft.Picks {
		if pick.Player != "" {
			taken[pick.Player] = true
		}
	}
	if !assets.Seeded {
		return taken
	}
	for _, p := range assets.Snapshot.Players {
		if assets.Snapshot.SideOf(p.Franchise) == basis.key.Side {
			taken[p.ID] = true
		}
	}
	for _, p := range assets.Snapshot.Pool {
		if p.Side == basis.key.Side {
			taken[p.Player] = true
		}
	}
	return taken
}

// AutoPickPlanner caches the draft state and native assets across candidate retries for one turn.
type AutoPickPlanner struct {
	basis        draftBasis
	assets       NativeAssets
	assetsLoaded bool
}

// NewAutoPickPlanner reads the draft basis and native assets once for planning candidate picks on a turn.
func NewAutoPickPlanner(league string, key DraftKey, records []Record, at time.Time,
	standings DraftStandings) (*AutoPickPlanner, error) {
	basis, err := readDraft(records, key, at, standings)
	if err != nil {
		return nil, err
	}
	assets, err := NativeAssetsReading(league, RecordsThrough(records, at))
	if err != nil {
		return nil, err
	}
	return &AutoPickPlanner{basis: basis, assets: assets, assetsLoaded: true}, nil
}

// PlanOnClock plans a live-slot pick using the cached draft basis and native assets.
func (p *AutoPickPlanner) PlanOnClock(in DraftPickInput, records []Record, facts nativecheck.Facts,
	at time.Time, local *time.Location) (RawCommand, error) {
	var assets *NativeAssets
	if p.assetsLoaded {
		assets = &p.assets
	}
	return planDraftPickWithBasis(in, records, facts, at, local, p.basis, assets, true)
}

// CheckAutoDraftPickAppend verifies an automatic draft.pick inside the write transaction: the
// franchise must qualify for computer selection, and planning must produce the same selection.
func CheckAutoDraftPickAppend(raw RawCommand, records []Record, at time.Time,
	facts nativecheck.Facts, standings DraftStandings) error {
	if raw.Command != DraftPick || raw.Args.Draft == nil || raw.Args.Draft.Pick == nil {
		return Refused(errors.New("automatic draft pick requires a draft selection"))
	}
	d := raw.Args.Draft
	pick := d.Pick
	key := DraftKey{Season: d.Season, Startup: d.Startup, Side: d.Side}
	vacant, err := AutomaticFranchise(records, pick.Franchise)
	if err != nil {
		return err
	}
	basis, err := readDraft(records, key, at, standings)
	if err != nil {
		return err
	}
	if !vacant && !automaticDraftTurnOnBasis(records, basis, key, pick.Franchise, at) {
		return Refused(errors.New("this turn is not eligible for an automatic pick"))
	}
	in := DraftPickInput{League: raw.League, Season: d.Season,
		Franchise: pick.Franchise, Player: pick.Player, Request: raw.Request,
		Expected: raw.Expected, Startup: d.Startup}
	planned, err := planDraftPickWithBasis(in, records, facts, at, time.UTC, basis, nil, true)
	if err != nil {
		return err
	}
	got := planned.Args.Draft
	if got == nil || got.Side != d.Side || got.Pick == nil || *got.Pick != *pick {
		return Refused(errors.New("the automatic pick no longer matches the slot on the clock"))
	}
	return nil
}

// holdVacantDraftTurn preserves a computer turn using the seats at its deadline.
// A later seating change must not rewrite an earlier human timeout.
func holdVacantDraftTurn(records []Record) func(string, time.Time) (bool, error) {
	return func(owner string, deadline time.Time) (bool, error) {
		return AutomaticFranchise(RecordsThrough(records, deadline), owner)
	}
}

// AutomaticDraftTurn restricts computer selections to vacant seats or a timed-out human autopick turn.
func AutomaticDraftTurn(records []Record, key DraftKey, owner string, at time.Time,
	standings DraftStandings) (bool, error) {
	vacant, err := AutomaticFranchise(records, owner)
	if err != nil || vacant {
		return vacant, err
	}
	basis, err := readDraft(records, key, at, standings)
	if err != nil {
		return false, err
	}
	return automaticDraftTurnOnBasis(records, basis, key, owner, at), nil
}

func automaticDraftTurnOnBasis(records []Record, basis draftBasis, key DraftKey, owner string, at time.Time) bool {
	clock := basis.draft.OnClock
	return basis.closed == nil && basis.started && clock != nil && !clock.Paused && clock.Owner == owner &&
		(autodraftTurn(records, key, owner, at) ||
			basis.rules.Draft.OnExpire.Value == leaguerules.AutoPick && !at.Before(clock.Deadline))
}

// computerTurnDue is whether the app picks now for the franchise on the clock: it has no owner, its owner
// turned autodraft on, or its owner's clock ran out under the autopick rule.
func computerTurnDue(basis draftBasis, records []Record, seat governance.Principal, at time.Time) bool {
	return seat == "" || humanAutoPickDue(basis, at) || autodraftTurn(records, basis.key, basis.draft.OnClock.Owner, at)
}

func humanAutoPickDue(basis draftBasis, at time.Time) bool {
	return basis.rules.Draft.OnExpire.Value == leaguerules.AutoPick && !at.Before(basis.draft.OnClock.Deadline)
}
