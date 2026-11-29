package history

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/governance"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

// NativeDraft reads the rookie draft for one franchise at the instant the caller names.
func (s *Store) NativeDraft(ctx context.Context, scope commissioner.RawNativeDraftScope,
	local *time.Location, facts nativecheck.Facts) (commissioner.NativeDraft, error) {
	records, err := s.nativeRecords(ctx, scope.League)
	if err != nil {
		return commissioner.NativeDraft{}, err
	}
	reading, err := commissioner.NativeDraftReading(scope, records, local, s.draftStandings(ctx, scope.League), facts)
	if err != nil {
		return commissioner.NativeDraft{}, fmt.Errorf("read rookie draft: %w", err)
	}
	reading.Revision = commissioner.ViewRevision(ctx, records, reading.Revision)
	reading.Ranks = s.draftRanks(ctx, scope.League, reading.Season, reading.Available)
	reading.Values = s.draftValues(ctx, reading.Available)
	reading.Depth = s.draftDepth(ctx, reading.Season, reading.Available)
	reading.StatsSeason, reading.Stats = s.draftSeasonStats(ctx, records, reading.Season, reading.Available)
	return reading, nil
}

// draftRanks orders the available pool the way the autopicker would, once by this season's value and
// once by dynasty value. A ranking failure leaves the reading unranked rather than failing the read.
func (s *Store) draftRanks(ctx context.Context, league string, season int,
	available []commissioner.DraftPlayer) *commissioner.DraftRanks {
	if len(available) == 0 {
		return nil
	}
	ids := make([]string, len(available))
	for i, p := range available {
		ids[i] = p.ID
	}
	now, err := DynastyDraftRanking{Store: s, Season: true}.Rank(ctx, league, season, slices.Clone(ids))
	if err != nil {
		return nil
	}
	dynasty, err := DynastyDraftRanking{Store: s}.Rank(ctx, league, season, slices.Clone(ids))
	if err != nil {
		return nil
	}
	return &commissioner.DraftRanks{Season: now, Dynasty: dynasty}
}

// draftValues is the latest model run's reading of each available player it scored. A failed read
// leaves the board without values rather than failing the draft read.
func (s *Store) draftValues(ctx context.Context,
	available []commissioner.DraftPlayer) map[string]commissioner.DraftValue {
	run, ok, err := s.latestModelRun(ctx)
	if err != nil || !ok || len(available) == 0 {
		return nil
	}
	rows, err := s.ModelScores(ctx, run.ID)
	if err != nil {
		return nil
	}
	open := make(map[string]bool, len(available))
	for _, p := range available {
		open[p.ID] = true
	}
	out := make(map[string]commissioner.DraftValue)
	for _, sc := range rows {
		if !open[sc.MFLID] || sc.Unavailable {
			continue
		}
		out[sc.MFLID] = commissioner.DraftValue{Season: round1(sc.NowPPG), Dynasty: round1(sc.DynastyPPG),
			Scouting: int(math.Round(sc.Prior * 100)), Games: round1(sc.PastGames + sc.SeasonGames)}
	}
	return out
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// RecordDraftPick records one owner's pick. The permit is the calendar's yes for this franchise and the
// draft's pick; the owner is checked against the franchise's seat, and the draft, the roster and the cap
// are judged inside the same immediate transaction that appends the pick, so two picks cannot both land.
func (s *Store) RecordDraftPick(ctx context.Context, permit commissioner.Permit, in commissioner.DraftPickInput,
	principal string, facts nativecheck.Facts, local *time.Location) (commissioner.Receipt, error) {
	return identityFirst(ctx, s, func() (commissioner.Receipt, error) {
		return s.recordDraftPickOnce(ctx, permit, in, principal, facts, local)
	})
}

func (s *Store) recordDraftPickOnce(ctx context.Context, permit commissioner.Permit, in commissioner.DraftPickInput,
	principal string, facts nativecheck.Facts, local *time.Location) (commissioner.Receipt, error) {
	if permit.League() != in.League || permit.Franchise() != in.Franchise || permit.Action() != "draft_pick" {
		return commissioner.Receipt{}, fmt.Errorf("league action closed: %w",
			commissioner.Refused(errors.New("the calendar has not opened this pick for your franchise")))
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.pools.BeginWrite(ctx)
	if err != nil {
		return commissioner.Receipt{}, fmt.Errorf("begin rookie pick: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	records, err := s.transactionRecords(ctx, tx, in.League)
	if err != nil {
		return commissioner.Receipt{}, err
	}
	if err := commissioner.AdmitCredential(ctx, commissioner.Access{Principal: principal, League: in.League,
		Operation: commissioner.DraftPick, Mode: "execute", Franchise: in.Franchise, DraftPick: &in, Records: records}); err != nil {
		return commissioner.Receipt{}, fmt.Errorf("admit league change: %w", err)
	}
	if err := ownsFranchise(records, principal, in.Franchise); err != nil {
		return commissioner.Receipt{}, fmt.Errorf("rookie pick refused: %w", commissioner.Refused(err))
	}
	prior, retried, err := commissioner.RetriedDraftPick(in, principal, records)
	if err != nil {
		return commissioner.Receipt{}, fmt.Errorf("check rookie pick request: %w", err)
	}
	if retried {
		return viewReceipt(ctx, prior, records), nil
	}
	if current := commissioner.ViewRevisionAt(ctx, records, int64(len(records)), s.now()); in.Expected != current {
		return commissioner.Receipt{}, fmt.Errorf("check league version: %w", commissioner.Refused(
			staleVersion{current: current, expected: in.Expected}))
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	raw, err := commissioner.PlanDraftPick(in, records, facts, now, local, s.draftStandings(ctx, in.League))
	if err != nil {
		return commissioner.Receipt{}, fmt.Errorf("rookie pick refused: %w", err)
	}
	raw, canonical, err := preparedCommand(raw, principal, true)
	if err != nil {
		return commissioner.Receipt{}, err
	}
	receipt, err := s.appendCommissioner(ctx, tx, appendRequest{raw: raw, principal: principal,
		role: string(governance.Owner), canonical: canonical, at: now, records: records})
	if err != nil {
		return commissioner.Receipt{}, err
	}
	if err := tx.Commit(); err != nil {
		return commissioner.Receipt{}, fmt.Errorf("record rookie pick: %w", err)
	}
	return s.committedReceipt(ctx, receipt, append(records, commissioner.Record{Command: raw, Principal: principal, Receipt: receipt})), nil
}

// ownsFranchise holds a pick to the franchise's own seated owner: identity comes from the session, never
// from the request.
func ownsFranchise(records []commissioner.Record, principal, franchise string) error {
	state, err := commissioner.GovernanceState(records)
	if err != nil {
		return fmt.Errorf("read league seats: %w", err)
	}
	if !state.HoldsSeat(governance.FranchiseID(franchise), governance.Principal(commissioner.PrincipalFor(records, principal))) {
		return errors.New("only the owner of this franchise may make its picks")
	}
	return nil
}

// draftStandings is how a draft in this league reads the final standings of the season before it: the
// native standings, from this store's own result sources. They are read only when a first round needs them.
func (s *Store) draftStandings(ctx context.Context, league string) commissioner.DraftStandings {
	return &commissioner.LazyStandings{Read: func(records []commissioner.Record, season int,
		through time.Time) (commissioner.NativeStandings, error) {
		args := fmt.Sprintf("%s|%d|%d|%s", league, season, through.UnixNano(), recordsMark(records))
		return shareReading(ctx, &s.flights, "FinalStandings", args,
			func(ctx context.Context) (commissioner.NativeStandings, error) {
				return commissioner.FinalStandingsReading(ctx, league, records, s.nativeSources(league, season), season, through)
			})
	}}
}

// clockDraftAuthorizer is deliberately narrower than any human role: the app itself may only close a draft
// that has used its last pick.
type clockDraftAuthorizer struct{}

func (clockDraftAuthorizer) Allow(_ string, principal, command string) (string, error) {
	if principal != commissioner.DraftClockPrincipal || command != commissioner.DraftArchive {
		return "", fmt.Errorf("the draft clock can only close a finished draft")
	}
	return "automatic", nil
}

// NextDraftDeadline is when the league's next draft clock starts or runs out, or zero when none is counting.
func (s *Store) NextDraftDeadline(ctx context.Context, league string, at time.Time) (time.Time, error) {
	records, err := s.nativeRecords(ctx, league)
	if err != nil {
		return time.Time{}, err
	}
	return commissioner.NextDraftDeadline(records, at, s.draftStandings(ctx, league)), nil
}

// CloseFinishedDrafts closes every draft of the league whose last pick has been used, as the app and not a
// person: the same record, checks and request keys as a commissioner closing it by hand, so it lands once.
func (s *Store) CloseFinishedDrafts(ctx context.Context, league string, facts nativecheck.Facts) error {
	records, err := s.nativeRecords(ctx, league)
	if err != nil {
		return err
	}
	for _, key := range commissioner.DueDrafts(records, s.now(), s.draftStandings(ctx, league)) {
		records, err = s.nativeRecords(ctx, league)
		if err != nil {
			return err
		}
		// A rookie draft's request key is as it always was; a startup draft's says it is one.
		request, kind := fmt.Sprintf("draft-clock.%s.%d.%d", league, key.Season, len(records)), "rookie"
		if key.Startup {
			request, kind = fmt.Sprintf("draft-clock.%s.%d.startup.%d", league, key.Season, len(records)), "startup"
		}
		if key.Side != "" {
			request = fmt.Sprintf("draft-clock.%s.%d.startup.%s.%d", league, key.Season, key.Side, len(records))
		}
		raw := commissioner.RawCommand{League: league, Command: commissioner.DraftArchive,
			Args:     commissioner.RawArgs{Draft: &commissioner.RawDraftArgs{Season: key.Season, Startup: key.Startup, Side: key.Side}},
			Expected: int64(len(records)), Request: request, Effective: "now", Visibility: "league"}
		if _, err := s.ExecuteCommissionerWithFacts(ctx, raw, commissioner.DraftClockPrincipal,
			clockDraftAuthorizer{}, facts, time.UTC); err != nil {
			return fmt.Errorf("close the %d %s draft: %w", key.Season, kind, err)
		}
	}
	return nil
}

// PickValueDrafts reads one league only; no write, fetch, or cross-league pooling.
func (s *Store) PickValueDrafts(ctx context.Context, league string) ([]commissioner.NativeDraft, error) {
	records, err := s.nativeRecords(ctx, league)
	if err != nil {
		return nil, err
	}
	drafts, err := commissioner.PickValueDrafts(records, s.now(), s.draftStandings(ctx, league))
	if err != nil {
		return nil, fmt.Errorf("read Pick Value draft history: %w", err)
	}
	return drafts, nil
}
