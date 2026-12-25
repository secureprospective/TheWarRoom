package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	return leaguesRoot(filepath.Join(dir, "server.db")), refPools, history.New(nil, reg), head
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
	leagueDir := filepath.Join(leaguesRoot(filepath.Join(partial, "server.db")), league)
	leaguePath, err := leagueFilePath(leaguesRoot(filepath.Join(partial, "server.db")), league)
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
	seed := []commissioner.RawCommand{
		{
			League: league, Command: commissioner.Create,
			Args:   commissioner.RawArgs{Name: "Startup Bench", Preset: commissioner.PresetLegacy, Source: commissioner.SourceNative, Season: 2026, FranchiseCount: 32},
			Reason: "Benchmark setup", Effective: "now", Visibility: "league", Request: "create",
		},
		{
			League: league, Command: commissioner.RulesSet,
			Args:     commissioner.RawArgs{Field: "cap.amount", Value: json.RawMessage(fmt.Sprintf("%d", 100000000000010+1))},
			Expected: 1, Request: "startup.000001",
			Reason: "Startup bench history", Effective: "now", Visibility: "league",
		},
	}
	if _, err := store.ExecuteCommissionerBatch(ctx, seed, "creator", nil); err != nil {
		_ = pools.Close()
		_ = refPools.Close()
		b.Fatal(err)
	}
	if err := appendStartupRulesFast(ctx, pools, league, events, now); err != nil {
		_ = pools.Close()
		_ = refPools.Close()
		b.Fatal(err)
	}
	if _, err := store.VerifyAudit(ctx); err != nil {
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

func appendStartupRulesFast(ctx context.Context, pools *db.Pools, league string, events int, now time.Time) error {
	var payloadJSON string
	var effectiveAt, recordedAt, actor, scope, kind string
	var maxRev int64
	if err := pools.Read().QueryRowContext(ctx, `SELECT revision, effective_at, recorded_at, actor, scope, kind, payload FROM league_event WHERE league=? AND stream=? ORDER BY revision DESC LIMIT 1`, league, commissioner.Stream).Scan(&maxRev, &effectiveAt, &recordedAt, &actor, &scope, &kind, &payloadJSON); err != nil {
		return fmt.Errorf("read template event: %w", err)
	}
	if int64(events) <= maxRev {
		return nil
	}
	var template history.EventPayload
	if err := json.Unmarshal([]byte(payloadJSON), &template); err != nil {
		return fmt.Errorf("decode template payload: %w", err)
	}
	tx, err := pools.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("begin startup seed tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	const auditCols = `SELECT id,json_array(id,league,stream,revision,effective_at,recorded_at,actor,scope,kind,payload,input_hash,correlation_id,supersedes) FROM league_event WHERE id=?`
	for rev := maxRev + 1; rev <= int64(events); rev++ {
		req := fmt.Sprintf("startup.%06d", rev-1)
		raw := template.Commissioner.Command
		raw.Expected = rev - 1
		raw.Request = req
		raw.Args.Value = json.RawMessage(fmt.Sprintf("%d", 100000000000010+rev-1))
		canonical, err := raw.Canonical(actor)
		if err != nil {
			return fmt.Errorf("canonical startup event %d: %w", rev, err)
		}
		hash := sha256.Sum256([]byte(canonical))
		idSum := sha256.Sum256([]byte(league + "\x00" + req))
		entry := "act." + hex.EncodeToString(idSum[:])
		rec := *template.Commissioner
		rec.Command = raw
		rec.Canonical = canonical
		rec.Receipt.Entry = entry
		rec.Receipt.Revision = rev
		rec.Receipt.RecordedAt = now
		body, err := json.Marshal(history.EventPayload{Version: template.Version, Commissioner: &rec})
		if err != nil {
			return fmt.Errorf("encode startup event %d: %w", rev, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO league_event (id,league,stream,revision,effective_at,recorded_at,actor,scope,kind,payload,input_hash,correlation_id,supersedes) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,NULL)`,
			entry, league, commissioner.Stream, rev, effectiveAt, recordedAt, actor, scope, kind, string(body), hex.EncodeToString(hash[:]), req); err != nil {
			return fmt.Errorf("insert startup event %d: %w", rev, err)
		}
		var auditKey, auditPayload string
		if err := tx.QueryRowContext(ctx, auditCols, entry).Scan(&auditKey, &auditPayload); err != nil {
			return fmt.Errorf("read audit row %d: %w", rev, err)
		}
		if err := db.AppendAudit(ctx, tx, "league_event", auditKey, auditPayload); err != nil {
			return fmt.Errorf("append audit %d: %w", rev, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit startup seed tx: %w", err)
	}
	return nil
}

// BenchmarkLiveStartupLargeHistory measures cold startup on 1,000- and 7,500-event league files with live stats.
// Caller trace: cmd/twr-server/hosted.go:259 -> openLeagueFiles (MigrateLeague + checkLeagueFile +
// VerifyAudit) -> history.Store.RestoreLiveStats (restores held live book and chronology).
func BenchmarkLiveStartupLargeHistory(b *testing.B) {
	b.Run("Events1000", func(b *testing.B) { runStartupBench(b, 1000) })
	b.Run("Events7500", func(b *testing.B) { runStartupBench(b, 7500) })
}

func cachedMultiLeagueBenchRoot(b *testing.B, leagues []string, eventsPerLeague int) (string, *db.Pools, *history.Store, db.AuditHead) {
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
	dirName := fmt.Sprintf("startup-multi-%d-%d-v%d", len(leagues), eventsPerLeague, history.LeagueSchemaVersion())
	dir := filepath.Join(cacheBase, dirName)
	head := db.AuditHead{}
	if _, err := os.Stat(filepath.Join(dir, "ready")); err != nil {
		if !os.IsNotExist(err) {
			b.Fatal(err)
		}
		buildMultiLeagueBenchCache(b, cacheBase, dirName, leagues, eventsPerLeague, reg, head)
	}
	refPools, err := db.Open(ctx, filepath.Join(dir, "reference.db"), history.ReferenceSchemaVersion())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = refPools.Close() })
	return leaguesRoot(filepath.Join(dir, "server.db")), refPools, history.New(nil, reg), head
}

func buildMultiLeagueBenchCache(b *testing.B, cacheBase, dirName string, leagues []string, eventsPerLeague int, reg *measures.Registry, head db.AuditHead) {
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
		b.Fatalf("multi-league cache lock %s: %v", lockName, err)
	}
	_ = lock.Close()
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
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	for _, league := range leagues {
		seedBenchLeague(b, partial, league, eventsPerLeague, refPools, reg, head, now)
	}
	if err := seedMultiSeasonLiveStats(ctx, refPools, reg, now); err != nil {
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

func seedBenchLeague(b *testing.B, partial, league string, events int, refPools *db.Pools, reg *measures.Registry, head db.AuditHead, now time.Time) {
	b.Helper()
	ctx := b.Context()
	root := leaguesRoot(filepath.Join(partial, "server.db"))
	leagueDir := filepath.Join(root, league)
	leaguePath, err := leagueFilePath(root, league)
	if err != nil {
		b.Fatal(err)
	}
	if err := os.MkdirAll(leagueDir, 0o700); err != nil {
		b.Fatal(err)
	}
	pools, err := db.OpenWithReference(ctx, leaguePath, history.LeagueSchemaVersion(), refPools)
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = pools.Close() }()
	if err := history.CreateLeagueFile(ctx, pools, history.LeagueFile{League: league, Shared: head}); err != nil {
		b.Fatal(err)
	}
	store := history.New(pools, reg)
	store.SetClock(func() time.Time { return now })
	seed := []commissioner.RawCommand{
		{
			League: league, Command: commissioner.Create,
			Args:   commissioner.RawArgs{Name: "Multi Bench " + league, Preset: commissioner.PresetLegacy, Source: commissioner.SourceNative, Season: 2026, FranchiseCount: 32},
			Reason: "Benchmark setup", Effective: "now", Visibility: "league", Request: "create",
		},
		{
			League: league, Command: commissioner.RulesSet,
			Args:     commissioner.RawArgs{Field: "cap.amount", Value: json.RawMessage(fmt.Sprintf("%d", 100000000000010+1))},
			Expected: 1, Request: "startup.000001",
			Reason: "Startup bench history", Effective: "now", Visibility: "league",
		},
	}
	if _, err := store.ExecuteCommissionerBatch(ctx, seed, "creator", nil); err != nil {
		b.Fatal(err)
	}
	if err := appendStartupRulesFast(ctx, pools, league, events, now); err != nil {
		b.Fatal(err)
	}
	if _, err := store.VerifyAudit(ctx); err != nil {
		b.Fatal(err)
	}
}

func seedMultiSeasonLiveStats(ctx context.Context, refPools *db.Pools, reg *measures.Registry, now time.Time) error {
	store := history.New(refPools, reg)
	store.SetClock(func() time.Time { return now })
	for _, season := range []int{2024, 2025, 2026} {
		lines := make(map[string]source.PlayerWeek, 128)
		for i := range 128 {
			id := fmt.Sprintf("10%03d", i+1)
			lines[id] = source.PlayerWeek{
				Season: season, Week: 1, GameID: fmt.Sprintf("%d_01_G%02d", season, i%16+1),
				Provenance: source.ESPNLive,
			}
		}
		if err := store.SetLiveStats(ctx, season, 1, now, source.ESPNLive, nil, lines); err != nil {
			return fmt.Errorf("seed live stats %d: %w", season, err)
		}
	}
	return nil
}

// BenchmarkLiveStartupMultiLeague measures cold startup across 8 league files (500 events each)
// sharing a multi-season reference.db with live evidence from 2024-2026.
func BenchmarkLiveStartupMultiLeague(b *testing.B) {
	leagues := make([]string, 8)
	for i := range leagues {
		leagues[i] = fmt.Sprintf("native.multi-%02d", i+1)
	}
	root, refPools, family, head := cachedMultiLeagueBenchRoot(b, leagues, 500)
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		files, err := openLeagueFiles(ctx, root, refPools, family, head)
		if err != nil {
			b.Fatal(err)
		}
		for _, league := range leagues {
			if err := files.open[league].store.RestoreLiveStats(ctx); err != nil {
				_ = files.Close()
				b.Fatal(err)
			}
		}
		b.StopTimer()
		if err := files.Close(); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
	}
}
