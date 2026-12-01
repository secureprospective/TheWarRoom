package commissioner

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

// projectNativeOverrides starts from cloned seed slices; neither ledger bodies nor held inputs mutate. visit, when
// given, sees the assets after each entry is applied.
func projectNativeOverrides(assets *NativeAssets, records []Record, waivers *MarketBook, visit func(*NativeAssets)) error {
	active := Replay(records).Active
	order, backdated, err := nativeEffectiveOrder(records)
	if err != nil {
		return err
	}
	wanted := contractTargets(records)
	needsContracts := len(wanted) != 0
	since := 0
	if visit == nil && !backdated && !needsContracts {
		since, err = resumeClosedNative(assets, records, waivers)
		if err != nil {
			return err
		}
	}
	contracts := map[string]NativePlayer{}
	if needsContracts {
		rememberNativeContracts(assets, contracts, nil, wanted)
	}
	for _, i := range order {
		if i < since {
			continue
		}
		record := records[i]
		if !active[record.Receipt.Entry] {
			continue
		}
		if needsContracts && (RosterTimed(record.Command.Command) || record.Command.Command == DraftChange) {
			rememberNativeContracts(assets, contracts, record.Command.Args.Correction, wanted)
		}
		if err := projectNativeEntry(assets, records, i, waivers, contracts); err != nil {
			return err
		}
		if visit != nil {
			visit(assets)
		}
	}
	return nil
}

func projectSeededMarket(assets *NativeAssets, waivers *MarketBook, record Record, records []Record) error {
	if WaiverCommand(record.Command.Command) {
		if !assets.Seeded {
			return fmt.Errorf("record starting assets before waiver actions")
		}
		return projectWaiver(assets.Snapshot, waivers, record, records)
	}
	if !assets.Seeded {
		return fmt.Errorf("record starting assets before bid actions")
	}
	return projectBid(assets.Snapshot, waivers, record)
}

// projectNativeEntry applies one active ledger entry to the native assets.
func projectNativeEntry(assets *NativeAssets, records []Record, i int, waivers *MarketBook, contracts map[string]NativePlayer) error {
	record := records[i]
	if TradeCommand(record.Command.Command) {
		return projectNativeTrade(assets, waivers, record)
	}
	if WaiverCommand(record.Command.Command) || BidCommand(record.Command.Command) {
		return projectSeededMarket(assets, waivers, record, records)
	}
	switch record.Command.Command {
	case OLineAuctionClose:
		return projectOLineClose(assets.Snapshot, waivers, record.Command.Args.OLineOutcome)
	case RulesSet:
		return projectTeamsChange(assets, record)
	case CorrectRoster, CorrectTransaction, CorrectProvenance, CorrectPick, RuleException:
		return applyAssetCorrection(assets.Snapshot, contracts, record)
	case SeasonRollover:
		return applyNativeRollover(assets, record)
	case ContractDecisionSet:
		return applyContractDecision(assets.Snapshot, records, i)
	case DraftPick, DraftSale, DraftAssign, DraftInsert, DraftChange, DraftArchive:
		projectDraftEntry(assets.Snapshot, record)
	case ContractEdit, CapAdjust, CapRelief, ReserveException:
		if !assets.Seeded {
			return fmt.Errorf("a native correction has no starting assets")
		}
		value, err := decodeOverride(record.Command.Command, record.Command.Args)
		if err != nil {
			return err
		}
		rules, err := RulesNow(records[:i+1], record.Receipt.RecordedAt)
		if err != nil {
			return err
		}
		return applyNativeOverride(assets.Snapshot, record, value, rules.Season)
	}
	return nil
}

// projectDraftEntry applies a live draft entry: a pick, a commissioner's tray move or the draft's close.
func applyContractDecision(seed *RawNativeSnapshot, records []Record, index int) error {
	record := records[index]
	choice := record.Command.Args.ContractDecision
	outcome := record.Command.Args.ContractDecisionOutcome
	if seed == nil || choice == nil || outcome == nil {
		return fmt.Errorf("the contract decision has no recorded result")
	}
	latest, ok := LatestContractDecision(records, choice.Franchise, choice.Player, outcome.Season)
	if !ok || latest.Receipt.Entry != record.Receipt.Entry {
		return nil
	}
	playerIndex := seed.PlayerOf(choice.Franchise, choice.Player)
	if playerIndex < 0 {
		return fmt.Errorf("the contract decision player is not on its recorded franchise")
	}
	current := seed.Players[playerIndex]
	if current.Salary != outcome.Before.Salary || current.ExpirationYear != outcome.Before.ExpirationYear ||
		current.ContractStatus != outcome.Before.ContractStatus || !slices.Equal(current.ContractSchedule, outcome.Before.ContractSchedule) {
		return fmt.Errorf("the contract decision does not follow its recorded contract")
	}
	seed.Players[playerIndex] = outcome.After
	return nil
}

func projectDraftEntry(seed *RawNativeSnapshot, record Record) {
	switch record.Command.Command {
	case DraftPick:
		applyDraftPick(seed, record)
	case DraftSale:
		applyDraftSale(seed, record)
	case DraftAssign, DraftInsert:
		applyDraftTray(seed, record)
	case DraftChange:
		applyDraftChange(seed, record)
	case DraftArchive:
		applyDraftClose(seed, record)
	}
}

func applyNativeOverride(seed *RawNativeSnapshot, record Record, value RawNativeOverride, season int) error {
	if record.Command.Command == CapAdjust {
		for _, franchise := range seed.Franchises {
			if franchise.ID == value.Franchise {
				seed.Adjustments = append(seed.Adjustments, NativeCharge{ID: record.Receipt.Entry,
					Franchise: value.Franchise, Amount: *value.Amount, Season: value.Season,
					Description: "Commissioner salary adjustment: " + record.Command.Reason})
				return nil
			}
		}
		return fmt.Errorf("choose a franchise in this app league")
	}
	side, err := seed.TargetSide(value.Franchise)
	if err != nil {
		return err
	}
	if i := seed.PlayerOn(side, value.Player); i >= 0 {
		player := &seed.Players[i]
		if value.Franchise != "" && player.Franchise != value.Franchise {
			return fmt.Errorf("choose a player on that franchise's recorded roster")
		}
		switch record.Command.Command {
		case ContractEdit:
			expiration := season + *value.Years - 1
			if expiration > 9999 {
				return fmt.Errorf("the contract ends beyond the supported calendar")
			}
			player.Salary, player.ExpirationYear = *value.Salary, expiration
			player.ContractMissing = false
		case CapRelief:
			seed.Adjustments = append(seed.Adjustments, NativeCharge{ID: record.Receipt.Entry,
				Franchise: player.Franchise, Amount: -*value.Amount, Season: season,
				Description: "Salary relief for player " + player.ID + ": " + record.Command.Reason})
		case ReserveException:
			// The target is checked here; the reserve reader applies time and bucket scope.
		}
		return nil
	}
	return fmt.Errorf("choose a player on this app league's recorded roster")
}

func applyReserveExceptions(verdicts []nativecheck.ReserveVerdict, records []Record, now time.Time,
	franchise string, perSide bool) error {
	active := Replay(records).Active
	for _, record := range records {
		if record.Command.Command != ReserveException || !active[record.Receipt.Entry] {
			continue
		}
		value, err := decodeOverride(record.Command.Command, record.Command.Args)
		if err != nil {
			return err
		}
		if (perSide && value.Franchise == "") || (value.Franchise != "" && value.Franchise != franchise) {
			continue
		}
		if value.Until != "" {
			until, parseErr := time.Parse(time.RFC3339Nano, value.Until)
			if parseErr != nil {
				return fmt.Errorf("read exception expiry: %w", parseErr)
			}
			if !now.Before(until) {
				continue
			}
		}
		for i := range verdicts {
			verdict := &verdicts[i]
			if verdict.Player != value.Player || strings.ToLower(verdict.Squad) != value.Bucket {
				continue
			}
			verdict.Standing = nativecheck.Stays
			verdict.Words = "May stay on " + verdict.Squad + ": commissioner exception — " + record.Command.Reason
		}
	}
	return nil
}

func projectNativeTrade(assets *NativeAssets, book *MarketBook, record Record) error {
	if !assets.Seeded {
		return fmt.Errorf("record starting assets before trading")
	}
	return projectTrade(assets.Snapshot, book, record)
}

// Support entries keep receipt order. Only roster moves have independent effective times.
func nativeEntryTime(r Record) (time.Time, error) {
	if RosterTimed(r.Command.Command) {
		return r.Command.EffectiveTime(r.Receipt.RecordedAt)
	}
	return r.Receipt.RecordedAt, nil
}

func nativeRecordsAt(records []Record, at time.Time) ([]Record, error) {
	visible := make([]Record, 0, len(records))
	for _, r := range records {
		effective, err := nativeEntryTime(r)
		if err != nil {
			return nil, err
		}
		// The starting observation may have been received later than it was observed.
		if r.Command.Command == Create || r.Command.Command == NativeSeed || !effective.After(at) {
			visible = append(visible, r)
		}
	}
	return visible, nil
}

func nativeEffectiveOrder(records []Record) ([]int, bool, error) {
	order := make([]int, len(records))
	times := make([]time.Time, len(records))
	revisions := make([]int64, len(records))
	backdated := false
	for i, r := range records {
		at, err := nativeEntryTime(r)
		if err != nil {
			return nil, false, err
		}
		order[i], times[i], revisions[i] = i, at, r.Receipt.Revision
		if revisions[i] == 0 {
			revisions[i] = math.MaxInt64 // Proposed records follow durable entries at the same instant.
		}
		backdated = backdated || !at.Equal(r.Receipt.RecordedAt)
	}
	slices.SortStableFunc(order, func(a, b int) int {
		if c := times[a].Compare(times[b]); c != 0 {
			return c
		}
		return cmp.Compare(revisions[a], revisions[b])
	})
	return order, backdated, nil
}

// rememberNativeContracts keeps the last recorded contract of each wanted player, per side. Only a roster
// correction that adds a player reads it back, so only the players those corrections name are kept.
func rememberNativeContracts(assets *NativeAssets, contracts map[string]NativePlayer, target *RawCorrection, wanted map[string]bool) {
	if !assets.Seeded {
		return
	}
	players := assets.Snapshot.Players
	if target != nil && target.Player != "" {
		targetSide := assets.Snapshot.SideOf(target.Franchise)
		for _, p := range players {
			if p.ID == target.Player && wanted[p.ID] && assets.Snapshot.SideOf(p.Franchise) == targetSide {
				contracts[targetSide+"/"+p.ID] = p
				return
			}
		}
		return
	}
	for _, p := range players {
		if wanted[p.ID] {
			contracts[assets.Snapshot.SideOf(p.Franchise)+"/"+p.ID] = p
		}
	}
}

// contractTargets names every player a roster correction adds (applyAssetCorrection reads his last contract).
func contractTargets(records []Record) map[string]bool {
	var out map[string]bool
	for _, r := range records {
		if c := r.Command.Args.Correction; r.Command.Command == CorrectRoster && c != nil && c.Action == "add" {
			if out == nil {
				out = map[string]bool{}
			}
			out[c.Player] = true
		}
	}
	return out
}
