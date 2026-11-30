package leagueservice

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner/market"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
	"github.com/secureprospective/TheWarRoom/internal/mflmirror"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
	"github.com/secureprospective/TheWarRoom/internal/store/history"
	"github.com/secureprospective/TheWarRoom/internal/store/personal"
)

const autoLineupInjuryRefreshTimeout = 2 * time.Minute

type nflInjuryRefresher interface {
	Refresh(ctx context.Context, season int, base http.RoundTripper, output io.Writer) error
}

// DueClock must report untrusted wall time until the host has established clock health.
// Implementations must be safe for simultaneous worker and transaction admission calls.
type DueClock interface {
	Now() time.Time
	Trusted() error
}

// HostClock rereads the kernel's NTP discipline state on each admission; nothing is cached.
// Platforms without a kernel status source remain untrusted.
type HostClock struct{ synchronized func() (bool, error) }

func NewHostClock() HostClock    { return HostClock{synchronized: kernelSynchronized} }
func (HostClock) Now() time.Time { return time.Now() }
func (c HostClock) Trusted() error {
	if c.synchronized == nil {
		return fmt.Errorf("clock synchronization source unavailable")
	}
	ok, err := c.synchronized()
	if err != nil {
		return fmt.Errorf("read clock synchronization: %w", err)
	}
	if !ok {
		return fmt.Errorf("host clock is not NTP synchronized")
	}
	return nil
}

// DueWorker owns hosted scheduling; it never starts the desktop ticker. All effects
// use the existing due processors and their transaction-time legality checks.
type DueWorker struct {
	leagues    history.LeagueResolver
	facts      func() nativecheck.Facts
	clock      DueClock
	ranking    history.DraftRanking
	injuryFeed NFLInjuryFeedSource
	queues     history.DraftQueues
	wake       chan struct{}
	reconcile  time.Duration
}

// NewDueWorker reaches every league through leagues; each store shares the clock configured by
// the composition root.
func NewDueWorker(leagues history.LeagueResolver, facts func() nativecheck.Facts, clock DueClock) *DueWorker {
	return NewDueWorkerWithRanking(leagues, facts, clock, nil)
}

// NewDueWorkerWithRanking builds a DueWorker using ranking for automatic draft picks; a nil
// ranking falls back to the store's DynastyDraftRanking.
func NewDueWorkerWithRanking(leagues history.LeagueResolver, facts func() nativecheck.Facts,
	clock DueClock, ranking history.DraftRanking) *DueWorker {
	return &DueWorker{leagues: leagues, facts: facts, clock: clock, ranking: ranking,
		wake: make(chan struct{}, 1), reconcile: time.Minute}
}

// WithDraftQueues lets automatic picks for seated owners take their queued players first.
func (w *DueWorker) WithDraftQueues(queues history.DraftQueues) *DueWorker {
	w.queues = queues
	return w
}

// WithNFLInjuryFeed supplies the hosted live injury source read by automatic lineups.
func (w *DueWorker) WithNFLInjuryFeed(source NFLInjuryFeedSource) *DueWorker {
	w.injuryFeed = source
	return w
}

// Host adds post-commit wakes and transaction-time clock admission to a hosted adapter.
// Every hosted mutation must use this adapter, including non-HTTP entry points.
func (w *DueWorker) Host(host Host) Host { return dueHost{Host: host, worker: w} }

type dueHost struct {
	Host
	worker *DueWorker
}

func (h dueHost) PrivateEntries() *personal.Store { return privateEntriesFor(h.Host) }
func (h dueHost) MFLMirror() *mflmirror.Store     { return mflMirrorFor(h.Host) }
func (h dueHost) MFLFetcher() mflmirror.Source    { return mflFetcherFor(h.Host) }
func (h dueHost) LatestModelScores(ctx context.Context) ([]history.ModelScore, bool, error) {
	return latestModelScoresFor(ctx, h.Host)
}

func (h dueHost) ExecuteCommissionerWithFacts(ctx context.Context, raw commissioner.RawCommand,
	principal string, auth commissioner.Authorizer, facts nativecheck.Facts, zone *time.Location) (commissioner.Receipt, error) {
	guarded := commissioner.WithCredentialAdmission(ctx, dueAdmission{worker: h.worker, credential: func(access commissioner.Access) error {
		return commissioner.AdmitCredential(ctx, access)
	}})
	receipt, err := h.Host.ExecuteCommissionerWithFacts(guarded, raw, principal, auth, facts, zone)
	if err != nil {
		return commissioner.Receipt{}, fmt.Errorf("hosted change: %w", err)
	}
	h.worker.Wake()
	return receipt, nil
}

// Wake coalesces notifications. Correctness does not depend on delivery: startup and
// bounded reconciliation also reread committed state, including another store's writes.
func (w *DueWorker) Wake() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *DueWorker) trusted() error {
	if w.clock == nil {
		return fmt.Errorf("server clock health is unavailable")
	}
	if err := w.clock.Trusted(); err != nil {
		return fmt.Errorf("server clock is untrusted: %w", err)
	}
	return nil
}

// Run catches up before waiting. Errors are reported and retried; a revision race
// cannot kill scheduling. Cancellation joins the worker before the store is closed.
func (w *DueWorker) Run(ctx context.Context, report func(error)) {
	for ctx.Err() == nil {
		wait := w.reconcile
		next, err := w.step(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			report(err)
			wait = min(wait, time.Second)
		}
		if !next.IsZero() {
			wait = min(wait, max(time.Duration(0), next.Sub(w.clock.Now())))
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-w.wake:
		case <-w.leagues.Commits():
		case <-timer.C:
		}
		timer.Stop()
	}
}

func (w *DueWorker) step(ctx context.Context) (time.Time, error) {
	if err := w.trusted(); err != nil {
		return time.Time{}, err
	}
	leagues, err := w.leagues.Leagues(ctx)
	if err != nil {
		return time.Time{}, fmt.Errorf("read due leagues: %w", err)
	}
	var next time.Time
	var failures []error
	for _, league := range leagues {
		deadline, err := w.processLeague(ctx, league.ID)
		if err != nil {
			failures = append(failures, fmt.Errorf("process due league %s: %w", league.ID, err))
			continue
		}
		if !deadline.IsZero() && (next.IsZero() || deadline.Before(next)) {
			next = deadline
		}
	}
	return next, errors.Join(failures...)
}

// factsFor is the worker's player facts, or the league's pinned football evidence when it has none (the
// hosted server holds facts only in each league store).
func (w *DueWorker) factsFor(store *history.Store) nativecheck.Facts {
	if facts := w.facts(); len(facts) > 0 {
		return facts
	}
	return store.PinnedPlayerFacts()
}

// recordDueWork runs the league's due processors in order and says whether more automatic picks are due.
func (w *DueWorker) recordDueWork(ctx context.Context, store *history.Store, league string, at time.Time) (bool, error) {
	facts := w.factsFor(store)
	if w.queues != nil {
		store.SetDraftQueues(w.queues)
	}
	morePicks := false
	// Waivers clear before bids are evaluated; automatic draft picks run before finished drafts close.
	for _, process := range []func(context.Context, string, nativecheck.Facts) error{
		store.ProcessDueReserves, store.ProcessDueWaivers, store.ProcessDueBids, store.ProcessDueOLines,
		func(ctx context.Context, league string, facts nativecheck.Facts) error {
			return store.ProcessDueAuction(ctx, league, facts, w.ranking)
		},
		func(ctx context.Context, league string, facts nativecheck.Facts) error {
			var err error
			morePicks, err = store.ProcessDueAutoPicksUpTo(ctx, league, at, facts, w.ranking, autoPicksPerPass)
			return err //nolint:wrapcheck // wrapped below with the step
		},
		store.CloseFinishedDrafts,
	} {
		if err := process(ctx, league, facts); err != nil {
			return false, fmt.Errorf("record due work: %w", err)
		}
	}
	if err := store.ProcessDueLineups(ctx, league, at, w.liveInjuries()); err != nil {
		return false, fmt.Errorf("record due lineups: %w", err)
	}
	return morePicks, nil
}

// autoPicksPerPass bounds one league's automatic draft picks per worker pass (one round of a
// 32-team draft), so a long run of empty seats in one league never holds up another league's due work.
const autoPicksPerPass = 32

func (w *DueWorker) processLeague(ctx context.Context, league string) (time.Time, error) {
	store, err := w.leagues.League(ctx, league)
	if err != nil {
		return time.Time{}, fmt.Errorf("find league store: %w", err)
	}
	ctx = commissioner.WithCredentialAdmission(ctx, dueAdmission{worker: w, system: true})
	at := w.clock.Now()
	morePicks, err := w.recordDueWork(ctx, store, league, at)
	if err != nil {
		return time.Time{}, err
	}
	if morePicks {
		// More empty seats are due: come straight back after the other leagues have had their turn.
		return at, nil
	}
	// The held, memoised ledger the due processors just read: its fold is shared with every reader of this
	// revision, where a fresh decode of the event log was folded again after every commit.
	records, err := store.SharedCommissionerRecords(ctx, league)
	if err != nil {
		return time.Time{}, fmt.Errorf("read pending deadlines: %w", err)
	}
	next, err := market.NextDueDeadline(league, records, at)
	if err != nil {
		return time.Time{}, fmt.Errorf("read next deadline: %w", err)
	}
	draft, err := store.NextDraftDeadline(ctx, league, at)
	if err != nil {
		return time.Time{}, fmt.Errorf("read next draft deadline: %w", err)
	}
	next = sooner(next, draft)
	auction, err := commissioner.NextAuctionDeadline(records, at)
	if err != nil {
		return time.Time{}, fmt.Errorf("read next auction deadline: %w", err)
	}
	next = sooner(next, auction)
	lineup, err := store.NextLineupDeadline(ctx, league, at)
	if err != nil {
		return time.Time{}, fmt.Errorf("read next lineup deadline: %w", err)
	}
	next = sooner(next, lineup)
	return next, nil
}

// sooner is the earlier of two deadlines, where zero means none.
func sooner(a, b time.Time) time.Time {
	if b.IsZero() || (!a.IsZero() && a.Before(b)) {
		return a
	}
	return b
}

func (w *DueWorker) liveInjuries() history.LiveInjurySource {
	if w.injuryFeed == nil {
		return nil
	}
	return liveInjuryAdapter{source: w.injuryFeed}
}

type liveInjuryAdapter struct {
	source NFLInjuryFeedSource
}

func (a liveInjuryAdapter) ReadLiveInjuries(ctx context.Context) (history.LiveInjuryReport, error) {
	feed, err := a.source.ReadNFLInjuryFeed(ctx)
	if err != nil {
		return history.LiveInjuryReport{}, fmt.Errorf("read NFL injury feed: %w", err)
	}
	designations := make(map[string]leaguerules.NFLStatus, len(feed.Injuries))
	for _, row := range feed.Injuries {
		designations[row.ID.String()] = leaguerules.NFLStatus(row.Status)
	}
	return history.LiveInjuryReport{
		Designations: designations,
		FetchedAt:    feed.FetchedAt,
		Available:    feed.Available,
	}, nil
}

func (a liveInjuryAdapter) RefreshLiveInjuries(ctx context.Context, season int) error {
	refresher, ok := a.source.(nflInjuryRefresher)
	if !ok {
		return nil
	}
	attempt, cancel := context.WithTimeout(ctx, autoLineupInjuryRefreshTimeout)
	defer cancel()
	if err := refresher.Refresh(attempt, season, nil, nil); err != nil {
		return fmt.Errorf("refresh NFL injury feed: %w", err)
	}
	return nil
}

// NativeOdds passes the odds read through to the host that holds the league's results.
func (h dueHost) NativeOdds(ctx context.Context, league string, season int, values commissioner.OddsValues) (commissioner.NativeOdds, error) {
	return nativeOdds(ctx, h.Host, league, season, values)
}
