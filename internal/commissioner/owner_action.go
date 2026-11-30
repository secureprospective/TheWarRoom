package commissioner

// OwnerActionFranchise is the franchise an own-team command acts for: the commands any seated owner runs on
// their own team (lineup, direction, draft pick, auction nomination and bid, autodraft, waiver and bid
// market moves, contract decisions, trades), or "" for every other command. Admission uses it to tell an owner acting for
// their own team from a commissioner using commissioner powers (ADR 0009); the command's own authorization
// still decides whether the owner may act.
func OwnerActionFranchise(raw RawCommand) string {
	if f := ownerMarketFranchise(raw); f != "" {
		return f
	}
	if f := ownerDraftFranchise(raw); f != "" {
		return f
	}
	if raw.Command == FranchiseDirection && raw.Args.People != nil {
		return raw.Args.People.Franchise
	}
	if raw.Command == LineupSet {
		if change, err := DecodeLineupChange(raw.Args, raw.Command); err == nil {
			return change.Franchise
		}
	}
	return ""
}

func ownerMarketFranchise(raw RawCommand) string {
	a := raw.Args
	switch {
	case OwnerWaiverAction(raw.Command) != "" && a.Waiver != nil:
		return a.Waiver.Franchise
	case OwnerBidAction(raw.Command) != "" && a.Bid != nil:
		return a.Bid.Franchise
	case raw.Command == ContractDecisionSet && a.ContractDecision != nil:
		return a.ContractDecision.Franchise
	case OwnerTradeAction(raw.Command) != "" && a.Trade != nil:
		return a.Trade.Franchise
	}
	return ""
}

func ownerDraftFranchise(raw RawCommand) string {
	d := raw.Args.Draft
	switch {
	case d == nil:
		return ""
	case raw.Command == DraftPick && d.Pick != nil:
		return d.Pick.Franchise
	case (raw.Command == DraftNominate || raw.Command == DraftBid || raw.Command == DraftAutodraft) && d.Act != nil:
		return d.Act.Franchise
	}
	return ""
}
