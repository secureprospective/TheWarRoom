package commissioner

import "testing"

func TestRosterRestoreInvariantAllowlistAndDefaults(t *testing.T) {
	t.Parallel()
	mustSave := []string{
		Create, NativeSeed, Cutover, Revert, SeasonRollover,
		OLineAuctionClose, ContractDecisionSet,
		CorrectRoster, CorrectTransaction, CorrectProvenance, CorrectPick, RuleException,
		ContractEdit, CapAdjust, CapRelief, ReserveException,
		DraftPick, DraftSale, DraftAssign, DraftInsert, DraftChange, DraftArchive, DraftRevert,
		TradeOffer, TradeAccept, TradeDecline, TradeWithdraw, TradeRecuse,
		TradeReview, TradeHold, TradeAppeal, TradeAppealRule, TradeOverride,
		RosterAdd, RosterReserve, RosterCut,
		WaiverClaim, WaiverClaimOrderSet, WaiverClaimCancel, WaiverProcess,
		WaiverOrderSet, WaiverOrderAuto, WaiverOverride,
		BidPlace, BidRaise, BidWithdraw, BidsProcess, BidsOverride,
		"commish.unknown.future", "",
	}
	for _, cmd := range mustSave {
		if RosterRestoreInvariant(RawCommand{Command: cmd}) {
			t.Errorf("command %q must always save a roster restore point", cmd)
		}
	}
	for _, field := range []string{"", poolsField, alignmentField, conferencesField, teamsField, divisionsField} {
		raw := RawCommand{Command: RulesSet, Args: RawArgs{Field: field}}
		if RosterRestoreInvariant(raw) {
			t.Errorf("RulesSet(%q) must always save a roster restore point", field)
		}
	}
	if !RosterRestoreInvariant(RawCommand{Command: RulesSet, Args: RawArgs{Field: "cap.amount"}}) {
		t.Error("RulesSet(cap.amount) should be roster-invariant")
	}
	mustSkip := []string{
		StatApprove, StatReject, StatCorrect,
		LineupSet, LineupCorrect,
		NoticePublish, NotePost,
		ScheduleGenerate, ScheduleEdit, SchedulePublish,
		ScorePlayer, ScoreFranchise, StandingsRecordAdjust, StandingsOverride, StandingsOverrideClear,
		BracketBuild, BracketEdit, BracketSeed, BracketAdvance, BracketPresetSave, TitleSet, HistoryLink,
		PlayerPosition, PlayerPositionClear,
		WindowSet, WindowMove, WindowRemove, CalendarException,
		DraftOrderAuto, DraftOrderSet, DraftOrderPattern, DraftOrderTiebreak,
		DraftStart, DraftSkip, DraftTimer, DraftStartupOpen, DraftAutodraft, DraftNominate, DraftBid,
		ContractActionSet,
		"commish.franchise.edit", "commish.seat.replace", "commish.role.grant",
	}
	for _, cmd := range mustSkip {
		if !RosterRestoreInvariant(RawCommand{Command: cmd}) {
			t.Errorf("command %q should be roster-invariant", cmd)
		}
	}
	for _, cmd := range mustSkip {
		if _, err := DefinitionFor(cmd); err != nil {
			t.Errorf("allowlisted command %q is not a known command: %v", cmd, err)
		}
	}
}
