package main

import (
	"context"
	"log"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/db"
	"github.com/secureprospective/TheWarRoom/internal/leagueservice"
	"github.com/secureprospective/TheWarRoom/internal/serverstatus"
	"github.com/secureprospective/TheWarRoom/internal/store/history"
)

const (
	routineCheckInitialDelay = 2 * time.Minute
	routineCheckCadence      = time.Hour
	staleLiveGameGrace       = 4 * time.Hour
)

// startPeriodic runs work after initialDelay and on every cadence tick until ctx ends.
// Panics inside work are logged and recovered so later ticks still execute.
func startPeriodic(ctx context.Context, initialDelay, cadence time.Duration, name string, work func(context.Context)) func() {
	workerCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	runOnce := func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("%s: panic recovered: %v", name, r)
			}
		}()
		work(workerCtx)
	}
	go func() {
		defer close(done)
		if initialDelay > 0 {
			timer := time.NewTimer(initialDelay)
			select {
			case <-workerCtx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		if workerCtx.Err() != nil {
			return
		}
		runOnce()
		ticker := time.NewTicker(cadence)
		defer ticker.Stop()
		for {
			select {
			case <-workerCtx.Done():
				return
			case <-ticker.C:
				runOnce()
			}
		}
	}()
	return func() { stop(); <-done }
}

func liveGameInProgress(games *leagueservice.LiveGames, now time.Time) bool {
	if games == nil {
		return false
	}
	board := games.Board()
	if board.Stale && (board.At.IsZero() || now.Sub(board.At) > staleLiveGameGrace) {
		return false
	}
	for _, game := range board.Games {
		if game.Status == "in" {
			return true
		}
	}
	return false
}

type namedPool struct {
	name  string
	pools *db.Pools
}

func openStatePools(files stateFiles) []namedPool {
	var out []namedPool
	for _, item := range []namedPool{
		{name: signInFileName, pools: files.signIns},
		{name: referenceFileName, pools: files.reference},
		{name: "server.db", pools: files.shared},
	} {
		if item.pools != nil {
			out = append(out, item)
		}
	}
	if files.leagues != nil {
		for _, league := range files.leagues.leagues() {
			if pools, ok := files.leagues.pools(league); ok {
				out = append(out, namedPool{name: league, pools: pools})
			}
		}
	}
	return out
}

func routineCheckUnhealthy(check db.RoutineCheck) bool {
	if check.Error != "" || len(check.Findings.ForeignKeys) > 0 {
		return true
	}
	for _, row := range check.Findings.Integrity {
		if row != "ok" {
			return true
		}
	}
	return false
}

func runRoutineChecksPass(ctx context.Context, files stateFiles, liveGames *leagueservice.LiveGames, now func() time.Time) int {
	checked := 0
	for _, item := range openStatePools(files) {
		at := now()
		if ctx.Err() != nil || liveGameInProgress(liveGames, at) {
			return checked
		}
		before := item.pools.LastCheck().At
		item.pools.CheckDue(ctx, at)
		after := item.pools.LastCheck()
		if after.At.Equal(before) {
			continue
		}
		checked++
		if routineCheckUnhealthy(after) {
			log.Printf("database integrity %s: error=%q integrity=%v foreign_keys=%d", item.name, after.Error, after.Findings.Integrity, len(after.Findings.ForeignKeys))
		}
	}
	return checked
}

func startHostedRoutineChecks(ctx context.Context, files stateFiles, liveGames *leagueservice.LiveGames, now func() time.Time, initialDelay, cadence time.Duration) func() {
	if now == nil {
		now = time.Now
	}
	return startPeriodic(ctx, initialDelay, cadence, "database integrity", func(runCtx context.Context) {
		runRoutineChecksPass(runCtx, files, liveGames, now)
	})
}

func integrityChecks(files stateFiles) func() []serverstatus.IntegrityCheck {
	return func() []serverstatus.IntegrityCheck {
		pools := openStatePools(files)
		out := make([]serverstatus.IntegrityCheck, len(pools))
		for i, item := range pools {
			out[i] = serverstatus.IntegrityCheck{Name: item.name, Check: item.pools.LastCheck()}
		}
		return out
	}
}

func hostedStatusSource(files stateFiles, leagues history.LeagueResolver, backups hostedBackups) serverstatus.Source {
	source := statusSource(files.signIns, leagues, backups)
	source.Integrity = integrityChecks(files)
	return source
}
