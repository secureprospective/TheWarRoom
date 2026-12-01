package commissioner

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/domain"
	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
)

// NativeAssets is app-owned state, not an MFL roster or a what-if plan.
type NativeAssets struct {
	PoolPointsNote string                `json:"poolPointsNote,omitempty"`
	OpenBenchSlots map[string]int        `json:"openBenchSlots,omitempty"`
	Pool           []NativePoolPlayer    `json:"pool,omitempty"`
	Identities     []NativeAssetIdentity `json:"identities,omitempty"`
	Corrections    []Correction          `json:"corrections,omitempty"`
	League         string                `json:"league"`
	Revision       int64                 `json:"revision"`
	Seeded         bool                  `json:"seeded"`
	Entry          string                `json:"entry"`
	Source         string                `json:"source"`
	Snapshot       *RawNativeSnapshot    `json:"snapshot"`
}

// PoolAmount is a money value with its display text, as the pool shows a minimum bid.
type PoolAmount struct {
	Cents domain.Money `json:"cents"`
	Text  string       `json:"text"`
}

type NativePoolPlayer struct {
	Age      string      `json:"age,omitempty"`
	Value    string      `json:"value,omitempty"`
	Minimum  *PoolAmount `json:"minimum,omitempty"`
	Player   string      `json:"player"`
	Name     string      `json:"name"`
	Position string      `json:"position"`
	String   string      `json:"string"`
	Points   string      `json:"points"`
	// Team is the NFL team code; empty when the player has none.
	Team string `json:"team,omitempty"`
	// Average is league-scored points per week played across this season's finished weeks.
	Average string `json:"average,omitempty"`
}

// NativeAssetIdentity holds public football facts separately from recorded roster state.
type NativeAssetIdentity struct {
	Player    string `json:"player"`
	Franchise string `json:"franchise"`
	Side      string `json:"side,omitempty"`
	Name      string `json:"name"`
	Position  string `json:"position"`
}

// ErrBeforeRosterHistory means the asked time precedes the league's first recorded roster.
var ErrBeforeRosterHistory = errors.New("roster history before the starting observation is not recorded")

// NativeAssetsAsOf projects effective-dated history from its earliest recorded roster state.
// Entries learned later may repair earlier history; receipt times remain unchanged.
func NativeAssetsAsOf(league string, records []Record, at time.Time) (NativeAssets, error) {
	if at.IsZero() {
		return NativeAssets{}, fmt.Errorf("choose the roster observation time")
	}
	seed, err := seedNativeAssets(league, records)
	if err != nil {
		return NativeAssets{}, err
	}
	visible, err := nativeRecordsAt(records, at)
	if err != nil {
		return NativeAssets{}, err
	}
	if seed.Seeded && at.Before(rosterHistoryStart(seed.Snapshot.RosterAt, visible)) {
		return NativeAssets{}, ErrBeforeRosterHistory
	}
	return NativeAssetsReading(league, records, at)
}

func NativeAssetsReading(league string, records []Record, at ...time.Time) (NativeAssets, error) {
	assets, _, err := nativeAssetsState(league, records, at...)
	if err != nil || assets.Snapshot == nil {
		return assets, err
	}
	now := records[len(records)-1].Receipt.RecordedAt
	if len(at) != 0 {
		now = at[0]
	}
	rules, err := RulesNow(records, now)
	if err != nil {
		return NativeAssets{}, fmt.Errorf("read roster limits for open bench slots: %w", err)
	}
	assets.OpenBenchSlots = openBenchSlots(assets.Snapshot, rules)
	return assets, nil
}

func openBenchSlots(snapshot *RawNativeSnapshot, rules leaguerules.RuleSet) map[string]int {
	limits, reserves := rules.Roster.Limits, rules.Roster.ReserveExcluded
	if snapshot == nil || limits.State != leaguerules.IsKnown || limits.Value.Max.State != leaguerules.IsKnown ||
		limits.Value.Max.Value < 0 || reserves.State != leaguerules.IsKnown {
		return nil
	}
	rostered := make(map[string]int, len(snapshot.Franchises))
	for _, player := range snapshot.Players {
		if !reserves.Value || player.Status == domain.RosterActive {
			rostered[player.Franchise]++
		}
	}
	out := make(map[string]int, len(snapshot.Franchises))
	for _, franchise := range snapshot.Franchises {
		out[franchise.ID] = max(0, limits.Value.Max.Value-rostered[franchise.ID])
	}
	return out
}

// foldNativeAssets projects the ledger; nativeAssetsState serves it from the held revision's cache.
func foldNativeAssets(league string, records []Record, at ...time.Time) (NativeAssets, MarketBook, error) {
	waivers := MarketBook{Windows: []WaiverWindow{}, Order: []string{}}
	out, err := seedNativeAssets(league, records)
	if err != nil {
		return NativeAssets{}, waivers, err
	}
	now := records[len(records)-1].Receipt.RecordedAt
	if len(at) != 0 {
		now = at[0]
	}
	visible := records
	if len(at) != 0 {
		visible, err = nativeRecordsAt(records, now)
		if err != nil {
			return NativeAssets{}, waivers, err
		}
	}
	if err := projectNativeOverrides(&out, visible, &waivers, nil); err != nil {
		return NativeAssets{}, waivers, err
	}
	changes, err := CorrectionsReading(league, visible, now)
	if err != nil {
		return NativeAssets{}, waivers, err
	}
	out.Corrections = changes.Items
	return out, waivers, nil
}

// NativeSeedRetry reuses the recorded body even if the held mirror changed after the first attempt.
func NativeSeedRetry(records []Record, request string) (RawCommand, bool) {
	for _, r := range records {
		if r.Command.Request == request {
			return r.Command, true
		}
	}
	return RawCommand{}, false
}

// seedNativeAssets is the league's starting snapshot, cloned so projecting over it never changes a ledger body.
func seedNativeAssets(league string, records []Record) (NativeAssets, error) {
	if len(records) == 0 {
		return NativeAssets{}, fmt.Errorf("this app league has not been created")
	}
	out := NativeAssets{League: league, Revision: int64(len(records)), Source: "App league; no starting snapshot recorded"}
	for _, r := range records {
		if r.Command.Command != NativeSeed {
			continue
		}
		if out.Seeded || r.Command.Args.Native == nil {
			return NativeAssets{}, fmt.Errorf("the league has an invalid starting snapshot history")
		}
		sides, err := snapshotSides(records)
		if err != nil {
			return NativeAssets{}, err
		}
		seed := *r.Command.Args.Native
		seed.Sides = sides
		if err := seed.Validate(); err != nil {
			return NativeAssets{}, fmt.Errorf("read starting snapshot: %w", err)
		}
		seed.Champions = slices.Clone(seed.Champions)
		seed.StandingsOrder = slices.Clone(seed.StandingsOrder)
		seed.Franchises = slices.Clone(seed.Franchises)
		seed.Players = slices.Clone(seed.Players)
		seed.Picks = slices.Clone(seed.Picks)
		seed.PickHistory = slices.Clone(seed.PickHistory)
		seed.Adjustments = slices.Clone(seed.Adjustments)
		for i := range seed.Players {
			seed.Players[i].ContractSchedule = slices.Clone(seed.Players[i].ContractSchedule)
		}
		seed.Pool = slices.Clone(scopedOLineLots(seed))
		out.Seeded, out.Entry, out.Snapshot = true, r.Receipt.Entry, &seed
		out.Source = "App league; starting snapshot recorded from held data, never synced with MFL"
	}
	return out, nil
}

func rosterHistoryStart(observed time.Time, records []Record) time.Time {
	active := Replay(records).Active
	for _, r := range records {
		if !active[r.Receipt.Entry] || !RosterTimed(r.Command.Command) || r.Command.Command == CorrectPick {
			continue
		}
		effective, err := nativeEntryTime(r)
		if err == nil && effective.Before(observed) {
			observed = effective
		}
	}
	return observed
}
