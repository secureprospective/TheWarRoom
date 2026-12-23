package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/db"
	"github.com/secureprospective/TheWarRoom/internal/fantasyscore/source"
	"github.com/secureprospective/TheWarRoom/internal/measures"
	"github.com/secureprospective/TheWarRoom/internal/store/history"
)

func cachedStartupBenchRoot(b *testing.B, league string, events int) (string, *db.Pools, *history.Store, db.AuditHead) {
	b.Helper()
	ctx := b.Context()
	reg, err := measures.Embedded()
	if err != nil {
		b.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		b.Fatal(err)
	}
	cacheBase := filepath.Join(home, "logs", "TheWarRoom", "livebench-cache")
	if err := os.MkdirAll(cacheBase, 0o700); err != nil {
		b.Fatal(err)
	}
	dirName := fmt.Sprintf("startup-%d-v%d", events, history.LeagueSchemaVersion())
	dir := filepath.Join(cacheBase, dirName)
	head := db.AuditHead{}
	if _, err := os.Stat(filepath.Join(dir, "ready")); err != nil {
		if !os.IsNotExist(err) {
			b.Fatal(err)
		}
		buildStartupBenchCache(b, cacheBase, dirName, league, events, reg, head)
	}
	refPools, err := db.Open(ctx, filepath.Join(dir, "reference.db"), history.ReferenceSchemaVersion())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = refPools.Close() })
	return leaguesRoot(dir), refPools, history.New(nil, reg), head
}

func buildStartupBenchCache(b *testing.B, cacheBase, dirName, league string, events int, reg *measures.Registry, head db.AuditHead) {
	b.Helper()
	ctx := b.Context()
	cacheRoot, err := os.OpenRoot(cacheBase)
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = cacheRoot.Close() }()
	lockName := dirName + ".lock"
	lock, err := cacheRoot.OpenFile(lockName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		b.Fatalf("startup cache lock %s: %v", lockName, err)
	}
	if err := lock.Close(); err != nil {
		b.Fatal(err)
	}
	defer func() { _ = cacheRoot.Remove(lockName) }()
	partialName := dirName + ".partial"
	partial := filepath.Join(cacheBase, partialName)
	_ = cacheRoot.RemoveAll(partialName)
	if err := os.MkdirAll(partial, 0o700); err != nil {
		b.Fatal(err)
	}
	refPools, err := db.Open(ctx, filepath.Join(partial, "reference.db"), history.ReferenceSchemaVersion())
	if err != nil {
		b.Fatal(err)
	}
	if err := history.PrepareReferenceFile(ctx, refPools); err != nil {
		_ = refPools.Close()
		b.Fatal(err)
	}
	leagueDir := filepath.Join(leaguesRoot(partial), league)
	leaguePath, err := leagueFilePath(leaguesRoot(partial), league)
	if err != nil {
		_ = refPools.Close()
		b.Fatal(err)
	}
	if err := os.MkdirAll(leagueDir, 0o700); err != nil {
		_ = refPools.Close()
		b.Fatal(err)
	}
	pools, err := db.OpenWithReference(ctx, leaguePath, history.LeagueSchemaVersion(), refPools)
	if err != nil {
		_ = refPools.Close()
		b.Fatal(err)
	}
	if err := history.CreateLeagueFile(ctx, pools, history.LeagueFile{League: league, Shared: head}); err != nil {
		_ = pools.Close()
		_ = refPools.Close()
		b.Fatal(err)
	}
	store := history.New(pools, reg)
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })
	raws := make([]commissioner.RawCommand, 0, events)
	raws = append(raws, commissioner.RawCommand{
		League: league, Command: commissioner.Create,
		Args:   commissioner.RawArgs{Name: "Startup Bench", Preset: commissioner.PresetLegacy, Source: commissioner.SourceNative, Season: 2026, FranchiseCount: 32},
		Reason: "Benchmark setup", Effective: "now", Visibility: "league", Request: "create",
	})
	for i := 1; i < events; i++ {
		raws = append(raws, commissioner.RawCommand{
			League: league, Command: commissioner.RulesSet,
			Args:     commissioner.RawArgs{Field: "cap.amount", Value: json.RawMessage(fmt.Sprintf("%d", 100000000000010+i))},
			Expected: int64(i), Request: fmt.Sprintf("startup.%06d", i),
			Reason: "Startup bench history", Effective: "now", Visibility: "league",
		})
	}
	if _, err := store.ExecuteCommissionerBatch(ctx, raws, "creator", nil); err != nil {
		_ = pools.Close()
		_ = refPools.Close()
		b.Fatal(err)
	}
	lines := make(map[string]source.PlayerWeek, 64)
	for i := range 64 {
		id := fmt.Sprintf("10%02d", i+1)
		lines[id] = source.PlayerWeek{
			Season: 2026, Week: 1, GameID: fmt.Sprintf("2026_01_G%02d", i%16+1),
			Provenance: source.ESPNLive,
		}
	}
	if err := store.SetLiveStats(ctx, 2026, 1, now, source.ESPNLive, nil, lines); err != nil {
		_ = pools.Close()
		_ = refPools.Close()
		b.Fatal(err)
	}
	if err := pools.Close(); err != nil {
		_ = refPools.Close()
		b.Fatal(err)
	}
	if err := refPools.Close(); err != nil {
		b.Fatal(err)
	}
	if err := cacheRoot.WriteFile(filepath.Join(partialName, "ready"), []byte("ok\n"), 0o600); err != nil {
		b.Fatal(err)
	}
	if err := os.Rename(partial, filepath.Join(cacheBase, dirName)); err != nil {
		b.Fatal(err)
	}
}

func runStartupBench(b *testing.B, events int) {
	const league = "native.startup"
	root, refPools, family, head := cachedStartupBenchRoot(b, league, events)
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		files, err := openLeagueFiles(ctx, root, refPools, family, head)
		if err != nil {
			b.Fatal(err)
		}
		file := files.open[league]
		if err := file.store.RestoreLiveStats(ctx); err != nil {
			_ = files.Close()
			b.Fatal(err)
		}
		b.StopTimer()
		if err := files.Close(); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
	}
}

// BenchmarkLiveStartupLargeHistory measures cold startup on 1,000- and 7,500-event league files with live stats.
// Caller trace: cmd/twr-server/hosted.go:259 -> openLeagueFiles (MigrateLeague + checkLeagueFile +
// VerifyAudit) -> history.Store.RestoreLiveStats (restores held live book and chronology).
func BenchmarkLiveStartupLargeHistory(b *testing.B) {
	b.Run("Events1000", func(b *testing.B) { runStartupBench(b, 1000) })
	b.Run("Events7500", func(b *testing.B) { runStartupBench(b, 7500) })
}
