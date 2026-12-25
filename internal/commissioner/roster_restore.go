package commissioner

import (
	"fmt"
	"strings"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/playerid"
)

// RawRosterRestorePoint preserves roster and contract state independently of event history.
// It is private league data, not a grant of authority to operate the league.
type RawRosterRestorePoint struct {
	Identities []playerid.RawIdentity `json:"identities,omitempty"`
	Source     string                 `json:"source,omitempty"`
	Preset     string                 `json:"preset,omitempty"`
	Version    int                    `json:"version"`
	League     string                 `json:"league"`
	Revision   int64                  `json:"revision"`
	CapturedAt time.Time              `json:"capturedAt"`
	Snapshot   RawNativeSnapshot      `json:"snapshot"`
}

func (r RawRosterRestorePoint) Validate() error {
	if r.Version != 1 || !strings.HasPrefix(r.League, "native.") || r.League == "native." ||
		strings.TrimSpace(r.League) != r.League || r.Revision < 2 || r.CapturedAt.IsZero() {
		return fmt.Errorf("invalid league roster restore point")
	}
	if r.Source != "" && r.Source != SourceNative && r.Source != SourceMFLImport {
		return fmt.Errorf("invalid restore point source")
	}
	if !validRestorePreset(r.Preset) {
		return fmt.Errorf("invalid restore point preset")
	}
	if err := r.validateIdentities(); err != nil {
		return err
	}
	return r.validateRoster()
}

func (r RawRosterRestorePoint) validateRoster() error {
	s := r.Snapshot
	if !validFranchiseCount(len(s.Franchises)) {
		return fmt.Errorf("a league needs between %d and %d franchises", minFranchises, maxFranchises)
	}
	if s.Season < 1 || s.Season > 9999 || s.RosterAt.IsZero() || s.DraftAt.IsZero() ||
		s.FutureAt.IsZero() || len(s.Picks) != 0 ||
		len(s.Pool) != 0 || len(s.Champions) != 0 || s.Champion != "" || len(s.StandingsOrder) != 0 {
		return fmt.Errorf("invalid roster restore point directory or season")
	}
	franchises, err := s.franchiseIndex()
	if err != nil {
		return fmt.Errorf("invalid restore point franchises: %w", err)
	}
	if err := s.validatePlayers(franchises); err != nil {
		return fmt.Errorf("invalid restore point contracts: %w", err)
	}
	if err := s.validateArchive(franchises); err != nil {
		return fmt.Errorf("invalid restore point divisions: %w", err)
	}
	return s.validateCharges(franchises)
}

// RosterRestorePoint omits draft and historical results; player contract fields are exact.
func RosterRestorePoint(league string, records []Record) (RawRosterRestorePoint, bool, error) {
	if len(records) == 0 {
		return RawRosterRestorePoint{}, false, nil
	}
	last := records[len(records)-1]
	assets, err := NativeAssetsReading(league, records, last.Receipt.RecordedAt)
	if err != nil {
		return RawRosterRestorePoint{}, false, fmt.Errorf("capture league rosters: %w", err)
	}
	if !assets.Seeded || assets.Snapshot == nil {
		return RawRosterRestorePoint{}, false, nil
	}
	snapshot := *assets.Snapshot
	snapshot.Picks, snapshot.Pool, snapshot.Champions = nil, nil, nil
	snapshot.Champion, snapshot.StandingsOrder = "", nil
	point := RawRosterRestorePoint{Version: 1, League: league, Revision: last.Receipt.Revision,
		Source: LeagueSource(records), Preset: records[0].Command.Args.Preset,
		CapturedAt: last.Receipt.RecordedAt, Snapshot: snapshot}
	if err := point.Validate(); err != nil {
		return RawRosterRestorePoint{}, false, err
	}
	return point, true, nil
}

// RosterRestoreInvariant reports whether raw is proven never to change RawRosterRestorePoint or
// player_ownership. Unknown and future commands or rule fields return false so a restore point is always saved.
func RosterRestoreInvariant(raw RawCommand) bool {
	switch raw.Command {
	case StatApprove, StatReject, StatCorrect,
		CaretakerSeat, "commish.franchise.edit", FranchiseDirection,
		"commish.seat.invite", "commish.seat.invite.revoke", "commish.seat.invite.redeem",
		"commish.seat.remove", "commish.seat.replace",
		"commish.abilities.set", "commish.visibility.set",
		"commish.role.grant", "commish.role.revoke", DeputyOrder, DeputyPermissionsSet,
		"commish.succession.stepdown", "commish.succession.accept", "commish.succession.decline",
		"commish.succession.inactivity.set", "commish.succession.activity", "commish.succession.takeover",
		"commish.succession.voteout.open", "commish.succession.election.open", "commish.succession.periods.set",
		"commish.vote.cast", "commish.vote.close", "commish.vote.tiebreak",
		LineupSet, LineupCorrect,
		NoticePublish, NotePost,
		ScheduleGenerate, ScheduleEdit, SchedulePublish,
		ScorePlayer, ScoreFranchise, StandingsRecordAdjust, StandingsOverride, StandingsOverrideClear,
		BracketBuild, BracketEdit, BracketSeed, BracketAdvance, BracketPresetSave, TitleSet, HistoryLink,
		PlayerPosition, PlayerPositionClear,
		WindowSet, WindowMove, WindowRemove, CalendarException,
		DraftOrderAuto, DraftOrderSet, DraftOrderPattern, DraftOrderTiebreak,
		DraftStart, DraftSkip, DraftTimer, DraftStartupOpen, DraftAutodraft, DraftNominate, DraftBid,
		ContractActionSet:
		return true
	case RulesSet:
		return rosterInvariantRuleField(raw.Args.Field)
	default:
		return false
	}
}

func rosterInvariantRuleField(field string) bool {
	switch field {
	case "bids.maximumActive", "bids.minimumIncrement", "bids.multiYearEndWeek", "bids.oneYearMaximum",
		"bids.playoffCapLifted", "bids.playoffMaximumYears", "bids.playoffOnlyAfterWeek", "bids.pointDecimals",
		"bids.rfa", "bids.snipeAfter", "bids.snipeIncrement", "bids.standFor", "bids.tiers", "bids.ufa",
		"bids.yearMultipliers",
		"calendar.boundary", "calendar.rollover", "calendar.rolloverDate", "calendar.timezone",
		"calendar.tradeDeadline", "calendar.tradeDeadlineWeek", "calendar.windows",
		"cap.amount", "cap.complianceDeadline", "cap.enforcement", "cap.irShare", "cap.quantum", "cap.taxiShare",
		"contracts.buyout", "contracts.capRelief", "contracts.claimClearsDeadCap", "contracts.deadCap",
		"contracts.death", "contracts.extension", "contracts.flatSalaries", "contracts.maximumYears",
		"contracts.minimumSalaries", "contracts.releaseReSignSameSeason", "contracts.reSign",
		"contracts.restructure", "contracts.restructuredDeadCap", "contracts.retirement", "contracts.tag",
		"contracts.tender",
		"draft.auctionPlayers", "draft.autopickRanking", "draft.bidClock", "draft.clock", "draft.forfeitExtra",
		"draft.laterPattern", "draft.lengths", "draft.maximumPicks", "draft.mode", "draft.nominationClock",
		"draft.onExpire", "draft.order", "draft.orderSource", "draft.pricing", "draft.rfaAfter", "draft.rounds",
		"draft.startupList", "draft.startupMethod", "draft.startupOrder", "draft.startupPattern",
		"draft.startupRookies", "draft.startupRounds", "draft.startupSalary", "draft.startupYears",
		"draft.tieRule", "draft.timeouts",
		"house.texts",
		"ir.autoReturn", "ir.eligible", "ir.mustLeaveHealthy", "ir.slots",
		"league.carry", "league.chatLink", "league.conferences", "league.dynasty", "league.format",
		"league.initialRosters", "league.keepers", "league.startingAssets",
		"lineup.groups", "lineup.invalidPenalty", "lineup.lock", "lineup.missedFlag", "lineup.positions",
		"mfl.league",
		"notify.reminders", "notify.transactions",
		"playoffs.byeSeed", "playoffs.divisionWinners", "playoffs.finalWeek", "playoffs.graph",
		"playoffs.homeBonus", "playoffs.perConference", "playoffs.reseed", "playoffs.seeding",
		"playoffs.startWeek", "playoffs.wildCards",
		"roster.limits", "roster.positionBounds", "roster.reserveExcluded",
		"schedule.follow", "schedule.pattern", "schedule.regularWeeks",
		"scoring.catalogue", "scoring.extras", "scoring.lineUnit", "scoring.ranges", "scoring.roundStatPoints",
		"scoring.rules", "scoring.scales", "scoring.totals",
		"standings.criteria",
		"taxi.autoPromote", "taxi.basis", "taxi.maximumYears", "taxi.slots",
		"trades.acceptedWithdrawal", "trades.capSpace", "trades.compensatoryPicks", "trades.decideAt",
		"trades.dotSeats", "trades.futureYears", "trades.maximumParties", "trades.offerExpiry",
		"trades.review", "trades.rosterGate", "trades.rounds",
		"transactions.follow",
		"waivers.duration", "waivers.method", "waivers.trigger":
		return true
	default:
		return false
	}
}

func (r RawRosterRestorePoint) validateIdentities() error {
	if len(r.Identities) == 0 {
		return nil
	}
	players := make(map[string]bool, len(r.Snapshot.Players))
	for _, p := range r.Snapshot.Players {
		players[p.ID] = true
	}
	seen := make(map[string]bool)
	links := make(map[playerid.RawOutsideID]bool)
	for _, identity := range r.Identities {
		if err := identity.Validate(); err != nil {
			return fmt.Errorf("restore player identity: %w", err)
		}
		if seen[identity.Canonical] {
			return fmt.Errorf("repeated restore player identity")
		}
		seen[identity.Canonical] = true
		mfl := ""
		for _, link := range identity.Links {
			if links[link] {
				return fmt.Errorf("repeated restore outside link")
			}
			links[link] = true
			if link.Provider == "mfl" {
				mfl = link.Value
			}
		}
		if !players[mfl] {
			return fmt.Errorf("restore identity does not name an owned player")
		}
		delete(players, mfl)
	}
	if len(players) != 0 {
		return fmt.Errorf("restore identities do not cover every owned player")
	}
	return nil
}
