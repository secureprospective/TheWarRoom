package catalog

import (
	"reflect"
	"slices"
	"strings"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/leagueservice"
)

// NativeCommands lists logical reads and individual mutations, not generic desktop dispatch doors.
// A completed declaration is not a live route; hosted registration and credential admission belong
// to the service. Schemas describe canonical requests, which existing desktop adapters may compose.
func NativeCommands(seed Schema) []Command {
	out := nativeReads()
	for _, row := range nativeMutations() {
		out = append(out, nativeMutation(row.id, row.args, seed))
	}
	out = append(out, playerPersonalNativeMutations()...)
	out = append(out, playerPersonalNativeReads()...)
	out = append(out, nativeServerReads()...)
	out = append(out, nativeServerMutations()...)
	return out
}

func nativeMutations() []struct{ id, args string } {
	return slices.Concat(nativeLeagueMutations(), nativeMarketMutations(), nativePeopleMutations())
}

func nativeLeagueMutations() []struct{ id, args string } {
	return []struct{ id, args string }{
		{commissioner.Create, "name preset franchiseCount season"},
		{commissioner.Revert, "entry"},
		{commissioner.RulesSet, "field value"},
		{commissioner.ContractActionSet, "contractAction"},
		{commissioner.NativeSeed, ""},
		{commissioner.SeasonRollover, "rollover"},
		{commissioner.CalendarException, "exception"},
		{commissioner.CorrectRoster, "correction"},
		{commissioner.CorrectTransaction, "correction"},
		{commissioner.CorrectProvenance, "correction"},
		{commissioner.CorrectPick, "correction"},
		{commissioner.RuleException, "correction"},
		{commissioner.DraftOrderAuto, "draft"},
		{commissioner.DraftOrderSet, "draft"},
		{commissioner.DraftOrderPattern, "draft"},
		{commissioner.DraftOrderTiebreak, "draft"},
		{commissioner.DraftStart, "draft"},
		{commissioner.DraftPick, "draft"},
		{commissioner.DraftAutodraft, "draft"}, {commissioner.DraftNominate, "draft"}, {commissioner.DraftBid, "draft"},
		{commissioner.DraftSkip, "draft"},
		{commissioner.DraftAssign, "draft"},
		{commissioner.DraftInsert, "draft"},
		{commissioner.DraftChange, "draft"},
		{commissioner.DraftTimer, "draft"},
		{commissioner.DraftRevert, "draft"},
		{commissioner.DraftArchive, "draft"},
		{commissioner.DraftStartupOpen, "draft"},
		{commissioner.WindowSet, "window"},
		{commissioner.WindowMove, "window"},
		{commissioner.WindowRemove, "window"},
		{commissioner.ContractEdit, "override"},
		{commissioner.CapAdjust, "override"},
		{commissioner.CapRelief, "override"},
		{commissioner.ReserveException, "override"},
		{commissioner.ScheduleGenerate, "schedule"},
		{commissioner.ScheduleEdit, "schedule"},
		{commissioner.SchedulePublish, "schedule"},
		{commissioner.BracketBuild, "bracket"},
		{commissioner.BracketEdit, "bracket"},
		{commissioner.BracketSeed, "bracket"},
		{commissioner.BracketPresetSave, "bracket"},
		{commissioner.BracketAdvance, "bracket"},
		{commissioner.StandingsRecordAdjust, "standings"},
		{commissioner.StandingsOverride, "standings"},
		{commissioner.StandingsOverrideClear, "standings"},
		{commissioner.StatApprove, "stat"},
		{commissioner.StatReject, "stat"},
		{commissioner.StatCorrect, "stat"},
		{commissioner.PlayerPosition, "score"},
		{commissioner.PlayerPositionClear, "score"},
		{commissioner.ScorePlayer, "score"},
		{commissioner.ScoreFranchise, "score"},
		{commissioner.LineupSet, "lineup"},
		{commissioner.LineupCorrect, "lineup"},
		{commissioner.TitleSet, "title"},
		{commissioner.HistoryLink, "link"},
		{commissioner.NoticePublish, "note"},
		{commissioner.NotePost, "note"},
	}
}

func nativeMarketMutations() []struct{ id, args string } {
	return []struct{ id, args string }{
		{commissioner.TradeOffer, "trade"},
		{commissioner.ContractDecisionSet, "contractDecision"},
		{commissioner.TradeAccept, "trade"},
		{commissioner.TradeDecline, "trade"},
		{commissioner.TradeWithdraw, "trade"},
		{commissioner.TradeReview, "trade"},
		{commissioner.TradeHold, "trade"},
		{commissioner.TradeRecuse, "trade"},
		{commissioner.TradeAppeal, "trade"},
		{commissioner.TradeAppealRule, "trade"},
		{commissioner.TradeOverride, "trade"},
		{commissioner.RosterReserve, "waiver"},
		{commissioner.RosterCut, "waiver"},
		{commissioner.RosterAdd, "waiver"},
		{commissioner.WaiverClaim, "waiver"},
		{commissioner.WaiverClaimOrderSet, "waiver"},
		{commissioner.WaiverClaimCancel, "waiver"},
		{commissioner.WaiverProcess, "waiver"},
		{commissioner.WaiverOrderSet, "waiver"},
		{commissioner.WaiverOrderAuto, "waiver"},
		{commissioner.WaiverOverride, "waiver"},
		{commissioner.BidPlace, "bid"},
		{commissioner.BidRaise, "bid"},
		{commissioner.OLineAuctionClose, ""},
		{commissioner.BidsProcess, "bid"},
		{commissioner.BidsOverride, "bid"},
	}
}

func nativePeopleMutations() []struct{ id, args string } {
	return []struct{ id, args string }{
		{commissioner.CaretakerSeat, "people"},
		{"commish.franchise.edit", "people"},
		{commissioner.FranchiseDirection, "people"},
		{"commish.seat.invite", "people"},
		{"commish.seat.invite.revoke", "people"},
		{"commish.seat.invite.redeem", "people"},
		{"commish.seat.remove", "people"},
		{"commish.seat.replace", "people"},
		{"commish.abilities.set", "people"},
		{"commish.visibility.set", "people"},
		{"commish.role.grant", "people"},
		{"commish.role.revoke", "people"},
		{commissioner.DeputyOrder, "people"},
		{commissioner.DeputyPermissionsSet, "people"},
		{"commish.succession.stepdown", "people"},
		{"commish.succession.accept", "people"},
		{"commish.succession.decline", "people"},
		{"commish.succession.inactivity.set", "people"},
		{"commish.succession.activity", "people"},
		{"commish.succession.takeover", "people"},
		{"commish.succession.voteout.open", "people"},
		{"commish.succession.election.open", "people"},
		{"commish.succession.periods.set", "people"},
		{"commish.vote.cast", "people"},
		{"commish.vote.close", "people"},
		{"commish.vote.tiebreak", "people"},
	}
}

func playerPersonalNativeMutations() []Command {
	return []Command{
		ownerPrivateCommand(leagueservice.PlayerNoteSet, "SetPlayerNote", reflect.TypeFor[leagueservice.RawPlayerNoteSet](), Execute, "G0", "none", privatePlayerData()),
		ownerPrivateCommand(leagueservice.PlayerWatchSet, "SetPlayerWatch", reflect.TypeFor[leagueservice.RawPlayerWatchSet](), Execute, "G0", "none", privatePlayerData()),
		ownerPrivateCommand(leagueservice.PlayerWatchOrder, "SetPlayerWatchOrder", reflect.TypeFor[leagueservice.RawPlayerWatchOrder](), Execute, "G0", "none", privatePlayerData()),
		ownerPrivateCommand(leagueservice.MflMovesTeamSet, "MflMovesTeamSet", reflect.TypeFor[leagueservice.RawMflTeamSet](), Execute, "G0", "none", privatePlayerData()),
		ownerPrivateCommand(leagueservice.MflMovesRefresh, "MflMovesRefresh", reflect.TypeFor[leagueservice.RawMflMovesScope](), Execute, "G0", "none", privatePlayerData()),
		ownerPrivateCommand(leagueservice.MflMovesPlanSave, "MflMovesPlanSave", reflect.TypeFor[leagueservice.RawMflPlanSave](), Execute, "G0", "none", privatePlayerData()),
		ownerPrivateCommand(leagueservice.MflMovesPlanDone, "MflMovesPlanDone", reflect.TypeFor[leagueservice.RawMflPlanScope](), Execute, "G0", "none", privatePlayerData()),
		ownerPrivateCommand(leagueservice.MflMovesPlanWithdraw, "MflMovesPlanWithdraw", reflect.TypeFor[leagueservice.RawMflPlanScope](), Execute, "G0", "none", privatePlayerData()),
	}
}

func nativeMutation(id, args string, seed Schema) Command {
	gravity := "argument-dependent"
	if definition, err := commissioner.DefinitionFor(id); err == nil && id != commissioner.ContractActionSet {
		gravity = definition.Gravity
	}
	command := Command{ID: id, Method: nativeMutationMethod(id), Version: "1", Role: "domain",
		Gravity: gravity, Availability: "both", Permission: "command:" + id,
		Modes: []Mode{Preview, Execute}, Undo: "checked-reversal",
		Facts: "ledger", Safeguards: "RawCommand.EffectiveDefinition+MissingReason",
		Arguments: mutationShape(id, args)}
	if id == commissioner.DraftPick {
		command.Arguments = Shape(reflect.TypeFor[commissioner.DraftPickInput](), "DraftPickInput.Validate")
		command.Modes = []Mode{Execute}
		command.Safeguards = "owner selection; server chooses the oldest owed slot and fixes its contract"
	}
	if id == commissioner.NativeSeed {
		command.Availability, command.Undo = "desktop", "none"
		command.Arguments = seed
		command.Facts = "held-mirror"
	}

	if id == commissioner.OLineAuctionClose {
		command.Role, command.Undo = "commish", "none"
	}
	if id == commissioner.TradeHold {
		command.Role = "commish"
	}
	if id == commissioner.Create || strings.HasPrefix(id, "draft.") &&
		!strings.HasPrefix(id, "draft.order.") && id != commissioner.DraftStart {
		command.Undo = "none"
	}
	switch args {
	case "bid", "waiver", "trade", "draft", "correction", "override":
		command.Facts = "ledger,player-facts"
	case "score", "standings", "stat", "bracket", "title":
		command.Facts = "ledger,stat-evidence"
	case "lineup", "schedule", "rollover":
		command.Facts = "ledger,player-facts,schedule,stat-evidence"
	}
	return command
}

func mutationShape(id, args string) Schema {
	schema := Shape(reflect.TypeFor[commissioner.RawCommand](), "RawCommand.Validate/ValidatePreview:"+id)
	allowed := strings.Fields(args)
	for i := range schema.Fields {
		if schema.Fields[i].Name == "command" {
			schema.Fields[i].Schema.Enum = []string{id}
		}
		if schema.Fields[i].Name != "args" {
			continue
		}
		fields := schema.Fields[i].Schema.Fields
		schema.Fields[i].Schema.Fields = slices.DeleteFunc(fields, func(field Field) bool {
			return !slices.Contains(allowed, field.Name)
		})
	}
	return schema
}

func nativeMutationMethod(id string) string {
	switch {
	case commissioner.OwnerTradeAction(id) != "":
		return "TargetNativeTradeAction"
	case commissioner.OwnerWaiverAction(id) != "":
		return "TargetNativeWaiverAction"
	case commissioner.OwnerBidAction(id) != "":
		return "TargetNativeBidAction"
	case id == commissioner.LineupSet:
		return "TargetNativeLineupSet"
	case id == commissioner.DraftPick:
		return "TargetNativeDraftPick"
	case id == commissioner.NativeSeed:
		return "TargetNativeSeed"
	default:
		return "TargetCommissionerExecute"
	}
}
