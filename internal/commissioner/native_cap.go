package commissioner

import (
	"fmt"
	"strings"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/domain"
	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

type NativeCapCharge struct {
	ID          string        `json:"id"`
	Description string        `json:"description"`
	AmountCents *domain.Money `json:"amountCents"`
}

type NativeContractYears struct {
	Player string                     `json:"player"`
	Years  []nativecheck.SeasonAmount `json:"years"`
}

type NativeCapFranchise struct {
	nativecheck.CapState
	Franchise    string                `json:"franchise"`
	Name         string                `json:"name"`
	Abbreviation string                `json:"abbreviation"`
	Charges      []NativeCapCharge     `json:"charges"`
	Runway       []NativeCapYear       `json:"runway"`
	Contracts    []NativeContractYears `json:"contracts,omitempty"`
}

type NativeCapCheck struct {
	Corrections  []Correction         `json:"corrections,omitempty"`
	League       string               `json:"league"`
	Name         string               `json:"name"`
	Revision     int64                `json:"revision"`
	RosterSeason int                  `json:"rosterSeason"`
	RulesSeason  int                  `json:"rulesSeason"`
	Seeded       bool                 `json:"seeded"`
	Source       string               `json:"source"`
	Counting     string               `json:"counting"`
	Rules        []RuleLine           `json:"rules"`
	Franchises   []NativeCapFranchise `json:"franchises"`
}

type RawNativeCapScope struct {
	League     string `json:"league"`
	ViewerZone string `json:"viewerZone"`
}

func (r RawNativeCapScope) Validate() error {
	if strings.TrimSpace(r.League) != r.League || !strings.HasPrefix(r.League, "native.") ||
		r.League == "native." {
		return fmt.Errorf("choose an app league")
	}
	if r.ViewerZone == "" || strings.TrimSpace(r.ViewerZone) != r.ViewerZone || r.ViewerZone == "Local" {
		return fmt.Errorf("choose your timezone")
	}
	if _, err := time.LoadLocation(r.ViewerZone); err != nil {
		return fmt.Errorf("read viewer timezone: %w", err)
	}
	return nil
}

func NativeCapCheckReading(scope RawNativeCapScope, records []Record, now time.Time) (NativeCapCheck, error) {
	if err := scope.Validate(); err != nil {
		return NativeCapCheck{}, err
	}
	zone, err := time.LoadLocation(scope.ViewerZone)
	if err != nil {
		return NativeCapCheck{}, fmt.Errorf("read viewer timezone: %w", err)
	}
	league := scope.League
	base, err := ReadNativeBase(league, records, now)
	if err != nil {
		return NativeCapCheck{}, err
	}
	out := NativeCapCheck{League: league, Name: base.Directory.Name, Revision: int64(len(records)),
		RulesSeason: base.Rules.Season, Seeded: base.Assets.Seeded, Source: base.source(),
		Counting: "Committed salary counts active salaries, IR and taxi at the league's shares, " +
			"plus signed salary adjustments and dead money. Each counted salary and charge is rounded " +
			"to the league's money increment. Negative cap room is the amount over the cap.",
		Rules: capRuleLines(base.Rules, zone), Franchises: []NativeCapFranchise{}}
	if !base.Assets.Seeded {
		return out, nil
	}
	out.RosterSeason = base.Assets.Snapshot.Season
	changes, err := CorrectionsReading(league, records, now)
	if err != nil {
		return NativeCapCheck{}, err
	}
	out.Corrections = changes.Items
	cuts := capRunwayCuts(base.Records)
	grouped := groupCapInputs(base.Assets.Snapshot, out.RulesSeason)
	for _, seat := range base.Directory.Franchises {
		state, err := recordedCapState(base, seat.Franchise, grouped.players[seat.Franchise],
			grouped.charges[seat.Franchise], zone)
		if err != nil {
			return NativeCapCheck{}, fmt.Errorf("judge salary cap for %s: %w", seat.Name, err)
		}
		list, err := nativeCapCharges(grouped.details[seat.Franchise], state.QuantumCents)
		if err != nil {
			return NativeCapCheck{}, err
		}
		runway, err := nativeCapRunwayGrouped(base, seat.Franchise, grouped.rawPlayers[seat.Franchise],
			grouped.allCharges[seat.Franchise], cuts, NativeCapProjection{})
		if err != nil {
			return NativeCapCheck{}, err
		}
		contracts := nativeContractYearsGrouped(base.Rules.Season, grouped.rawPlayers[seat.Franchise])
		out.Franchises = append(out.Franchises, NativeCapFranchise{CapState: state, Franchise: seat.Franchise,
			Name: seat.Name, Abbreviation: seat.Abbreviation, Charges: list, Runway: runway, Contracts: contracts})
	}
	return out, nil
}

type capInputGroups struct {
	rawPlayers map[string][]NativePlayer
	players    map[string][]nativecheck.CapPlayer
	charges    map[string][]domain.Money
	details    map[string][]NativeCharge
	allCharges map[string][]NativeCharge
}

func groupCapInputs(snapshot *RawNativeSnapshot, season int) capInputGroups {
	g := capInputGroups{
		rawPlayers: map[string][]NativePlayer{},
		players:    map[string][]nativecheck.CapPlayer{},
		charges:    map[string][]domain.Money{},
		details:    map[string][]NativeCharge{},
		allCharges: map[string][]NativeCharge{},
	}
	for _, p := range snapshot.Players {
		g.rawPlayers[p.Franchise] = append(g.rawPlayers[p.Franchise], p)
		g.players[p.Franchise] = append(g.players[p.Franchise], nativecheck.CapPlayer{Salary: p.Salary, Status: p.Status})
	}
	for _, c := range snapshot.Adjustments {
		g.allCharges[c.Franchise] = append(g.allCharges[c.Franchise], c)
		if c.Season != 0 && c.Season != season {
			continue
		}
		g.charges[c.Franchise] = append(g.charges[c.Franchise], c.Amount)
		g.details[c.Franchise] = append(g.details[c.Franchise], c)
	}
	return g
}

func capRuleLines(rules leaguerules.RuleSet, zone *time.Location) []RuleLine {
	lines := RuleLines(rules, "cap.amount", "cap.enforcement", "cap.irShare", "cap.taxiShare", "cap.quantum")
	deadline := RuleLines(rules, "cap.complianceDeadline")
	if rules.Cap.ComplianceDeadline.State == leaguerules.IsKnown {
		deadline[0].Words = rules.Cap.ComplianceDeadline.Value.In(zone).Format("2 Jan 2006 at 3:04 PM MST")
	}
	return append(lines, deadline...)
}

func nativeCapCharges(charges []NativeCharge, quantum *domain.Money) ([]NativeCapCharge, error) {
	out := make([]NativeCapCharge, 0, len(charges))
	for _, charge := range charges {
		row := NativeCapCharge{ID: charge.ID, Description: charge.Description}
		if quantum != nil {
			amount, err := nativecheck.SnapCapMoney(charge.Amount, *quantum)
			if err != nil {
				return nil, fmt.Errorf("round salary adjustment %s: %w", charge.ID, err)
			}
			row.AmountCents = &amount
		}
		out = append(out, row)
	}
	return out, nil
}

func nativeContractYearsGrouped(season int, players []NativePlayer) []NativeContractYears {
	out := make([]NativeContractYears, 0, len(players))
	for _, p := range players {
		if p.ContractMissing {
			out = append(out, NativeContractYears{Player: p.ID, Years: []nativecheck.SeasonAmount{}})
			continue
		}
		out = append(out, NativeContractYears{Player: p.ID, Years: nativecheck.ExistingContractSchedule(
			season, nativecheck.Contract{Salary: p.Salary, Expiration: p.ExpirationYear,
				Schedule: p.ContractSchedule})})
	}
	return out
}

func recordedCapState(base NativeBase, franchise string, players []nativecheck.CapPlayer, charges []domain.Money, zone *time.Location) (nativecheck.CapState, error) {
	if words := base.Assets.Snapshot.missingContractWords(franchise); words != "" {
		return nativecheck.CapState{Words: words, Enforcement: words}, nil
	}
	state, err := nativecheck.CheckCap(base.Rules.Cap, players, charges, zone, ScopedDecisionExceptions(base.Records, ExceptionScope{Franchise: franchise}, base.Now)...)
	if err != nil {
		return nativecheck.CapState{}, fmt.Errorf("count recorded salary: %w", err)
	}
	return state, nil
}
