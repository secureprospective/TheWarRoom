package market

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/domain"
	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
	"github.com/secureprospective/TheWarRoom/internal/playerid"
)

// RawContractQuote asks what one action would cost on one native contract. Zero fields are "not said":
// each action decides which it needs.
type RawContractQuote struct {
	League      string       `json:"league"`
	Player      string       `json:"player"`
	Franchise   string       `json:"franchise,omitempty"`
	Action      string       `json:"action"`
	ViewerZone  string       `json:"viewerZone"`
	Years       int          `json:"years"`
	Level       int          `json:"level"`
	MoveCents   domain.Money `json:"moveCents"`
	AmountCents domain.Money `json:"amountCents"`
	Reason      string       `json:"reason"`
}

func (r RawContractQuote) Validate() error {
	if err := (commissioner.RawNativeCapScope{League: r.League, ViewerZone: r.ViewerZone}).Validate(); err != nil {
		//nolint:wrapcheck // Preserve the original refusal text across the package boundary.
		return err
	}
	id, err := playerid.New(r.Player)
	if err != nil || id.String() != r.Player {
		return fmt.Errorf("choose a player")
	}
	if strings.TrimSpace(r.Franchise) != r.Franchise || len(r.Franchise) > 200 {
		return fmt.Errorf("choose a franchise")
	}
	if !nativecheck.ContractAction(r.Action).Known() {
		return fmt.Errorf("choose a contract action")
	}
	if r.Years < 0 || r.Years > 99 || r.Level < 0 || r.Level > 99 || r.MoveCents < 0 || r.AmountCents < 0 ||
		len(r.Reason) > 200 {
		return fmt.Errorf("the years, tender level and amounts must be positive and reasonable")
	}
	return nil
}

// ContractCapEffect is what the action does to the franchise's counted salary this season.
type ContractCapEffect struct {
	BeforeCents *domain.Money `json:"beforeCents"`
	AfterCents  *domain.Money `json:"afterCents"`
	ChangeCents *domain.Money `json:"changeCents"`
	RoomCents   *domain.Money `json:"roomAfterCents"`
	Words       string        `json:"words"`
}

// ContractQuote is the whole answer for one contract action: allowed or refused with the plain reason, the
// new salary and years, the dead money by season, and the effect on the cap. The owner action that follows
// runs the same check, so what is quoted is what would be done.
type ContractQuote struct {
	League     string                     `json:"league"`
	Revision   int64                      `json:"revision"`
	Season     int                        `json:"season"`
	Player     string                     `json:"player"`
	Name       string                     `json:"name"`
	Franchise  string                     `json:"franchise"`
	Action     string                     `json:"action"`
	ActionName string                     `json:"actionName"`
	Allowed    bool                       `json:"allowed"`
	Priceable  bool                       `json:"priceable"`
	Reason     string                     `json:"reason"`
	Needs      []string                   `json:"needs"`
	Years      int                        `json:"years"`
	SalaryCent *domain.Money              `json:"salaryCents"`
	Salaries   []nativecheck.SeasonAmount `json:"salaries"`
	DeadMoney  []nativecheck.SeasonAmount `json:"deadMoney"`
	Relief     domain.Money               `json:"reliefCents"`
	Cap        *ContractCapEffect         `json:"cap"`
	Basis      []string                   `json:"basis"`
	Notes      []string                   `json:"notes"`
	Source     string                     `json:"source"`
}

// windowAction is the calendar's name for an action an owner can only take while a window is open. A
// retirement, a death and a cap relief are found by the commissioner, not taken by an owner, so no
// window governs them.
func windowAction(action nativecheck.ContractAction) (leaguerules.Action, bool) {
	switch action {
	case nativecheck.ActionTag, nativecheck.ActionExtension, nativecheck.ActionRestructure,
		nativecheck.ActionBuyout, nativecheck.ActionTender, nativecheck.ActionResign, nativecheck.ActionCut:
		return leaguerules.Action(action), true
	case nativecheck.ActionRetire, nativecheck.ActionDeath, nativecheck.ActionCapRelief:
		return "", false
	}
	return "", false
}

// OwnerContractWindow names the window action an owner's start of a contract action asks the gate for.
func OwnerContractWindow(action nativecheck.ContractAction) (leaguerules.Action, bool) {
	return windowAction(action)
}

// ContractActionOn is the owner's first check before an action: the league must have it on. It is the
// same switch the quote reads, so a quote and a start can never disagree about what is on.
func ContractActionOn(records []commissioner.Record, now time.Time, action nativecheck.ContractAction) error {
	rules, err := commissioner.RulesNow(records, now)
	if err != nil {
		//nolint:wrapcheck // Preserve the original refusal text across the package boundary.
		return err
	}
	refusal, needs := nativecheck.Availability(rules.Contracts, action)
	switch {
	case refusal != "":
		//nolint:wrapcheck // Preserve the original refusal text across the package boundary.
		return commissioner.Refused(errors.New(refusal))
	case needs != "":
		//nolint:wrapcheck // Preserve the original refusal text across the package boundary.
		return commissioner.Refused(errors.New(needs))
	}
	return nil
}

// QuoteContract is the one check for a native contract action. The preview reads it; the owner action
// will run it, so both ask the calendar's gate, count the same limits, price with the same rules and judge
// the same cap. A shut gate keeps the action refused even when its price is plain.
func QuoteContract(raw RawContractQuote, records []commissioner.Record, now time.Time, local *time.Location,
	facts nativecheck.Facts) (ContractQuote, error) {
	if err := raw.Validate(); err != nil {
		return ContractQuote{}, err
	}
	base, err := commissioner.ReadNativeBase(raw.League, records, now)
	if err != nil {
		//nolint:wrapcheck // Preserve the original refusal text across the package boundary.
		return ContractQuote{}, err
	}
	if base.Assets.Seeded {
		if player, ok := contractQuotePlayer(base.Assets.Snapshot, raw); ok {
			if before, found := commissioner.ContractDecisionBaseline(records, player.Franchise,
				player.ID, base.Rules.Season); found {
				player = before
				base = nativeBaseWithContractPlayer(base, player)
			}
			trail := contractDecisionTrail(records, player.Franchise, player.ID, base.Rules.Season)
			return quoteContractOnBase(raw, records, now, local, facts, base, trail, player.ContractSchedule)
		}
	}
	return quoteContractOnBase(raw, records, now, local, facts, base, nativecheck.Trail{}, nil)
}

// quoteContractOnBase shares the real quote checks with stacked scenarios without replacing an
// already-recorded owner decision. The caller supplies the simulated trail and contract schedule.
func quoteContractOnBase(raw RawContractQuote, records []commissioner.Record, now time.Time,
	local *time.Location, facts nativecheck.Facts, base commissioner.NativeBase, trail nativecheck.Trail,
	schedule []nativecheck.SeasonAmount) (ContractQuote, error) {
	if !base.Assets.Seeded {
		//nolint:wrapcheck // Preserve the original refusal text across the package boundary.
		return ContractQuote{}, commissioner.Refused(fmt.Errorf("this app league has no recorded rosters to quote"))
	}
	seed := base.Assets.Snapshot
	player, ok := contractQuotePlayer(seed, raw)
	if !ok {
		if raw.Franchise == "" {
			var franchises []string
			for _, side := range seed.SideNames() {
				if index := seed.PlayerOn(side, raw.Player); index >= 0 {
					franchises = append(franchises, seed.Players[index].Franchise)
				}
			}
			if len(franchises) > 1 {
				//nolint:wrapcheck // Preserve the original refusal text across the package boundary.
				return ContractQuote{}, commissioner.Refused(fmt.Errorf("choose a franchise for this player: %s",
					strings.Join(franchises, ", ")))
			}
		}
		//nolint:wrapcheck // Preserve the original refusal text across the package boundary.
		return ContractQuote{}, commissioner.Refused(fmt.Errorf("choose a player on this app league's recorded roster"))
	}
	action := nativecheck.ContractAction(raw.Action)
	gate := commissioner.Gate{Open: true}
	var err error
	if window, gated := windowAction(action); gated {
		gate, err = commissioner.NativeActionGate(raw.League, records, player.Franchise, window, now, local)
		if err != nil {
			// A calendar refusal blocks acting, not reading a contract's known price.
			gate = commissioner.Gate{Sentence: fmt.Sprintf("Cannot date this action: %v", err)}
		}
	}
	in := contractCheck{raw: raw, action: action, base: base, player: player, gate: gate, facts: facts,
		trail: trail, revision: int64(len(records)), zone: local, schedule: schedule}
	return checkContract(in)
}

func contractQuotePlayer(seed *commissioner.RawNativeSnapshot, raw RawContractQuote) (commissioner.NativePlayer, bool) {
	player, ok := recordedPlayer(seed, raw.Player)
	if raw.Franchise == "" {
		return player, ok
	}
	index := seed.PlayerOf(raw.Franchise, raw.Player)
	if index < 0 {
		return commissioner.NativePlayer{}, false
	}
	return seed.Players[index], true
}

func nativeBaseWithContractPlayer(base commissioner.NativeBase, player commissioner.NativePlayer) commissioner.NativeBase {
	seed := *base.Assets.Snapshot
	seed.Players = append([]commissioner.NativePlayer(nil), seed.Players...)
	if index := seed.PlayerOf(player.Franchise, player.ID); index >= 0 {
		seed.Players[index] = player
	}
	assets := base.Assets
	assets.Snapshot = &seed
	base.Assets = assets
	return base
}

// recordedPlayer is the player's one recorded copy. With a pool per side a quote by player alone could
// mean either side's copy, so it is refused rather than guessed.
func recordedPlayer(seed *commissioner.RawNativeSnapshot, id string) (commissioner.NativePlayer, bool) {
	var found []commissioner.NativePlayer
	for _, side := range append([]string{""}, seed.SideNames()...) {
		if i := seed.PlayerOn(side, id); i >= 0 {
			found = append(found, seed.Players[i])
		}
	}
	if len(found) != 1 {
		return commissioner.NativePlayer{}, false
	}
	return found[0], true
}

// contractCheck is what checkContract judges: the rules and rosters, the player, and the calendar's answer.
type contractCheck struct {
	raw      RawContractQuote
	action   nativecheck.ContractAction
	base     commissioner.NativeBase
	player   commissioner.NativePlayer
	gate     commissioner.Gate
	facts    nativecheck.Facts
	trail    nativecheck.Trail
	revision int64
	zone     *time.Location
	schedule []nativecheck.SeasonAmount
}

type decisionKey struct {
	franchise, player string
	season            int
}

// latestContractDecisions keeps the latest active owner choice for each franchise, player and season.
func latestContractDecisions(records []commissioner.Record) map[decisionKey]commissioner.Record {
	active := commissioner.Replay(records).Active
	latest := map[decisionKey]commissioner.Record{}
	for _, record := range records {
		decision := record.Command.Args.ContractDecision
		outcome := record.Command.Args.ContractDecisionOutcome
		if record.Command.Command == commissioner.ContractDecisionSet && decision != nil && outcome != nil &&
			active[record.Receipt.Entry] {
			latest[decisionKey{decision.Franchise, decision.Player, outcome.Season}] = record
		}
	}
	return latest
}

// contractDecisionTrail counts only the latest active owner choice for each player and season. The
// target's current choice is excluded so a replacement is priced against its original contract. Owner
// decisions are extensions, tags, tenders and re-signs (OwnerContractDecisionActions); restructures are
// never owner decisions, so they never enter this trail.
func contractDecisionTrail(records []commissioner.Record, franchise, player string, season int) nativecheck.Trail {
	return decisionTrailFrom(latestContractDecisions(records), franchise, player, season)
}

// decisionTrailFrom is contractDecisionTrail for a caller that already holds the latest decisions.
func decisionTrailFrom(latest map[decisionKey]commissioner.Record, franchise, player string,
	season int) nativecheck.Trail {
	trail := nativecheck.Trail{Used: map[nativecheck.ContractAction]int{}}
	tags := map[int]nativecheck.Pricing{}
	for id, record := range latest {
		action := nativecheck.ContractAction(record.Command.Args.ContractDecision.Action)
		if id.franchise != franchise {
			continue
		}
		if id.season == season {
			if id.player != player {
				trail.Used[action]++
			}
			continue
		}
		if id.player != player {
			continue
		}
		if action == nativecheck.ActionExtension {
			trail.Extensions++
		}
		if action == nativecheck.ActionTag {
			tags[id.season] = record.Command.Args.ContractDecisionOutcome.Pricing
		}
	}
	trail.ConsecutiveTags, trail.FirstTag = consecutiveTags(tags, season, trail.FirstTag)
	return trail
}

func consecutiveTags(tags map[int]nativecheck.Pricing, season int, first domain.Money) (int, domain.Money) {
	count := 0
	for year := season - 1; year > 0; year-- {
		price, tagged := tags[year]
		if !tagged {
			break
		}
		count++
		if price.Salary != nil {
			first = *price.Salary
		}
	}
	return count, first
}

// checkContract prices the action and then lets the calendar and the cap have their say. It is a pure
// reading: nothing is recorded.
func checkContract(in contractCheck) (ContractQuote, error) {
	if err := in.base.Assets.Snapshot.CheckContracts(""); err != nil {
		return ContractQuote{}, fmt.Errorf("quote contract: %w", commissioner.Refused(err))
	}
	fact := in.facts[in.player.ID]
	name := fact.Name
	if name == "" {
		name = "Player " + in.player.ID
	}
	schedule := in.schedule
	if schedule == nil {
		schedule = in.player.ContractSchedule
	}
	priced, err := nativecheck.PriceContract(nativecheck.Input{Rules: in.base.Rules, Trail: in.trail,
		Contract: nativecheck.Contract{Player: in.player.ID, Name: name, Position: fact.Position,
			PositionHeld: fact.Position != "", Salary: in.player.Salary, Expiration: in.player.ExpirationYear,
			Status: in.player.ContractStatus, Schedule: schedule},
		Ask: nativecheck.Ask{Years: in.raw.Years, Level: in.raw.Level, Move: in.raw.MoveCents,
			Amount: in.raw.AmountCents, Reason: in.raw.Reason},
		Market: positionSalaries(in.base.Assets.Snapshot, in.facts, fact.Position)}, in.action)
	if err != nil {
		return ContractQuote{}, fmt.Errorf("price the contract action: %w", err)
	}
	q := in.quoteFrom(name, priced)
	capRefused := false
	if priced.Refusal == "" && len(priced.Needs) == 0 {
		if capRefused, err = in.addCap(&q, priced); err != nil {
			return ContractQuote{}, err
		}
	}
	q.Priceable = priced.Refusal == "" && len(priced.Needs) == 0 && len(q.Needs) == 0 && !capRefused
	in.decide(&q, priced.Refusal, capRefused)
	return q, nil
}

func (in contractCheck) quoteFrom(name string, p nativecheck.Pricing) ContractQuote {
	q := ContractQuote{League: in.raw.League, Revision: in.revision, Season: in.base.Rules.Season,
		Player: in.player.ID, Name: name, Franchise: in.player.Franchise, Action: in.raw.Action,
		ActionName: in.action.Name(), Needs: append([]string{}, p.Needs...), Years: p.Years, SalaryCent: p.Salary,
		Salaries:  append([]nativecheck.SeasonAmount{}, p.Schedule...),
		DeadMoney: append([]nativecheck.SeasonAmount{}, p.Dead...), Relief: p.Relief,
		Basis: append([]string{}, p.Basis...), Notes: append([]string{}, p.Notes...),
		Source: "App league; priced from this league's own rules and recorded contract, never from MFL"}
	for _, seat := range in.base.Directory.Franchises {
		if seat.Franchise == in.player.Franchise {
			q.Franchise = seat.Name
		}
	}
	return q
}

// decide sets the verdict. A missing ruling or a refused price comes first, because no calendar or cap
// makes an unpriceable action possible; then the calendar; then the cap.
func (in contractCheck) decide(q *ContractQuote, refusal string, capRefused bool) {
	switch {
	case refusal != "":
		q.Reason = refusal
	case len(q.Needs) > 0:
		q.Reason = q.Needs[0]
	case !in.gate.Open:
		q.Reason = in.gate.Sentence
	case capRefused:
		q.Reason = q.Cap.Words
	}
	q.Allowed = q.Reason == ""
}

func positionSalaries(seed *commissioner.RawNativeSnapshot, facts nativecheck.Facts, position leaguerules.Position) []domain.Money {
	if position == "" {
		return nil
	}
	var out []domain.Money
	for _, p := range seed.Players {
		if facts[p.ID].Position == position {
			out = append(out, p.Salary)
		}
	}
	return out
}
