package history

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/commissioner/market"
	"github.com/secureprospective/TheWarRoom/internal/db"
	"github.com/secureprospective/TheWarRoom/internal/domain"
	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
	"github.com/secureprospective/TheWarRoom/internal/measures"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

const liveBenchLeague = "native.livebench"

func openLiveBenchStore(b *testing.B, path string) (*Store, *db.Pools) {
	b.Helper()
	reg, err := measures.Embedded()
	if err != nil {
		b.Fatal(err)
	}
	pools, err := db.Open(context.Background(), path, SchemaVersion())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = pools.Close() })
	s := New(pools, reg)
	if err := s.Initialize(context.Background()); err != nil {
		b.Fatal(err)
	}
	return s, pools
}

type liveBenchLineups map[string][]commissioner.Starter

func (l liveBenchLineups) WeekLineup(_ context.Context, _ []commissioner.Record, _, franchise string, _, _ int) (commissioner.WeekLineup, error) {
	return commissioner.WeekLineup{Set: true, Starters: l[franchise]}, nil
}

func seedLiveBenchPulseLeague(b *testing.B) (*Store, *db.Pools, string, liveBenchLineups) {
	b.Helper()
	ctx := b.Context()
	dir := b.TempDir()
	reg, err := measures.Embedded()
	if err != nil {
		b.Fatal(err)
	}
	refPools, err := db.Open(ctx, filepath.Join(dir, "reference.db"), ReferenceSchemaVersion())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = refPools.Close() })
	if err := PrepareReferenceFile(ctx, refPools); err != nil {
		b.Fatal(err)
	}
	refStore := New(refPools, reg)
	refStore.SetClock(t0)

	leaguePools, err := db.OpenWithReference(ctx, filepath.Join(dir, "league.db"), LeagueSchemaVersion(), refPools)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = leaguePools.Close() })
	if err := CreateLeagueFile(ctx, leaguePools, LeagueFile{League: liveBenchLeague}); err != nil {
		b.Fatal(err)
	}
	s := New(leaguePools, reg)
	s.SetClock(t0)
	if err := s.Initialize(ctx); err != nil {
		b.Fatal(err)
	}
	s.SetSeasonScoreCache(true)

	exec := func(raw commissioner.RawCommand) commissioner.Receipt {
		r, err := s.ExecuteCommissioner(ctx, raw, "creator", nil)
		if err != nil {
			b.Fatalf("%s: %v", raw.Command, err)
		}
		return r
	}
	exec(commissioner.RawCommand{
		League: liveBenchLeague, Command: commissioner.Create,
		Args:   commissioner.RawArgs{Name: "Live Pulse Bench", Preset: commissioner.PresetLegacy, Source: commissioner.SourceMFLImport, Season: 2026, FranchiseCount: 32},
		Reason: "Benchmark setup", Effective: "now", Visibility: "league", Request: "create",
	})
	seed := &commissioner.RawNativeSnapshot{Season: 2026, RosterAt: t0(), DraftAt: t0(), FutureAt: t0()}
	lineups := liveBenchLineups{}
	for n := range 32 {
		team := fmt.Sprintf("franchise.%02d", n+1)
		seed.Franchises = append(seed.Franchises, commissioner.NativeFranchise{
			ID: team, HeldID: fmt.Sprintf("%04d", n+1), Name: fmt.Sprintf("Team %02d", n+1),
			Abbreviation: fmt.Sprintf("T%02d", n+1), Division: "A",
		})
		seed.StandingsOrder = append(seed.StandingsOrder, team)
		id := fmt.Sprintf("10%02d", n+1)
		player := commissioner.NativePlayer{
			ID: id, Name: fmt.Sprintf("Player %02d", n+1), Franchise: team,
			Status: domain.RosterActive, Salary: 1000000, ExpirationYear: 2028,
			ContractStatus: domain.CStatusUFA, AcquiredVia: "held",
		}
		seed.Players = append(seed.Players, player)
		lineups[team] = []commissioner.Starter{{Player: id, Name: player.Name}}
	}
	exec(commissioner.RawCommand{
		League: liveBenchLeague, Command: commissioner.NativeSeed, Args: commissioner.RawArgs{Native: seed},
		Expected: 1, Request: "seed", Reason: "Benchmark setup", Effective: "now", Visibility: "league",
	})
	exec(commissioner.RawCommand{
		League: liveBenchLeague, Command: commissioner.RulesSet,
		Args:     commissioner.RawArgs{Field: "schedule.regularWeeks", Value: json.RawMessage("1")},
		Expected: 2, Request: "weeks", Reason: "Benchmark setup", Effective: "now", Visibility: "league",
	})
	exec(commissioner.RawCommand{
		League: liveBenchLeague, Command: commissioner.RulesSet,
		Args:     commissioner.RawArgs{Field: "lineup.invalidPenalty", Value: json.RawMessage(`"none"`)},
		Expected: 3, Request: "penalty", Reason: "Benchmark setup", Effective: "now", Visibility: "league",
	})
	exec(commissioner.RawCommand{
		League: liveBenchLeague, Command: commissioner.ScheduleGenerate,
		Args:     commissioner.RawArgs{Schedule: &commissioner.RawScheduleArgs{Weeks: 3}},
		Expected: 4, Request: "generate", Reason: "Benchmark setup", Effective: "now", Visibility: "league",
	})
	exec(commissioner.RawCommand{
		League: liveBenchLeague, Command: commissioner.SchedulePublish,
		Args:     commissioner.RawArgs{Schedule: &commissioner.RawScheduleArgs{}},
		Expected: 5, Request: "publish", Reason: "Benchmark setup", Effective: "now", Visibility: "league",
	})
	s.SetNativeLineups(lineups)
	links := make([]PlayerIDLink, 0, 32)
	for n := 1; n <= 32; n++ {
		links = append(links, PlayerIDLink{
			IDType: "gsis", IDValue: fmt.Sprintf("00-000%04d", n), PlayerID: fmt.Sprintf("10%02d", n),
		})
	}
	if _, err := refStore.LinkPlayerIDs(ctx, "dynastyprocess", links); err != nil {
		b.Fatal(err)
	}
	feed, ok := refStore.reg.Feed("stats_player_week")
	if !ok {
		b.Fatal("weekly feed missing")
	}
	template, err := os.ReadFile("../../fantasyscore/source/testdata/weeks.csv")
	if err != nil {
		b.Fatal(err)
	}
	body := string(template)
	if err := refStore.Record(ctx, archiveFetch(feed.URLFor(2026), body, t0())); err != nil {
		b.Fatal(err)
	}
	seedLeaguePath := filepath.Join(dir, "league-seed.db")
	if _, err := leaguePools.Write().ExecContext(ctx, `VACUUM INTO ?`, seedLeaguePath); err != nil {
		b.Fatal(err)
	}
	return s, refPools, seedLeaguePath, lineups
}

func openPulseColdCopy(ctx context.Context, b *testing.B, seedLeaguePath string, refPools *db.Pools, lineups liveBenchLineups) (*Store, int64) {
	b.Helper()
	reg, err := measures.Embedded()
	if err != nil {
		b.Fatal(err)
	}
	copyPath := filepath.Join(b.TempDir(), "league-cold.db")
	copyBenchFile(b, seedLeaguePath, copyPath)
	pools, err := db.OpenWithReference(ctx, copyPath, LeagueSchemaVersion(), refPools)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = pools.Close() })
	s := New(pools, reg)
	s.SetClock(t0)
	if err := s.Initialize(ctx); err != nil {
		b.Fatal(err)
	}
	s.SetSeasonScoreCache(true)
	s.SetNativeLineups(lineups)
	if _, err := s.NativeResults(ctx, liveBenchLeague, 2026, 1); err != nil {
		b.Fatal(err)
	}
	recs, err := s.nativeRecords(ctx, liveBenchLeague)
	if err != nil {
		b.Fatal(err)
	}
	return s, int64(len(recs))
}

// BenchmarkLivePulseRead measures hot results and standings reads with the score cache on.
// Caller trace: cmd/twr-server/football_pins.go:527,544,570 and
// internal/leagueservice/native_legality_api.go:294,313 -> Store.NativeResults / Store.NativeStandings.
// Complementary to BenchmarkHostedPulseBurst in internal/serverhttp/request_tally_test.go.
func BenchmarkLivePulseRead(b *testing.B) {
	s, refPools, seedLeaguePath, lineups := seedLiveBenchPulseLeague(b)
	ctx := b.Context()
	if _, err := s.NativeResults(ctx, liveBenchLeague, 2026, 1); err != nil {
		b.Fatal(err)
	}
	if _, err := s.NativeStandings(ctx, liveBenchLeague, 2026); err != nil {
		b.Fatal(err)
	}
	b.Run("ResultsWarm", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			got, err := s.NativeResults(ctx, liveBenchLeague, 2026, 1)
			if err != nil {
				b.Fatal(err)
			}
			if len(got.Scores) != 32 {
				b.Fatalf("scores=%d want 32", len(got.Scores))
			}
		}
	})
	b.Run("ResultsColdAfterWrite", func(b *testing.B) {
		cold, coldRev := openPulseColdCopy(ctx, b, seedLeaguePath, refPools, lineups)
		coldSeq := 0
		b.ReportAllocs()
		for b.Loop() {
			b.StopTimer()
			coldSeq++
			raw := commissioner.RawCommand{
				League: liveBenchLeague, Command: commissioner.RulesSet,
				Args:     commissioner.RawArgs{Field: "cap.amount", Value: json.RawMessage(fmt.Sprintf("%d", 100000000000000+coldSeq%2))},
				Expected: coldRev, Request: fmt.Sprintf("pulse-write-%d", coldSeq),
				Reason: "Invalidate score cache", Effective: "now", Visibility: "league",
			}
			receipt, err := cold.ExecuteCommissioner(ctx, raw, "creator", nil)
			if err != nil {
				b.Fatal(err)
			}
			coldRev = receipt.Revision
			b.StartTimer()
			got, err := cold.NativeResults(ctx, liveBenchLeague, 2026, 1)
			if err != nil {
				b.Fatal(err)
			}
			if len(got.Scores) != 32 {
				b.Fatalf("scores=%d want 32", len(got.Scores))
			}
		}
	})
	b.Run("StandingsWarm", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			got, err := s.NativeStandings(ctx, liveBenchLeague, 2026)
			if err != nil {
				b.Fatal(err)
			}
			if len(got.Computed) != 32 {
				b.Fatalf("computed=%d want 32", len(got.Computed))
			}
		}
	})
}

func copyBenchFile(b *testing.B, from, to string) {
	b.Helper()
	srcRoot, err := os.OpenRoot(filepath.Dir(from))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = srcRoot.Close() }()
	data, err := srcRoot.ReadFile(filepath.Base(from))
	if err != nil {
		b.Fatal(err)
	}
	dstRoot, err := os.OpenRoot(filepath.Dir(to))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = dstRoot.Close() }()
	if err := dstRoot.WriteFile(filepath.Base(to), data, 0o600); err != nil {
		b.Fatal(err)
	}
}

func cachedCommitBenchSeed(b *testing.B, records int) string {
	b.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		b.Fatal(err)
	}
	dir := filepath.Join(home, "logs", "TheWarRoom", "livebench-cache")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		b.Fatal(err)
	}
	name := fmt.Sprintf("commit-%d-v%d.db", records, SchemaVersion())
	path := filepath.Join(dir, name)
	if _, err := os.Stat(path); err == nil {
		return path
	} else if !os.IsNotExist(err) {
		b.Fatal(err)
	}
	lockPath := path + ".lock"
	lockRoot, err := os.OpenRoot(dir)
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = lockRoot.Close() }()
	lock, err := lockRoot.OpenFile(name+".lock", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		b.Fatalf("cache build lock %s: %v", lockPath, err)
	}
	if err := lock.Close(); err != nil {
		b.Fatal(err)
	}
	defer func() { _ = lockRoot.Remove(name + ".lock") }()
	tmpPath := filepath.Join(b.TempDir(), "commit-seed.db")
	buildCommitBenchSeed(b, tmpPath, records)
	partial := path + ".partial"
	copyBenchFile(b, tmpPath, partial)
	if err := os.Rename(partial, path); err != nil {
		b.Fatal(err)
	}
	return path
}

func buildCommitBenchSeed(b *testing.B, dbPath string, records int) {
	b.Helper()
	ctx := b.Context()
	s, pools := openLiveBenchStore(b, dbPath)
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return now })
	exec := func(raw commissioner.RawCommand) commissioner.Receipt {
		r, err := s.ExecuteCommissioner(ctx, raw, "creator", nil)
		if err != nil {
			b.Fatalf("%s: %v", raw.Command, err)
		}
		now = now.Add(time.Microsecond)
		return r
	}
	r := exec(commissioner.RawCommand{
		League: liveBenchLeague, Command: commissioner.Create,
		Args:   commissioner.RawArgs{Name: "Commit Bench", Preset: commissioner.PresetLegacy, Source: commissioner.SourceMFLImport, Season: 2026, FranchiseCount: 32},
		Reason: "Benchmark setup", Effective: "now", Visibility: "league", Request: "create",
	})
	recs, err := s.nativeRecords(ctx, liveBenchLeague)
	if err != nil {
		b.Fatal(err)
	}
	r.Revision = int64(len(recs))
	seed := &commissioner.RawNativeSnapshot{Season: 2026, RosterAt: now, DraftAt: now, FutureAt: now}
	for n := range 32 {
		team := fmt.Sprintf("franchise.%02d", n+1)
		seed.Franchises = append(seed.Franchises, commissioner.NativeFranchise{
			ID: team, HeldID: fmt.Sprintf("%04d", n+1), Name: fmt.Sprintf("Team %02d", n+1),
			Abbreviation: fmt.Sprintf("T%02d", n+1), Division: "A",
		})
		seed.StandingsOrder = append(seed.StandingsOrder, team)
		seed.Players = append(seed.Players, commissioner.NativePlayer{
			ID: fmt.Sprintf("10%02d", n+1), Name: fmt.Sprintf("Player %02d", n+1), Franchise: team,
			Status: domain.RosterActive, Salary: 1000000, ExpirationYear: 2028,
			ContractStatus: domain.CStatusUFA, AcquiredVia: "held",
		})
	}
	exec(commissioner.RawCommand{
		League: liveBenchLeague, Command: commissioner.NativeSeed, Args: commissioner.RawArgs{Native: seed},
		Expected: r.Revision, Request: "seed", Reason: "Benchmark setup", Effective: "now", Visibility: "league",
	})
	existingEvents, err := s.Events(ctx, liveBenchLeague, commissioner.Stream, 0)
	if err != nil {
		b.Fatal(err)
	}
	seededRecords, err := commissionerRecords(existingEvents)
	if err != nil {
		b.Fatal(err)
	}
	rev := int64(len(seededRecords))
	tx, err := s.pools.Write().BeginTx(ctx, nil)
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	for rev < int64(records) {
		raw := commissioner.RawCommand{
			League: liveBenchLeague, Command: commissioner.RulesSet,
			Args:     commissioner.RawArgs{Field: "cap.amount", Value: json.RawMessage(fmt.Sprintf("%d", 100000000000000+rev%2))},
			Expected: rev, Request: fmt.Sprintf("seed.%06d", rev),
			Reason: "Benchmark history", Effective: "now", Visibility: "league",
		}
		prepared, canonical, err := preparedCommand(raw, "creator", true)
		if err != nil {
			b.Fatal(err)
		}
		receipt, err := s.appendCommissioner(ctx, tx, appendRequest{
			deferRosterRestore: true,
			raw:                prepared, principal: "creator", role: "commissioner", canonical: canonical, at: now,
			records: seededRecords,
		})
		if err != nil {
			b.Fatal(err)
		}
		seededRecords = append(seededRecords, commissioner.Record{
			CommandVersion: commissioner.DurableCommandVersion,
			Command:        prepared, Principal: "creator", Role: "commissioner",
			Canonical: canonical, Receipt: receipt,
		})
		rev = receipt.Revision
		now = now.Add(time.Microsecond)
	}
	if err := saveRosterRestorePoint(ctx, tx, liveBenchLeague, seededRecords); err != nil {
		b.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	if err := pools.Close(); err != nil {
		b.Fatal(err)
	}
}

func openCommitBenchLeague(b *testing.B, records int) (*Store, int64, time.Time) {
	b.Helper()
	seedPath := cachedCommitBenchSeed(b, records)
	workPath := filepath.Join(b.TempDir(), "commit.db")
	copyBenchFile(b, seedPath, workPath)
	s, pools := openLiveBenchStore(b, workPath)
	ctx := b.Context()
	var rev int64
	var latest string
	if err := pools.Read().QueryRowContext(ctx, `SELECT revision, recorded_at FROM league_event WHERE league=? AND stream=? ORDER BY revision DESC LIMIT 1`, liveBenchLeague, commissioner.Stream).Scan(&rev, &latest); err != nil {
		b.Fatal(err)
	}
	at, err := parseEventTime(latest)
	if err != nil {
		b.Fatal(err)
	}
	now := at.Add(time.Microsecond)
	s.SetClock(func() time.Time { return now })
	return s, rev, now
}

func runCommitRuleSetBench(b *testing.B, records int) {
	s, rev, _ := openCommitBenchLeague(b, records)
	ctx := b.Context()
	n := 0
	b.ReportAllocs()
	for b.Loop() {
		n++
		raw := commissioner.RawCommand{
			League: liveBenchLeague, Command: commissioner.RulesSet,
			Args:     commissioner.RawArgs{Field: "cap.amount", Value: json.RawMessage(fmt.Sprintf("%d", 100000000000010+n))},
			Expected: rev, Request: fmt.Sprintf("bench.rule.%d", n),
			Reason: "Benchmark rule commit", Effective: "now", Visibility: "league",
		}
		receipt, err := s.ExecuteCommissioner(ctx, raw, "creator", nil)
		if err != nil {
			b.Fatal(err)
		}
		rev = receipt.Revision
	}
}

func runCommitLineupSetBench(b *testing.B, records int) {
	s, rev, now := openCommitBenchLeague(b, records)
	ctx := b.Context()
	seat, err := s.ExecuteCommissioner(ctx, commissioner.RawCommand{
		League: liveBenchLeague, Command: "commish.seat.replace",
		Args:     commissioner.RawArgs{People: &commissioner.RawPeople{Franchise: "franchise.01", Principal: "owner.01"}},
		Expected: rev, Request: "bench.seat.01",
		Reason: "Seat owner for lineup bench", Effective: "now", Visibility: "league",
	}, "creator", nil)
	if err != nil {
		b.Fatal(err)
	}
	rev = seat.Revision
	for _, rule := range []struct {
		field, val string
	}{
		{"lineup.positions", `{"LB":{"min":1,"max":1}}`},
		{"lineup.groups", `{"defense":{"min":1,"max":1},"total":{"min":1,"max":1}}`},
	} {
		got, err := s.ExecuteCommissioner(ctx, commissioner.RawCommand{
			League: liveBenchLeague, Command: commissioner.RulesSet,
			Args:     commissioner.RawArgs{Field: rule.field, Value: json.RawMessage(rule.val)},
			Expected: rev, Request: "bench.lineup." + rule.field,
			Reason: "Allow single-player lineup for bench", Effective: "now", Visibility: "league",
		}, "creator", nil)
		if err != nil {
			b.Fatal(err)
		}
		rev = got.Revision
	}
	facts := nativecheck.Facts{}
	for n := range 32 {
		id := fmt.Sprintf("10%02d", n+1)
		facts[id] = nativecheck.PlayerFacts{
			Name: fmt.Sprintf("Player %02d", n+1), Position: leaguerules.LB,
			Team: "KC", DraftYear: 2024, DraftYearHeld: true, DesignationHeld: true, CareerGamesHeld: true,
		}
	}
	s.SetLineupEnvironment(&lineupEnvFake{
		facts: facts,
		locks: map[int]map[string]time.Time{1: {"KC": now.Add(24 * time.Hour)}},
		zone:  time.UTC,
	})
	n := 0
	b.ReportAllocs()
	for b.Loop() {
		n++
		raw := commissioner.RawCommand{
			League: liveBenchLeague, Command: commissioner.LineupSet,
			Args: commissioner.RawArgs{Lineup: &commissioner.RawLineupChange{
				Season: 2026, Week: 1, Franchise: "franchise.01", Starters: []string{"1001"},
			}},
			Expected: rev, Request: fmt.Sprintf("bench.lineup.%d", n),
			Reason: "Benchmark lineup commit", Effective: "now", Visibility: "private",
		}
		receipt, err := s.ExecuteCommissioner(ctx, raw, "owner.01", nil)
		if err != nil {
			b.Fatal(err)
		}
		rev = receipt.Revision
	}
}

// BenchmarkLiveCommitCommand measures committing commissioner commands onto 500- and 7,500-event ledgers.
// Caller trace: cmd/twr-server -> internal/leagueservice/mutations.go:118 -> Store.ExecuteCommissioner.
func BenchmarkLiveCommitCommand(b *testing.B) {
	b.Run("RuleSet500", func(b *testing.B) { runCommitRuleSetBench(b, 500) })
	b.Run("LineupSet500", func(b *testing.B) { runCommitLineupSetBench(b, 500) })
	b.Run("RuleSet7500", func(b *testing.B) { runCommitRuleSetBench(b, 7500) })
	b.Run("LineupSet7500", func(b *testing.B) { runCommitLineupSetBench(b, 7500) })
}

// BenchmarkLiveCommissionerRead7500 measures steady-state Commissioner readings on the cached 7,500-event ledger.
// Caller trace: cmd/twr-server -> internal/leagueservice/commissioner_api.go -> Store.Commissioner*.
func BenchmarkLiveCommissionerRead7500(b *testing.B) {
	s, _, _ := openCommitBenchLeague(b, 7500)
	ctx := b.Context()
	if _, err := s.nativeRecords(ctx, liveBenchLeague); err != nil {
		b.Fatal(err)
	}
	b.Run("People", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := s.CommissionerPeople(ctx, liveBenchLeague, "creator"); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Rules", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := s.CommissionerRules(ctx, liveBenchLeague); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Jobs", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := s.CommissionerJobs(ctx, liveBenchLeague); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Notes", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := s.CommissionerNotes(ctx, liveBenchLeague); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Digests", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := s.CommissionerDigests(ctx, liveBenchLeague, "creator", nil); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func seedAutoPickBenchDB(b *testing.B) (string, time.Time, nativecheck.Facts, fixedDraftRanking) {
	b.Helper()
	path := filepath.Join(b.TempDir(), "autopick-seed.db")
	s, pools := openLiveBenchStore(b, path)
	at := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return at })
	order := make([]string, 32)
	for i := range 32 {
		order[i] = fmt.Sprintf("franchise.%02d", i+1)
	}
	facts := nativecheck.Facts{}
	ranked := make([]string, 0, 64)
	for i := 1; i <= 64; i++ {
		id := fmt.Sprintf("%d", 1000+i)
		facts[id] = nativecheck.PlayerFacts{
			Name: "Player " + id, Position: leaguerules.LB,
			DraftYear: 2025, DraftYearHeld: true, DesignationHeld: true, CareerGamesHeld: true,
		}
		ranked = append(ranked, id)
	}
	ctx := b.Context()
	exec := func(cmd string, args commissioner.RawArgs, rev int64) int64 {
		raw := commissioner.RawCommand{
			League: liveBenchLeague, Command: cmd, Args: args, Expected: rev,
			Request: fmt.Sprintf("ap.%d.%s", rev, cmd), Reason: "Benchmark setup",
			Effective: "now", Visibility: "league",
		}
		r, err := s.ExecuteCommissionerWithFacts(ctx, raw, "creator", nil, facts, time.UTC)
		if err != nil {
			b.Fatalf("%s: %v", cmd, err)
		}
		return r.Revision
	}
	exec(commissioner.Create, commissioner.RawArgs{
		Name: "AutoPick Bench", Preset: commissioner.PresetDefault32, Source: commissioner.SourceNative,
		Season: 2026, FranchiseCount: 32,
	}, 0)
	recs, err := s.nativeRecords(ctx, liveBenchLeague)
	if err != nil {
		b.Fatal(err)
	}
	rev := int64(len(recs))
	rev = exec(commissioner.RulesSet, commissioner.RawArgs{Field: "draft.startupRounds", Value: json.RawMessage("1")}, rev)
	rev = exec(commissioner.RulesSet, commissioner.RawArgs{Field: "draft.startupOrder", Value: json.RawMessage(`"commissioner"`)}, rev)
	orderJSON, err := json.Marshal(order)
	if err != nil {
		b.Fatal(err)
	}
	rev = exec(commissioner.RulesSet, commissioner.RawArgs{Field: "draft.startupList", Value: orderJSON}, rev)
	exec(commissioner.DraftStartupOpen, commissioner.RawArgs{Draft: &commissioner.RawDraftArgs{Season: 2026, Startup: true}}, rev)
	at = at.Add(time.Second)
	if err := pools.Close(); err != nil {
		b.Fatal(err)
	}
	return path, at, facts, fixedDraftRanking{order: ranked}
}

// BenchmarkLiveDraftAutoPick measures a batch of 8 vacant-seat startup autopicks.
// Caller trace: cmd/twr-server -> internal/leagueservice/due_worker.go:215 -> Store.ProcessDueAutoPicksUpTo.
func BenchmarkLiveDraftAutoPick(b *testing.B) {
	seedPath, at, facts, rank := seedAutoPickBenchDB(b)
	seedBytes, err := os.ReadFile(seedPath)
	if err != nil {
		b.Fatal(err)
	}
	workDir := b.TempDir()
	workRoot, err := os.OpenRoot(workDir)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = workRoot.Close() })
	reg, err := measures.Embedded()
	if err != nil {
		b.Fatal(err)
	}
	ctx := b.Context()
	iter := 0
	b.ReportAllocs()
	for range b.N {
		b.StopTimer()
		iter++
		name := fmt.Sprintf("run-%d.db", iter)
		if err := workRoot.WriteFile(name, seedBytes, 0600); err != nil {
			b.Fatal(err)
		}
		dbPath := filepath.Join(workDir, name)
		pools, err := db.Open(ctx, dbPath, SchemaVersion())
		if err != nil {
			b.Fatal(err)
		}
		s := New(pools, reg)
		s.SetClock(func() time.Time { return at })
		if err := s.Initialize(ctx); err != nil {
			_ = pools.Close()
			b.Fatal(err)
		}
		b.StartTimer()
		more, err := s.ProcessDueAutoPicksUpTo(ctx, liveBenchLeague, at, facts, rank, 8)
		b.StopTimer()
		_ = pools.Close()
		if err != nil {
			b.Fatal(err)
		}
		if !more {
			b.Fatal("expected more due picks after batch of 8")
		}
	}
}

func setupWaiverProcess7500(b *testing.B) (*Store, []commissioner.Record, commissioner.RawCommand, time.Time, nativecheck.Facts) {
	b.Helper()
	s, rev, now := openCommitBenchLeague(b, 7500)
	ctx := b.Context()
	facts := nativecheck.Facts{
		"1001": {
			Name: "Player 01", Position: leaguerules.LB, Team: "KC",
			DraftYear: 2024, DraftYearHeld: true, DesignationHeld: true, CareerGamesHeld: true,
		},
	}
	exec := func(principal, cmd, visibility string, args commissioner.RawArgs, req string) commissioner.Receipt {
		raw := commissioner.RawCommand{
			League: liveBenchLeague, Command: cmd, Args: args, Expected: rev,
			Request: req, Reason: "Waiver process benchmark setup",
			Effective: "now", Visibility: visibility,
		}
		receipt, err := s.ExecuteCommissionerWithFacts(ctx, raw, principal, nil, facts, time.UTC)
		if err != nil {
			b.Fatalf("%s (%s): %v", cmd, req, err)
		}
		rev = receipt.Revision
		now = now.Add(time.Microsecond)
		s.SetClock(func() time.Time { return now })
		return receipt
	}
	for i := 1; i <= 3; i++ {
		team := fmt.Sprintf("franchise.%02d", i)
		owner := fmt.Sprintf("owner.%02d", i)
		exec("creator", "commish.seat.replace", "league", commissioner.RawArgs{
			People: &commissioner.RawPeople{Franchise: team, Principal: owner},
		}, fmt.Sprintf("waiver.seat.%02d", i))
	}
	for _, rule := range [][2]string{
		{"roster.limits", `{"min":0,"max":100}`},
		{"cap.amount", `100000000000`},
		{"calendar.windows", `{"native":{"start":{"month":1,"day":1},"opens":["cut","waiver_claim","ufa_bid","trade","ir"]}}`},
		{"calendar.tradeDeadline", `"2026-12-01T00:00:00Z"`},
	} {
		exec("creator", commissioner.RulesSet, "league", commissioner.RawArgs{
			Field: rule[0], Value: json.RawMessage(rule[1]),
		}, "waiver.rule."+rule[0])
	}
	cut := exec("owner.01", commissioner.RosterCut, "league", commissioner.RawArgs{
		Waiver: &commissioner.RawWaiverArgs{Player: "1001", Franchise: "franchise.01"},
	}, "waiver.cut.1001")
	exec("owner.02", commissioner.WaiverClaim, "private", commissioner.RawArgs{
		Waiver: &commissioner.RawWaiverArgs{Window: cut.Entry, Franchise: "franchise.02"},
	}, "waiver.claim.02")
	exec("owner.03", commissioner.WaiverClaim, "private", commissioner.RawArgs{
		Waiver: &commissioner.RawWaiverArgs{Window: cut.Entry, Franchise: "franchise.03"},
	}, "waiver.claim.03")
	now = now.Add(7 * 24 * time.Hour)
	s.SetClock(func() time.Time { return now })
	exec("creator", commissioner.NotePost, "league", commissioner.RawArgs{
		Note: &commissioner.RawNote{Text: "Trailing note after waiver close"},
	}, "waiver.trailing.note")
	records, err := s.SharedCommissionerRecords(ctx, liveBenchLeague)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := commissioner.GovernanceState(records); err != nil {
		b.Fatal(err)
	}
	raw := commissioner.RawCommand{
		League: liveBenchLeague, Command: commissioner.WaiverProcess,
		Args:     commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: cut.Entry}},
		Expected: rev, Request: "waiver.process.bench",
		Reason: "Process expired waiver window", Effective: "now", Visibility: "league",
	}
	check := raw
	if err := market.PrepareWaiverAppend(&check, "creator", records, now, facts, time.UTC); err != nil {
		b.Fatalf("preflight PrepareWaiverAppend: %v", err)
	}
	return s, records, raw, now, facts
}

// BenchmarkLiveWaiverProcess7500 measures PrepareWaiverAppend on a 7,500-event ledger with a trailing
// non-people NotePost after the waiver close time.
func BenchmarkLiveWaiverProcess7500(b *testing.B) {
	_, records, raw, now, facts := setupWaiverProcess7500(b)
	b.ReportAllocs()
	for b.Loop() {
		rawCopy := raw
		if err := market.PrepareWaiverAppend(&rawCopy, "creator", records, now, facts, time.UTC); err != nil {
			b.Fatal(err)
		}
	}
}
