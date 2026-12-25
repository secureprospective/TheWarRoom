package commissioner

import (
	"fmt"
	"strings"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/engine/rookiedraft"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
	"github.com/secureprospective/TheWarRoom/internal/playerid"
)

// DraftPickInput is an owner's choice of rookie for the pick their franchise has on the clock.
type DraftPickInput struct {
	League    string `json:"league"`
	Season    int    `json:"season"`
	Franchise string `json:"franchise"`
	Player    string `json:"player"`
	Request   string `json:"request"`
	Expected  int64  `json:"expected"`
	// Startup makes the pick in the league's startup draft.
	Startup bool `json:"startup,omitempty"`
}

func (i DraftPickInput) Validate() error {
	if !strings.HasPrefix(i.League, "native.") || i.League == "native." || strings.TrimSpace(i.League) != i.League ||
		i.Season < 1 || i.Season > 9999 || blank(i.Franchise) || blank(i.Player) || blank(i.Request) ||
		i.Expected < 1 {
		return fmt.Errorf("choose an app league, draft season, your franchise, a rookie and a request")
	}
	return nil
}

// PlanDraftPick judges a pick against the draft as it stands at an instant: it must be this franchise's
// turn, the player an unowned rookie of the season, and the contract must fit the roster and the cap. It
// returns the command to record, carrying the slot and the contract fixed now. Every refusal is in words.
func PlanDraftPick(in DraftPickInput, records []Record, facts nativecheck.Facts, at time.Time,
	local *time.Location, standings DraftStandings) (RawCommand, error) {
	return planDraftPick(in, records, facts, at, local, standings, false)
}

// PlanDraftPickOnClock plans for the live slot, leaving earlier expired picks owed to the owner.
func PlanDraftPickOnClock(in DraftPickInput, records []Record, facts nativecheck.Facts, at time.Time,
	local *time.Location, standings DraftStandings) (RawCommand, error) {
	return planDraftPick(in, records, facts, at, local, standings, true)
}

func planDraftPick(in DraftPickInput, records []Record, facts nativecheck.Facts, at time.Time,
	local *time.Location, standings DraftStandings, liveOnly bool) (RawCommand, error) {
	if err := in.Validate(); err != nil {
		return RawCommand{}, Refused(err)
	}
	if len(records) == 0 || !leagueFranchise(records, in.Franchise) {
		return RawCommand{}, Refused(fmt.Errorf("choose a franchise in this app league"))
	}
	id, err := playerid.New(in.Player)
	if err != nil || id.String() != in.Player {
		return RawCommand{}, Refused(fmt.Errorf("choose a rookie from this season's player pool"))
	}
	key := pickKey(records, in)
	basis, err := readDraft(records, key, at, standings)
	if err != nil {
		return RawCommand{}, err
	}
	return planDraftPickWithBasis(in, records, facts, at, local, basis, nil, liveOnly)
}

func planDraftPickWithBasis(in DraftPickInput, records []Record, facts nativecheck.Facts, at time.Time,
	local *time.Location, basis draftBasis, preloadedAssets *NativeAssets, liveOnly bool) (RawCommand, error) {
	if err := in.Validate(); err != nil {
		return RawCommand{}, Refused(err)
	}
	if len(records) == 0 || !leagueFranchise(records, in.Franchise) {
		return RawCommand{}, Refused(fmt.Errorf("choose a franchise in this app league"))
	}
	id, err := playerid.New(in.Player)
	if err != nil || id.String() != in.Player {
		return RawCommand{}, Refused(fmt.Errorf("choose a rookie from this season's player pool"))
	}
	key := pickKey(records, in)
	if basis.key != key {
		return RawCommand{}, Refused(fmt.Errorf("the automatic pick no longer matches the slot on the clock"))
	}
	if err := draftPickReady(basis); err != nil {
		return RawCommand{}, err
	}

	if _, held := facts[in.Player]; in.Startup && !held {
		return RawCommand{}, Refused(fmt.Errorf("choose a player from this draft's pool"))
	}
	var assets NativeAssets
	if preloadedAssets != nil {
		assets = *preloadedAssets
	} else {
		var err error
		assets, err = NativeAssetsReading(in.League, RecordsThrough(records, at))
		if err != nil {
			return RawCommand{}, err
		}
	}
	if err := assets.CheckContracts(in.Franchise); err != nil {
		return RawCommand{}, Refused(err)
	}
	previewSelection := rookiedraft.PreviewSelection
	if liveOnly {
		previewSelection = rookiedraft.PreviewLiveSelection
	}
	preview, err := previewSelection(basis.rules, basis.draft, in.Franchise, candidateFrom(facts, in),
		pickBasis(assets, basis, in, facts, local, records, at))
	if err != nil {
		return RawCommand{}, Refused(err)
	}
	selection := RawDraftSelection{
		Franchise: in.Franchise, Player: in.Player, EntrySeason: in.Season,
		Round: preview.Pick.Round, Slot: preview.Pick.Slot,
		Original: preview.Pick.Original, Terms: preview.Terms,
	}
	return RawCommand{League: in.League, Command: DraftPick, Expected: in.Expected, Request: in.Request,
		Args: RawArgs{Draft: &RawDraftArgs{Season: in.Season, Startup: in.Startup, Side: key.Side, Pick: &selection}}, Effective: "now",
		Visibility: "league"}, nil
}

// pickKey is the franchise's side's draft, or the only draft in a single-pool league.
func pickKey(records []Record, in DraftPickInput) DraftKey {
	key := startupKeyOf(records, in.Franchise)
	key.Season, key.Startup = in.Season, in.Startup
	return key
}

func candidateFrom(facts nativecheck.Facts, in DraftPickInput) rookiedraft.Candidate {
	candidate := rookiedraft.Candidate{ID: in.Player}
	if f, ok := facts[in.Player]; ok && f.DraftYearHeld {
		candidate.EntrySeason = f.DraftYear
	}
	return candidate
}

func pickBasis(assets NativeAssets, basis draftBasis, in DraftPickInput, facts nativecheck.Facts,
	local *time.Location, records []Record, at time.Time) rookiedraft.SelectionBasis {
	out := rookiedraft.SelectionBasis{Pool: basis.pool, Exceptions: ScopedDecisionExceptions(records, ExceptionScope{Franchise: in.Franchise, Player: in.Player}, at), Season: in.Season, Facts: facts, Local: local}
	if !assets.Seeded {
		return out
	}
	for _, p := range assets.Snapshot.Players {
		if assets.Snapshot.SideOf(p.Franchise) != basis.key.Side {
			continue
		}
		out.Players = append(out.Players, rookiedraft.PlayerContract{ID: p.ID, Franchise: p.Franchise,
			Salary: p.Salary, Status: p.Status})
	}
	for _, c := range assets.Snapshot.Adjustments {
		if c.Franchise == in.Franchise && (c.Season == 0 || c.Season == basis.rules.Season) {
			out.Charges = append(out.Charges, c.Amount)
		}
	}
	return out
}

// RetriedDraftPick returns the receipt of a pick already recorded under the same request, so a retried
// request lands once. A request key reused for anything else is refused.
func RetriedDraftPick(in DraftPickInput, principal string, records []Record) (Receipt, bool, error) {
	for _, r := range records {
		if r.Command.Request != in.Request {
			continue
		}
		d := r.Command.Args.Draft
		if r.Command.Command != DraftPick || !SamePrincipal(records, r.Principal, principal) || d.Season != in.Season || d.Startup != in.Startup ||
			d.Pick.Franchise != in.Franchise || d.Pick.Player != in.Player {
			return Receipt{}, false, Refused(fmt.Errorf("this request was already used for a different change"))
		}
		return r.Receipt, true, nil
	}
	return Receipt{}, false, nil
}

func draftPickReady(basis draftBasis) error {
	if basis.words != "" {
		return Refused(fmt.Errorf("the draft is not ready: %s", strings.TrimSuffix(basis.words, ".")))
	}
	if basis.closed != nil {
		return Refused(fmt.Errorf("the %s is closed", basis.key.noun()))
	}
	if basis.draft.OnClock != nil && basis.draft.OnClock.Paused {
		return Refused(fmt.Errorf("the draft clock is paused; wait for the commissioner to resume it"))
	}
	return nil
}
