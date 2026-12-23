package commissioner

import (
	"cmp"
	"fmt"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/domain"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

// NativeCapYear separates dead money from the other counted commitments. Missing rulings stay absent.
type NativeCapYear struct {
	Season         int           `json:"season"`
	CommittedCents *domain.Money `json:"committedCents"`
	DeadCents      *domain.Money `json:"deadCents"`
	CapCents       *domain.Money `json:"capCents"`
	RoomCents      *domain.Money `json:"roomCents"`
}

// NativeCapRunway projects held flat contracts and dated charges over the league's contract horizon
// using today's cap rules, without assuming renewals, future moves or cap growth. The horizon is the
// longer of the league's maximum contract years and this franchise's last player expiration. Standing
// charges persist; a contract without an end year stays unchanged, as it does at rollover.
type NativeCapProjection struct {
	Salaries map[string][]nativecheck.SeasonAmount
	Removed  map[string]bool
	Charges  []NativeCharge
}

func NativeCapRunway(base NativeBase, franchise string) ([]NativeCapYear, error) {
	return NativeCapRunwayProjected(base, franchise, NativeCapProjection{})
}

func NativeCapRunwayProjected(base NativeBase, franchise string, projection NativeCapProjection) ([]NativeCapYear, error) {
	seed := base.Assets.Snapshot
	cuts := capRunwayCuts(base.Records)
	players := filterFranchisePlayers(seed.Players, franchise)
	charges := filterFranchiseCharges(seed.Adjustments, franchise, projection.Charges)
	return nativeCapRunwayGrouped(base, franchise, players, charges, cuts, projection)
}

func capRunwayCuts(records []Record) map[string]bool {
	cuts := make(map[string]bool, len(records))
	for _, record := range records {
		cuts[record.Receipt.Entry] = record.Command.Command == RosterCut || (record.Command.Command == RosterAdd &&
			record.Command.Args.Waiver != nil && record.Command.Args.Waiver.Drop != "")
	}
	return cuts
}

func filterFranchisePlayers(players []NativePlayer, franchise string) []NativePlayer {
	var out []NativePlayer
	for _, p := range players {
		if p.Franchise == franchise {
			out = append(out, p)
		}
	}
	return out
}

func filterFranchiseCharges(baseCharges []NativeCharge, franchise string, extra []NativeCharge) []NativeCharge {
	var out []NativeCharge
	for _, c := range baseCharges {
		if c.Franchise == franchise {
			out = append(out, c)
		}
	}
	for _, c := range extra {
		if c.Franchise == franchise {
			out = append(out, c)
		}
	}
	return out
}

func nativeCapRunwayGrouped(base NativeBase, franchise string, players []NativePlayer,
	projectedCharges []NativeCharge, cuts map[string]bool,
	projection NativeCapProjection) ([]NativeCapYear, error) {
	seed, rules := base.Assets.Snapshot, base.Rules
	horizon := runwayHorizonGrouped(players, rules.Season, rules.Contracts.MaximumYears.Value)
	for _, schedule := range projection.Salaries {
		horizon = max(horizon, lastScheduleSeason(schedule)-rules.Season+1)
	}
	missing := seed.CheckContracts(franchise)
	out := make([]NativeCapYear, 0, horizon)
	for season := rules.Season; season < rules.Season+horizon; season++ {
		capPlayers := runwayPlayersGrouped(players, projection, season)
		charges, liveCharges := runwayChargesGrouped(projectedCharges, cuts, season)
		total, err := nativecheck.CheckCap(rules.Cap, capPlayers, charges, time.UTC)
		if err != nil {
			return nil, fmt.Errorf("count cap runway for %s in %d: %w", franchise, season, err)
		}
		live, err := nativecheck.CheckCap(rules.Cap, capPlayers, liveCharges, time.UTC)
		if err != nil {
			return nil, fmt.Errorf("count commitments for %s in %d: %w", franchise, season, err)
		}
		dead, counted, err := nativecheck.CountedChange(live, total)
		if err != nil {
			return nil, fmt.Errorf("count dead cap for %s in %d: %w", franchise, season, err)
		}
		row := capRunwayYear(season, live, total, dead, counted, missing)
		out = append(out, row)
	}
	return out, nil
}

func runwayPlayersGrouped(franchisePlayers []NativePlayer, projection NativeCapProjection,
	season int) []nativecheck.CapPlayer {
	players := make([]nativecheck.CapPlayer, 0, len(franchisePlayers))
	for _, player := range franchisePlayers {
		schedule := projection.Salaries[player.ID]
		if len(schedule) == 0 {
			schedule = player.ContractSchedule
		}
		lastSeason := max(player.ExpirationYear, lastScheduleSeason(schedule))
		if !projection.Removed[player.ID] && cmp.Or(lastSeason, season) >= season {
			players = append(players, nativecheck.CapPlayer{Salary: projectedSalary(schedule, season, player.Salary),
				Status: player.Status})
		}
	}
	return players
}

func runwayChargesGrouped(projected []NativeCharge, cuts map[string]bool, season int) (
	[]domain.Money, []domain.Money) {
	charges, live := make([]domain.Money, 0, len(projected)), make([]domain.Money, 0, len(projected))
	for _, charge := range projected {
		if charge.Season != 0 && charge.Season != season {
			continue
		}
		charges = append(charges, charge.Amount)
		if charge.Kind != deadMoney && !cuts[charge.ID] {
			live = append(live, charge.Amount)
		}
	}
	return charges, live
}

func lastScheduleSeason(schedule []nativecheck.SeasonAmount) int {
	last := 0
	for _, cell := range schedule {
		last = max(last, cell.Season)
	}
	return last
}

func projectedSalary(schedule []nativecheck.SeasonAmount, season int, fallback domain.Money) domain.Money {
	for _, cell := range schedule {
		if cell.Season == season {
			return cell.Cents
		}
	}
	return fallback
}

func runwayHorizonGrouped(players []NativePlayer, firstSeason, maxYears int) int {
	horizon := max(maxYears, 1)
	for _, p := range players {
		horizon = max(horizon, p.ExpirationYear-firstSeason+1)
	}
	return horizon
}

func capRunwayYear(season int, live, total nativecheck.CapState, dead domain.Money, counted bool, missing error) NativeCapYear {
	row := NativeCapYear{Season: season, CapCents: total.CapCents}
	if missing != nil {
		return row
	}
	row.CommittedCents, row.RoomCents = live.CommittedCents, total.RoomCents
	if counted {
		row.DeadCents = &dead
	}
	return row
}
