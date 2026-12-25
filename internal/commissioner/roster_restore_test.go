package commissioner

import (
	"testing"

	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
)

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
		if IsStatCommand(cmd) {
			t.Errorf("non-stat command %q unexpectedly matched IsStatCommand", cmd)
		}
	}
	rosterAffectingRuleFields := map[string]bool{
		poolsField:       true,
		alignmentField:   true,
		conferencesField: true,
		teamsField:       true,
		divisionsField:   true,
		sidesField:       true,
	}
	for _, field := range []string{"", "unknown.field", poolsField, alignmentField, conferencesField, teamsField, divisionsField, sidesField} {
		raw := RawCommand{Command: RulesSet, Args: RawArgs{Field: field}}
		if RosterRestoreInvariant(raw) {
			t.Errorf("RulesSet(%q) must always save a roster restore point", field)
		}
	}
	for _, f := range leaguerules.Catalogue() {
		path := string(f.Path)
		invariant := RosterRestoreInvariant(RawCommand{Command: RulesSet, Args: RawArgs{Field: path}})
		if rosterAffectingRuleFields[path] {
			if invariant {
				t.Errorf("RulesSet(%q) is listed as roster-affecting and must save a restore point", path)
			}
			continue
		}
		if !invariant {
			t.Errorf("classify catalogue rule field %q: keep it saving restore points (add to rosterAffectingRuleFields) or add to rosterInvariantRuleField only after proving invariance with TWR_VERIFY_RESTORE_SKIP=1", path)
		}
	}
	statCommands := []string{StatApprove, StatReject, StatCorrect}
	for _, cmd := range statCommands {
		if !IsStatCommand(cmd) {
			t.Errorf("stat command %q did not match IsStatCommand", cmd)
		}
		if !RosterRestoreInvariant(RawCommand{Command: cmd}) {
			t.Errorf("stat command %q should be roster-invariant", cmd)
		}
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
	}
	for _, d := range peopleDefinitions() {
		mustSkip = append(mustSkip, d.command)
	}
	for cmd := range successionDefinitions() {
		mustSkip = append(mustSkip, cmd)
	}
	for _, cmd := range mustSkip {
		if !RosterRestoreInvariant(RawCommand{Command: cmd}) {
			t.Errorf("command %q should be roster-invariant", cmd)
		}
		if _, err := DefinitionFor(cmd); err != nil {
			t.Errorf("allowlisted command %q is not a known command: %v", cmd, err)
		}
	}
}
