package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/ingestion/livegame"
	"github.com/secureprospective/TheWarRoom/internal/leagueservice"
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
