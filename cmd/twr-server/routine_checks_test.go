package main

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/ingestion/espnnews"
	"github.com/secureprospective/TheWarRoom/internal/ingestion/livegame"
	"github.com/secureprospective/TheWarRoom/internal/leagueservice"
	"github.com/secureprospective/TheWarRoom/internal/offsite"
	"github.com/secureprospective/TheWarRoom/internal/serverstatus"
)

func TestStartPeriodicRecoversPanicAndKeepsTicking(t *testing.T) {
	var runs atomic.Int32
	secondDone := make(chan struct{}, 1)
	stop := startPeriodic(t.Context(), 0, 10*time.Millisecond, "test-job", func(context.Context) {
		n := runs.Add(1)
		if n == 1 {
			panic("boom")
		}
		if n == 2 {
			select {
			case secondDone <- struct{}{}:
			default:
			}
		}
	})
	defer stop()
	select {
	case <-secondDone:
	case <-time.After(time.Second):
		t.Fatalf("periodic job did not run after panic; runs=%d", runs.Load())
	}
}

func TestRoutineChecksDeferDuringLiveGamesAndRerunWeekly(t *testing.T) {
	ctx := t.Context()
	files := openTestServer(t, t.TempDir())
	games := leagueservice.NewLiveGames()
	now := time.Date(2026, 12, 25, 18, 0, 0, 0, time.UTC)
	games.Set([]livegame.Game{{ID: "g1", Status: "in"}}, time.Now(), "ESPN")
	if got := runRoutineChecksPass(ctx, files, games, func() time.Time { return now }); got != 0 {
		t.Fatalf("routine checks ran during live game: %d", got)
	}
	games.Set([]livegame.Game{{ID: "g1", Status: "post"}}, time.Now(), "ESPN")
	if got := runRoutineChecksPass(ctx, files, games, func() time.Time { return now }); got == 0 {
		t.Fatal("routine checks skipped when no live game is in progress")
	}
	checks := integrityChecks(files)()
	if len(checks) == 0 || checks[0].Check.At.IsZero() || checks[0].Check.Error != "" {
		t.Fatalf("expected healthy recorded integrity check: %+v", checks)
	}
	if got := runRoutineChecksPass(ctx, files, games, func() time.Time { return now.Add(time.Hour) }); got != 0 {
		t.Fatalf("routine checks re-ran before 7 days: %d", got)
	}
	if got := runRoutineChecksPass(ctx, files, games, func() time.Time { return now.Add(7*24*time.Hour + time.Minute) }); got == 0 {
		t.Fatal("routine checks did not re-run after 7 days with no writes")
	}
}

func TestRoutineChecksStopOnCancelMidSweep(t *testing.T) {
	files := openTestServer(t, t.TempDir())
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if got := runRoutineChecksPass(cancelled, files, nil, time.Now); got != 0 {
		t.Fatalf("cancelled sweep checked %d pools", got)
	}
}

func TestRoutineChecksDeferOnStaleLiveFeedWithinGraceThenResume(t *testing.T) {
	ctx := t.Context()
	files := openTestServer(t, t.TempDir())
	games := leagueservice.NewLiveGames()
	now := time.Now().UTC()
	// Feed is 11m old (board.Stale == true), last showing a game in progress: still defer!
	games.Set([]livegame.Game{{ID: "g1", Status: "in"}}, now.Add(-11*time.Minute), "ESPN")
	if !games.Board().Stale {
		t.Fatal("expected 11m-old board to be marked stale")
	}
	if got := runRoutineChecksPass(ctx, files, games, func() time.Time { return now }); got != 0 {
		t.Fatalf("routine checks ran during stale in-progress game (11m): %d", got)
	}
	// Feed is 11m old, last showing no live game: run normally.
	games.Set([]livegame.Game{{ID: "g1", Status: "post"}}, now.Add(-11*time.Minute), "ESPN")
	if got := runRoutineChecksPass(ctx, files, games, func() time.Time { return now }); got == 0 {
		t.Fatal("routine checks skipped when stale board showed game finished")
	}
	// Feed is 5h old (past grace window), last showing a game in progress: dead feed must not block forever.
	deadFeedFiles := openTestServer(t, t.TempDir())
	games.Set([]livegame.Game{{ID: "g1", Status: "in"}}, now.Add(-5*time.Hour), "ESPN")
	if got := runRoutineChecksPass(ctx, deadFeedFiles, games, func() time.Time { return now }); got == 0 {
		t.Fatal("routine checks blocked forever by 5h-old stale live feed")
	}
}

func TestHostedStatusSourceIncludesDatabaseIntegrity(t *testing.T) {
	ctx := t.Context()
	files := openTestServer(t, t.TempDir())
	backups := hostedBackups{league: func() (offsite.Status, bool) { return offsite.Status{}, false }}
	source := hostedStatusSource(files, &leaguePins{files: files.leagues}, backups)
	find := func() (serverstatus.State, bool) {
		for _, c := range source.Checks(ctx) {
			if c.Name == "Database integrity" {
				return c.State, true
			}
		}
		return "", false
	}
	if _, ok := find(); !ok {
		t.Fatal("hostedStatusSource omitted Database integrity check before sweep")
	}
	if got := runRoutineChecksPass(ctx, files, nil, time.Now); got == 0 {
		t.Fatal("routine checks skipped all pools")
	}
	if state, ok := find(); !ok || state != serverstatus.OK {
		t.Fatalf("Database integrity check after healthy sweep: ok=%v state=%q, want OK", ok, state)
	}
}

func TestStartHostedBackgroundWiresRoutineChecks(t *testing.T) {
	files := openTestServer(t, t.TempDir())
	stop := startHostedBackgroundWith(t.Context(), files, nil, nil, nil, nil, false, hostedBackgroundOptions{
		routineInitialDelay: 0,
		routineCadence:      time.Hour,
	})
	defer stop()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !files.signIns.LastCheck().At.IsZero() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("startHostedBackgroundWith did not run routine integrity checks")
}

type spyNewsTransport struct {
	calls atomic.Int32
}

func (s *spyNewsTransport) Do(req *http.Request) (*http.Response, error) {
	s.calls.Add(1)
	return nil, req.Context().Err()
}

func TestStartHostedBackgroundStartsExternalFeeds(t *testing.T) {
	files := openTestServer(t, t.TempDir())
	var spy spyNewsTransport
	news := leagueservice.NewNewsService(&spy, espnnews.DefaultEndpoints(), nil, nil)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	stop := startHostedBackground(cancelled, files, nil, news, nil, nil, false)
	stop()
	if got := spy.calls.Load(); got != 1 {
		t.Fatalf("news feed calls = %d, want 1", got)
	}
}
