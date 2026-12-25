package history

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/db"
	"github.com/secureprospective/TheWarRoom/internal/fantasyscore"
	"github.com/secureprospective/TheWarRoom/internal/fantasyscore/source"
	"github.com/secureprospective/TheWarRoom/internal/ingestion/livestats"
	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
	"github.com/secureprospective/TheWarRoom/internal/measures"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

// benchDirectoryPlayers is how many synthetic players each carry a gsis and a pfr link in the
// benchmark fixture: 110,000 outside ids, matching the ~125k directory DynastyProcess loads on the Lab.
const benchDirectoryPlayers = 55000

// benchScoreCacheLeague uses hosted storage with a realistic player directory in the reference file.
func benchScoreCacheLeague(t *testing.T) *bracketFixture {
	t.Helper()
	f, _ := splitScoreCacheLeague(t)
	seedBenchDirectory(t, f.s, benchDirectoryPlayers)
	return f
}

func seedBenchDirectory(t *testing.T, s *Store, players int) {
	t.Helper()
	ctx := t.Context()
	tx, err := s.pools.ReferencePools().BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	const seedSQL = `
WITH RECURSIVE seq(n) AS (
	SELECT 1 UNION ALL SELECT n + 1 FROM seq WHERE n < ?
)
INSERT INTO canonical_player(id) SELECT printf('player.%032d', n) FROM seq;
WITH RECURSIVE seq(n) AS (
	SELECT 1 UNION ALL SELECT n + 1 FROM seq WHERE n < ?
)
INSERT INTO player_external_id(provider, value, player)
SELECT 'mfl', printf('%06d', 200000 + n), printf('player.%032d', n) FROM seq
UNION ALL
SELECT 'gsis', printf('00-%07d', 200000 + n), printf('player.%032d', n) FROM seq
UNION ALL
SELECT 'pfr', printf('Bench%05d', n), printf('player.%032d', n) FROM seq;`
	if _, err := tx.ExecContext(ctx, seedSQL, players, players); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// TestResultsReadCost measures results reads on a 32-team league with the score cache on: one phone
// polling (sequential) and the burst after a score change, when 20 phones re-read the same week at once.
// Opt-in: TWR_BENCH=1.
func TestResultsReadCost(t *testing.T) {
	if os.Getenv("TWR_BENCH") == "" {
		t.Skip("set TWR_BENCH=1 to measure")
	}
	f := benchScoreCacheLeague(t)
	ctx := t.Context()
	first := readResults(t, f)
	seq := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := f.s.NativeResults(ctx, bracketLeague, 2026, 1); err != nil {
				b.Fatal(err)
			}
		}
	})
	t.Logf("results.read sequential: %s %s", seq.String(), seq.MemString())
	hosted := commissioner.WithCredentialAdmission(ctx, nil) // server requests never join shareReading
	writes := 0
	burst := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			writes++
			changeScore(t, f, first.Games[0].Home, fmt.Sprintf("bench-%d", writes)) //nolint:contextcheck // the write uses the test context, outside the timed burst
			b.StartTimer()
			var wg sync.WaitGroup
			for range 20 {
				wg.Go(func() {
					if _, err := f.s.NativeResults(hosted, bracketLeague, 2026, 1); err != nil {
						t.Error(err)
					}
				})
			}
			wg.Wait()
		}
	})
	t.Logf("results.read burst of 20 after a write: %s per burst", burst.String())
}

// TestResultsStandingsReadCost serves results.read and standings.read the way hosted phones poll between
// score changes: 16 readers per CPU, the memo warm, each answer encoded to JSON as workflowJSON does. Opt-in: TWR_BENCH=1; run
// with GOMAXPROCS=2 to match the Lab.
func TestResultsStandingsReadCost(t *testing.T) {
	if os.Getenv("TWR_BENCH") == "" {
		t.Skip("set TWR_BENCH=1 to measure")
	}
	f := benchScoreCacheLeague(t)
	hosted := commissioner.WithCredentialAdmission(t.Context(), nil)
	reads := []struct {
		name string
		read func() (any, error)
	}{
		{"results.read", func() (any, error) { return f.s.NativeResults(hosted, bracketLeague, 2026, 1) }},
		{"standings.read", func() (any, error) { return f.s.NativeStandings(hosted, bracketLeague, 2026) }},
	}
	for _, item := range reads {
		if _, err := item.read(); err != nil {
			t.Fatal(err)
		}
		seq := testing.Benchmark(func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				out, err := item.read()
				if err != nil {
					b.Fatal(err)
				}
				if _, err := encodeLikeWorkflow(out); err != nil {
					b.Fatal(err)
				}
			}
		})
		t.Logf("%s sequential: %s %s", item.name, seq.String(), seq.MemString())
		par := testing.Benchmark(func(b *testing.B) {
			b.ReportAllocs()
			b.SetParallelism(16)
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					out, err := item.read()
					if err != nil {
						b.Error(err)
						return
					}
					if _, err := encodeLikeWorkflow(out); err != nil {
						b.Error(err)
						return
					}
				}
			})
		})
		t.Logf("%s parallel: %s %s", item.name, par.String(), par.MemString())
	}
}

// encodeLikeWorkflow encodes an answer the way commandcatalog's workflowJSON does.
func encodeLikeWorkflow(v any) ([]byte, error) {
	if encoded, ok := v.(interface{ EncodedJSON() ([]byte, error) }); ok {
		return encoded.EncodedJSON()
	}
	return json.Marshal(v)
}

// TestStandingsReadBench runs standings.read as hosted phones poll it, five times: memo warm, 16 readers per CPU,
// each answer encoded as workflowJSON does. Opt-in: TWR_BENCH=1, with GOMAXPROCS=2.
func TestStandingsReadBench(t *testing.T) {
	if os.Getenv("TWR_BENCH") == "" {
		t.Skip("set TWR_BENCH=1 to measure")
	}
	f := scoreCacheLeague(t, true)
	hosted := commissioner.WithCredentialAdmission(t.Context(), nil)
	for run := range 5 {
		r := testing.Benchmark(func(b *testing.B) {
			b.ReportAllocs()
			b.SetParallelism(16)
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					out, err := f.s.NativeStandings(hosted, bracketLeague, 2026)
					if err != nil {
						b.Error(err)
						return
					}
					if _, err := encodeLikeWorkflow(out); err != nil {
						b.Error(err)
						return
					}
				}
			})
		})
		t.Logf("standings.read run %d: %s %s", run, r.String(), r.MemString())
	}
}

const (
	pileupWeeks       = 11
	pileupStarters    = 9
	pileupTeams       = 32
	pileupRequestCap  = 5 * time.Second
	pileupLeagueReadC = 4 // matches cmd/twr-server/league_files.go leagueReaders = 4
)

func pileupPlayerID(team, slot int) string {
	return fmt.Sprintf("%04d", 2000+(team-1)*pileupStarters+slot)
}

func pileupGSIS(team, slot int) string {
	return fmt.Sprintf("00-%07d", 9100000+(team-1)*pileupStarters+slot)
}

func pileupLeague(t *testing.T) (*bracketFixture, *Store) {
	t.Helper()
	ctx := t.Context()
	dir := t.TempDir()
	reg, err := measures.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	refPools, err := db.Open(ctx, filepath.Join(dir, "reference.db"), ReferenceSchemaVersion())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = refPools.Close() })
	if err := PrepareReferenceFile(ctx, refPools); err != nil {
		t.Fatal(err)
	}
	refStore := New(refPools, reg)
	refStore.SetClock(t0)

	leaguePools, err := db.OpenWithReference(ctx, filepath.Join(dir, "league.db"), LeagueSchemaVersion(), refPools)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = leaguePools.Close() })
	leaguePools.Read().SetMaxOpenConns(pileupLeagueReadC)
	leaguePools.Read().SetMaxIdleConns(pileupLeagueReadC)
	if err := CreateLeagueFile(ctx, leaguePools, LeagueFile{League: bracketLeague}); err != nil {
		t.Fatal(err)
	}
	leagueStore := New(leaguePools, reg)
	leagueStore.SetClock(t0)
	if err := leagueStore.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	leagueStore.SetSeasonScoreCache(true)

	seedPileupLeague(t, leagueStore, refStore)
	seedBenchDirectory(t, refStore, benchDirectoryPlayers)
	return &bracketFixture{s: leagueStore, pools: leaguePools}, refStore
}

func seedPileupLeague(t *testing.T, leagueStore, refStore *Store) {
	t.Helper()
	runScoreCommand(t, leagueStore, importedLegacy(0), "creator")
	seed := bracketSeedCommand(t)
	snap := *seed.Args.Native
	players := make([]commissioner.NativePlayer, 0, pileupTeams*pileupStarters)
	for team := 1; team <= pileupTeams; team++ {
		for slot := range pileupStarters {
			players = append(players, commissioner.NativePlayer{
				ID: pileupPlayerID(team, slot), Franchise: franchiseID(team),
				Status: "ROSTER", Salary: 100000, ExpirationYear: 2028,
				ContractStatus: "UFA", ContractInfo: "Pileup fixture",
			})
		}
	}
	snap.Players = players
	seed.Args.Native = &snap
	runScoreCommand(t, leagueStore, seed, "creator")
	runScoreCommand(t, leagueStore, ruleCommand("schedule.regularWeeks", fmt.Sprint(pileupWeeks), "now", "Choose the season length", 2), "creator")
	runScoreCommand(t, leagueStore, ruleCommand("lineup.invalidPenalty", `"none"`, "now", "Score fixture lineups as they are", 3), "creator")
	gen := commissioner.RawCommand{League: bracketLeague, Command: commissioner.ScheduleGenerate,
		Args: commissioner.RawArgs{Schedule: &commissioner.RawScheduleArgs{Weeks: pileupWeeks}}, Expected: 4, Request: "generate",
		Effective: "now", Visibility: "league"}
	runScoreCommand(t, leagueStore, gen, "creator")
	pub := commissioner.RawCommand{League: bracketLeague, Command: commissioner.SchedulePublish,
		Args: commissioner.RawArgs{Schedule: &commissioner.RawScheduleArgs{}}, Expected: 5, Request: "publish",
		Effective: "now", Visibility: "league"}
	runScoreCommand(t, leagueStore, pub, "creator")

	env := &lineupEnvFake{
		facts: nativecheck.Facts{},
		locks: map[int]map[string]time.Time{},
		zone:  time.UTC,
	}
	futureKickoff := t0().Add(24 * time.Hour)
	for week := 1; week <= pileupWeeks; week++ {
		env.locks[week] = map[string]time.Time{"PIT": futureKickoff}
	}
	for team := 1; team <= pileupTeams; team++ {
		for slot := range pileupStarters {
			pid := pileupPlayerID(team, slot)
			env.facts[pid] = nativecheck.PlayerFacts{
				Name:     fmt.Sprintf("Player %s", pid),
				Position: leaguerules.QB, Team: "PIT",
			}
		}
	}
	leagueStore.SetLineupEnvironment(env)

	rev := revision(t, leagueStore)
	req := 0
	for week := 1; week <= pileupWeeks; week++ {
		for team := 1; team <= pileupTeams; team++ {
			starters := make([]string, pileupStarters)
			for slot := range pileupStarters {
				starters[slot] = pileupPlayerID(team, slot)
			}
			req++
			raw := commissioner.RawCommand{
				League: bracketLeague, Command: commissioner.LineupCorrect,
				Effective: "now", Visibility: "league", Reason: "Seed realistic week lineup",
				Args:     commissioner.RawArgs{Lineup: &commissioner.RawLineupChange{Season: 2026, Franchise: franchiseID(team), Week: week, Starters: starters}},
				Expected: rev, Request: fmt.Sprintf("pileup-lineup-%d", req),
			}
			runScoreCommand(t, leagueStore, raw, "creator")
			rev++
		}
	}

	links := make([]PlayerIDLink, 0, pileupTeams*pileupStarters)
	for team := 1; team <= pileupTeams; team++ {
		for slot := range pileupStarters {
			links = append(links, PlayerIDLink{
				IDType: "gsis", IDValue: pileupGSIS(team, slot), PlayerID: pileupPlayerID(team, slot),
			})
		}
	}
	if _, err := refStore.LinkPlayerIDs(t.Context(), "dynastyprocess", links); err != nil {
		t.Fatal(err)
	}
	putPileupSeasonWeeks(t, refStore, pileupWeeks, t0())
}

func putPileupSeasonWeeks(t *testing.T, s *Store, weeks int, at time.Time) {
	t.Helper()
	body, err := os.ReadFile("../../fantasyscore/source/testdata/weeks.csv")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(bytes.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	col := map[string]int{}
	for i, name := range rows[0] {
		col[name] = i
	}
	out := make([][]string, 1, 1+pileupTeams*pileupStarters*weeks)
	out[0] = rows[0]
	for team := 1; team <= pileupTeams; team++ {
		for slot := range pileupStarters {
			for week := 1; week <= weeks; week++ {
				row := append([]string(nil), rows[1]...)
				row[col["player_id"]] = pileupGSIS(team, slot)
				row[col["season"]] = "2026"
				row[col["week"]] = fmt.Sprint(week)
				row[col["game_id"]] = fmt.Sprintf("2026_%02d_PIT_NYJ", week)
				row[col["passing_yards"]] = fmt.Sprint(100 + 7*team + 5*slot + 3*week)
				out = append(out, row)
			}
		}
	}
	var buf strings.Builder
	if err := csv.NewWriter(&buf).WriteAll(out); err != nil {
		t.Fatal(err)
	}
	feed, ok := s.reg.Feed("stats_player_week")
	if !ok {
		t.Fatal("missing weekly feed")
	}
	if err := s.Record(t.Context(), archiveFetch(feed.URLFor(2026), buf.String(), at)); err != nil {
		t.Fatal(err)
	}
}

type pileupStats struct {
	min, median, max, total time.Duration
	overCap                 int
}

func measureDistinctWeeks(ctx context.Context, t *testing.T, s *Store, weeks []int) pileupStats {
	t.Helper()
	durs := make([]time.Duration, len(weeks))
	errs := make([]error, len(weeks))
	start := make(chan struct{})
	wallStart := time.Now()
	var wg sync.WaitGroup
	for i, w := range weeks {
		wg.Go(func() {
			<-start
			t0 := time.Now()
			out, err := s.NativeResults(ctx, bracketLeague, 2026, w)
			if err == nil {
				_, err = encodeLikeWorkflow(out)
			}
			durs[i] = time.Since(t0)
			errs[i] = err
		})
	}
	close(start)
	wg.Wait()
	total := time.Since(wallStart)
	for i, err := range errs {
		if err != nil {
			t.Fatalf("week %d failed: %v", weeks[i], err)
		}
	}
	slices.Sort(durs)
	overCap := 0
	for _, d := range durs {
		if d > pileupRequestCap {
			overCap++
		}
	}
	return pileupStats{min: durs[0], median: durs[len(durs)/2], max: durs[len(durs)-1], total: total, overCap: overCap}
}

func startBurstProfiles(t *testing.T, dir, suffix string) func() {
	t.Helper()
	if dir == "" {
		return func() {}
	}
	if err := os.MkdirAll(dir, 0o750); err != nil { //nolint:gosec // G703: opt-in TWR_PROFILE_DIR chosen by operator.
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	cpuFile, err := root.Create(fmt.Sprintf("cpu-%s.prof", suffix))
	if err != nil {
		_ = root.Close()
		t.Fatal(err)
	}
	if err := pprof.StartCPUProfile(cpuFile); err != nil {
		_ = cpuFile.Close()
		_ = root.Close()
		t.Fatal(err)
	}
	runtime.SetMutexProfileFraction(1)
	runtime.SetBlockProfileRate(1)
	return func() {
		defer func() {
			if err := root.Close(); err != nil {
				t.Fatal(err)
			}
		}()
		pprof.StopCPUProfile()
		if err := cpuFile.Close(); err != nil {
			t.Fatal(err)
		}
		writeNamedProfile(t, root, "mutex", fmt.Sprintf("mutex-%s.prof", suffix))
		writeNamedProfile(t, root, "block", fmt.Sprintf("block-%s.prof", suffix))
		runtime.GC()
		heapFile, err := root.Create(fmt.Sprintf("mem-%s.prof", suffix))
		if err != nil {
			t.Fatal(err)
		}
		if err := pprof.WriteHeapProfile(heapFile); err != nil {
			_ = heapFile.Close()
			t.Fatal(err)
		}
		if err := heapFile.Close(); err != nil {
			t.Fatal(err)
		}
		runtime.SetMutexProfileFraction(0)
		runtime.SetBlockProfileRate(0)
	}
}

func writeNamedProfile(t *testing.T, root *os.Root, name, file string) {
	t.Helper()
	f, err := root.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}()
	p := pprof.Lookup(name)
	if p == nil {
		t.Fatalf("missing profile %q", name)
	}
	if err := p.WriteTo(f, 0); err != nil {
		t.Fatal(err)
	}
}

func lineupEditorOp(ctx context.Context, t *testing.T, s *Store, req string, doWrite bool) (readDur, writeDur time.Duration) {
	t.Helper()
	t0 := time.Now()
	records, err := s.nativeRecords(ctx, bracketLeague)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := commissioner.LedgerWeekLineup(records, franchiseID(1), 2026, 1); err != nil {
		t.Fatal(err)
	}
	readDur = time.Since(t0)
	if !doWrite {
		return readDur, 0
	}
	starters := make([]string, pileupStarters)
	for slot := range pileupStarters {
		starters[slot] = pileupPlayerID(1, slot)
	}
	raw := commissioner.RawCommand{
		League: bracketLeague, Command: commissioner.LineupCorrect,
		Effective: "now", Visibility: "league", Reason: "Pileup editor write probe",
		Args:     commissioner.RawArgs{Lineup: &commissioner.RawLineupChange{Season: 2026, Franchise: franchiseID(1), Week: 1, Starters: starters}},
		Expected: revision(t, s), Request: req, //nolint:contextcheck // test helper reads t.Context() internally.
	}
	tw := time.Now()
	if _, err := s.ExecuteCommissioner(t.Context(), raw, "creator", nil); err != nil { //nolint:contextcheck // write uses t.Context(), not read ctx.
		t.Fatal(err)
	}
	writeDur = time.Since(tw)
	return readDur, writeDur
}

// TestResultsReadConcurrentPileup reproduces pulseReads.ts's distinct-week results.read pile-up on a
// 32-team league with a 55k-player directory, 4-reader league pool, 11 published weeks and 9 starters
// per team. Opt-in: TWR_BENCH=1. Set TWR_PROFILE_DIR and TWR_PROFILE_SUFFIX to capture pprof profiles.
func TestResultsReadConcurrentPileup(t *testing.T) {
	if os.Getenv("TWR_BENCH") == "" {
		t.Skip("set TWR_BENCH=1 to measure")
	}
	f, _ := pileupLeague(t)
	hosted := commissioner.WithCredentialAdmission(t.Context(), nil)
	first := readResults(t, f)
	t.Logf("GOMAXPROCS=%d leagueReaders=%d teams=%d starters=%d weeks=%d",
		runtime.GOMAXPROCS(0), pileupLeagueReadC, pileupTeams, pileupStarters, pileupWeeks)

	runCase := func(label string, weeks []int, cold bool, writeID string) pileupStats {
		if cold {
			changeScore(t, f, first.Games[0].Home, writeID) //nolint:contextcheck // test helper uses t.Context() internally.
		}
		st := measureDistinctWeeks(hosted, t, f.s, weeks)
		t.Logf("%-28s min=%v median=%v max=%v total=%v over5s=%d/%d",
			label, st.min, st.median, st.max, st.total, st.overCap, len(weeks))
		return st
	}

	// Baseline (a): 1 week cold & warm.
	runCase("1w cold (app)", []int{1}, true, "pileup-1w-cold")
	runCase("1w warm (app)", []int{1}, false, "")

	// Lineup editor baseline alone.
	baseRead, baseWrite := lineupEditorOp(hosted, t, f.s, "pileup-lineup-base", true)
	t.Logf("%-28s read=%v write=%v", "lineup editor alone", baseRead, baseWrite)

	// Capture profiles around the cold 5w and 11w distinct-week bursts.
	profDir := os.Getenv("TWR_PROFILE_DIR")
	suffix := os.Getenv("TWR_PROFILE_SUFFIX")
	if suffix == "" {
		suffix = fmt.Sprintf("g%d", runtime.GOMAXPROCS(0))
	}
	stopProf := startBurstProfiles(t, profDir, suffix)

	// (b) 5 distinct weeks in parallel: cold & warm.
	runCase("5w cold (app)", []int{1, 2, 3, 4, 5}, true, "pileup-5w-cold")
	runCase("5w warm (app)", []int{1, 2, 3, 4, 5}, false, "")

	// (c) 11 distinct weeks in parallel: cold & warm.
	allWeeks := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}
	runCase("11w cold (app)", allWeeks, true, "pileup-11w-cold")
	runCase("11w warm (app)", allWeeks, false, "")

	stopProf()

	// (d) Concurrent lineup editor while 5 cold distinct-week results.read run in parallel.
	changeScore(t, f, first.Games[0].Home, "pileup-5w-editor")
	var concRead, concWrite time.Duration
	var wg sync.WaitGroup
	wg.Go(func() {
		concRead, concWrite = lineupEditorOp(hosted, t, f.s, "pileup-lineup-conc", true)
	})
	stConc := measureDistinctWeeks(hosted, t, f.s, []int{1, 2, 3, 4, 5})
	wg.Wait()
	t.Logf("%-28s min=%v median=%v max=%v total=%v over5s=%d/5",
		"5w cold + editor", stConc.min, stConc.median, stConc.max, stConc.total, stConc.overCap)
	t.Logf("%-28s read=%v write=%v (vs alone read=%v write=%v)",
		"lineup editor concurrent", concRead, concWrite, baseRead, baseWrite)

	// (e) Recorded weeks 1..10 (cutoverWeek=11) so recordedStarters.apply also runs on 5w/11w cold.
	schedule, err := commissioner.ScheduleReading(bracketLeague, mustRecords(t, f.s))
	if err != nil {
		t.Fatal(err)
	}
	teams := make([]commissioner.RecordedTeamResult, 0, pileupTeams*10)
	for week := 1; week <= 10; week++ {
		for team := 1; team <= pileupTeams; team++ {
			result := "W"
			if team%2 == 0 {
				result = "L"
			}
			teams = append(teams, commissioner.RecordedTeamResult{
				Franchise: franchiseID(team), Week: week, Points: leaguerules.Decimal(1000000 + team*1000 + week*100), Result: result,
			})
		}
	}
	held := &commissioner.RawRecordedResults{Season: 2026, CutoverWeek: 11, Teams: teams}
	genRec := commissioner.RawCommand{
		League: bracketLeague, Command: commissioner.ScheduleGenerate,
		Args:     commissioner.RawArgs{Schedule: &commissioner.RawScheduleArgs{Weeks: pileupWeeks, Fixtures: schedule.Weeks, Recorded: held}},
		Expected: revision(t, f.s), Request: "pileup-recorded-generate",
		Effective: "now", Visibility: "league",
	}
	runScoreCommand(t, f.s, genRec, "creator")
	pubRec := commissioner.RawCommand{
		League: bracketLeague, Command: commissioner.SchedulePublish,
		Args:     commissioner.RawArgs{Schedule: &commissioner.RawScheduleArgs{}},
		Expected: revision(t, f.s), Request: "pileup-recorded-publish",
		Effective: "now", Visibility: "league",
	}
	runScoreCommand(t, f.s, pubRec, "creator")

	runCase("5w cold (recorded)", []int{1, 2, 3, 4, 5}, true, "pileup-5w-rec-cold")
	runCase("5w warm (recorded)", []int{1, 2, 3, 4, 5}, false, "")
	runCase("11w cold (recorded)", allWeeks, true, "pileup-11w-rec-cold")
	runCase("11w warm (recorded)", allWeeks, false, "")
}

const (
	realPileupWeeks         = 11
	realPileupStarters      = 21
	realPileupTeams         = 32
	realPileupExtraPlayers  = 960
	realPileupLineupUpdates = 3
	realPileupTargetEvents  = 7500
)

type realPileupCounts struct {
	events       int
	lineupEvents int
	statRows     int
}

func realPileupPosition(slot int) leaguerules.Position {
	switch {
	case slot == 0:
		return leaguerules.QB
	case slot <= 2:
		return leaguerules.RB
	case slot <= 5:
		return leaguerules.WR
	case slot == 6:
		return leaguerules.TE
	case slot == 7:
		return leaguerules.PK
	case slot <= 9:
		return leaguerules.DT
	case slot <= 11:
		return leaguerules.DE
	case slot <= 16:
		return leaguerules.LB
	case slot <= 18:
		return leaguerules.CB
	default:
		return leaguerules.S
	}
}

func realPileupPlayerID(team, slot int) string {
	return fmt.Sprintf("%04d", 2000+(team-1)*realPileupStarters+slot)
}

func realPileupGSIS(team, slot int) string {
	return fmt.Sprintf("00-%07d", 9100000+(team-1)*realPileupStarters+slot)
}

func realPileupExtraGSIS(n int) string {
	return fmt.Sprintf("00-%07d", 9500000+n)
}

func copyBenchFileTB(tb testing.TB, from, to string) {
	tb.Helper()
	srcRoot, err := os.OpenRoot(filepath.Dir(from))
	if err != nil {
		tb.Fatal(err)
	}
	defer func() { _ = srcRoot.Close() }()
	data, err := srcRoot.ReadFile(filepath.Base(from))
	if err != nil {
		tb.Fatal(err)
	}
	dstRoot, err := os.OpenRoot(filepath.Dir(to))
	if err != nil {
		tb.Fatal(err)
	}
	defer func() { _ = dstRoot.Close() }()
	if err := dstRoot.WriteFile(filepath.Base(to), data, 0o600); err != nil {
		tb.Fatal(err)
	}
}

func cachedRealPileupSeed(tb testing.TB) string {
	tb.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		tb.Fatal(err)
	}
	cacheRoot := filepath.Join(home, "logs", "TheWarRoom", "livebench-cache")
	if err := os.MkdirAll(cacheRoot, 0o700); err != nil {
		tb.Fatal(err)
	}
	name := fmt.Sprintf("pileup-real-v%d", SchemaVersion())
	dir := filepath.Join(cacheRoot, name)
	if _, err := os.Stat(filepath.Join(dir, "league.db")); err == nil {
		if _, err := os.Stat(filepath.Join(dir, "reference.db")); err == nil {
			return dir
		}
	}
	lockRoot, err := os.OpenRoot(cacheRoot)
	if err != nil {
		tb.Fatal(err)
	}
	defer func() { _ = lockRoot.Close() }()
	lock, err := lockRoot.OpenFile(name+".lock", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		tb.Fatalf("cache build lock %s.lock: %v", name, err)
	}
	if err := lock.Close(); err != nil {
		tb.Fatal(err)
	}
	defer func() { _ = lockRoot.Remove(name + ".lock") }()
	started := time.Now()
	partial := dir + ".partial"
	if err := os.RemoveAll(partial); err != nil {
		tb.Fatal(err)
	}
	if err := os.MkdirAll(partial, 0o700); err != nil {
		tb.Fatal(err)
	}
	buildRealPileupSeed(tb, filepath.Join(partial, "league.db"), filepath.Join(partial, "reference.db"))
	if err := os.RemoveAll(dir); err != nil {
		tb.Fatal(err)
	}
	if err := os.Rename(partial, dir); err != nil {
		tb.Fatal(err)
	}
	tb.Logf("built real pileup cache %s in %v", dir, time.Since(started))
	return dir
}

func seedBenchDirectoryTB(tb testing.TB, s *Store, players int) {
	tb.Helper()
	ctx := tb.Context()
	tx, err := s.pools.ReferencePools().BeginWrite(ctx)
	if err != nil {
		tb.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	const seedSQL = `
WITH RECURSIVE seq(n) AS (
	SELECT 1 UNION ALL SELECT n + 1 FROM seq WHERE n < ?
)
INSERT INTO canonical_player(id) SELECT printf('player.%032d', n) FROM seq;
WITH RECURSIVE seq(n) AS (
	SELECT 1 UNION ALL SELECT n + 1 FROM seq WHERE n < ?
)
INSERT INTO player_external_id(provider, value, player)
SELECT 'mfl', printf('%06d', 200000 + n), printf('player.%032d', n) FROM seq
UNION ALL
SELECT 'gsis', printf('00-%07d', 200000 + n), printf('player.%032d', n) FROM seq
UNION ALL
SELECT 'pfr', printf('Bench%05d', n), printf('player.%032d', n) FROM seq;`
	if _, err := tx.ExecContext(ctx, seedSQL, players, players); err != nil {
		tb.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		tb.Fatal(err)
	}
}

func buildRealPileupSeed(tb testing.TB, leagueOut, refOut string) {
	tb.Helper()
	ctx := tb.Context()
	tmp := tb.TempDir()
	reg, err := measures.Embedded()
	if err != nil {
		tb.Fatal(err)
	}
	refPools, err := db.Open(ctx, filepath.Join(tmp, "reference.db"), ReferenceSchemaVersion())
	if err != nil {
		tb.Fatal(err)
	}
	defer func() { _ = refPools.Close() }()
	if err := PrepareReferenceFile(ctx, refPools); err != nil {
		tb.Fatal(err)
	}
	refStore := New(refPools, reg)
	refStore.SetClock(t0)

	leaguePools, err := db.OpenWithReference(ctx, filepath.Join(tmp, "league.db"), LeagueSchemaVersion(), refPools)
	if err != nil {
		tb.Fatal(err)
	}
	defer func() { _ = leaguePools.Close() }()
	if err := CreateLeagueFile(ctx, leaguePools, LeagueFile{League: bracketLeague}); err != nil {
		tb.Fatal(err)
	}
	leagueStore := New(leaguePools, reg)
	now := t0()
	leagueStore.SetClock(func() time.Time { return now })
	if err := leagueStore.Initialize(ctx); err != nil {
		tb.Fatal(err)
	}
	leagueStore.SetSeasonScoreCache(true)

	exec := func(raw commissioner.RawCommand) commissioner.Receipt {
		r, err := leagueStore.ExecuteCommissioner(ctx, raw, "creator", nil)
		if err != nil {
			tb.Fatalf("%s: %v", raw.Command, err)
		}
		now = now.Add(time.Microsecond)
		return r
	}
	exec(commissioner.RawCommand{
		League: bracketLeague, Command: commissioner.Create,
		Args:   commissioner.RawArgs{Name: "Real Pileup Bench", Preset: commissioner.PresetLegacy, Source: commissioner.SourceMFLImport, Season: 2026, FranchiseCount: realPileupTeams},
		Reason: "Real-size pileup fixture", Effective: "now", Visibility: "league", Request: "create",
	})
	seed := &commissioner.RawNativeSnapshot{Season: 2026, RosterAt: now, DraftAt: now, FutureAt: now}
	for team := 1; team <= realPileupTeams; team++ {
		id := franchiseID(team)
		seed.Franchises = append(seed.Franchises, commissioner.NativeFranchise{
			ID: id, HeldID: fmt.Sprintf("%04d", team), Name: fmt.Sprintf("Team %02d", team),
			Abbreviation: fmt.Sprintf("T%02d", team), Division: "A",
		})
		seed.StandingsOrder = append(seed.StandingsOrder, id)
		for slot := range realPileupStarters {
			seed.Players = append(seed.Players, commissioner.NativePlayer{
				ID: realPileupPlayerID(team, slot), Franchise: id,
				Status: "ROSTER", Salary: 100000, ExpirationYear: 2028,
				ContractStatus: "UFA", ContractInfo: "Real pileup fixture",
			})
		}
	}
	exec(commissioner.RawCommand{
		League: bracketLeague, Command: commissioner.NativeSeed, Args: commissioner.RawArgs{Native: seed},
		Expected: 1, Request: "seed", Reason: "Real-size pileup fixture", Effective: "now", Visibility: "league",
	})
	exec(commissioner.RawCommand{
		League: bracketLeague, Command: commissioner.RulesSet,
		Args:     commissioner.RawArgs{Field: "schedule.regularWeeks", Value: json.RawMessage(fmt.Sprint(realPileupWeeks))},
		Expected: 2, Request: "weeks", Reason: "Choose the season length", Effective: "now", Visibility: "league",
	})
	exec(commissioner.RawCommand{
		League: bracketLeague, Command: commissioner.RulesSet,
		Args:     commissioner.RawArgs{Field: "lineup.invalidPenalty", Value: json.RawMessage(`"none"`)},
		Expected: 3, Request: "penalty", Reason: "Score fixture lineups as they are", Effective: "now", Visibility: "league",
	})
	exec(commissioner.RawCommand{
		League: bracketLeague, Command: commissioner.ScheduleGenerate,
		Args:     commissioner.RawArgs{Schedule: &commissioner.RawScheduleArgs{Weeks: realPileupWeeks}},
		Expected: 4, Request: "generate", Reason: "Real-size pileup schedule", Effective: "now", Visibility: "league",
	})
	exec(commissioner.RawCommand{
		League: bracketLeague, Command: commissioner.SchedulePublish,
		Args:     commissioner.RawArgs{Schedule: &commissioner.RawScheduleArgs{}},
		Expected: 5, Request: "publish", Reason: "Real-size pileup publish", Effective: "now", Visibility: "league",
	})

	leagueStore.SetLineupEnvironment(realPileupEnv(now))

	existingEvents, err := leagueStore.Events(ctx, bracketLeague, commissioner.Stream, 0)
	if err != nil {
		tb.Fatal(err)
	}
	records, err := commissionerRecords(existingEvents)
	if err != nil {
		tb.Fatal(err)
	}
	rev := int64(len(records))
	tx, err := leaguePools.Write().BeginTx(ctx, nil)
	if err != nil {
		tb.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	appendFast := func(raw commissioner.RawCommand) {
		prepared, canonical, err := preparedCommand(raw, "creator", true)
		if err != nil {
			tb.Fatal(err)
		}
		receipt, err := leagueStore.appendCommissioner(ctx, tx, appendRequest{
			deferRosterRestore: true,
			raw:                prepared, principal: "creator", role: "commissioner", canonical: canonical, at: now,
			records: records,
		})
		if err != nil {
			tb.Fatalf("append %s (%s): %v", raw.Command, raw.Request, err)
		}
		records = append(records, commissioner.Record{
			CommandVersion: commissioner.DurableCommandVersion,
			Command:        prepared, Principal: "creator", Role: "commissioner",
			Canonical: canonical, Receipt: receipt,
		})
		rev = receipt.Revision
		now = now.Add(time.Microsecond)
	}
	for week := 1; week <= realPileupWeeks; week++ {
		for team := 1; team <= realPileupTeams; team++ {
			starters := make([]string, realPileupStarters)
			for slot := range realPileupStarters {
				starters[slot] = realPileupPlayerID(team, slot)
			}
			for update := range realPileupLineupUpdates {
				appendFast(commissioner.RawCommand{
					League: bracketLeague, Command: commissioner.LineupCorrect,
					Effective: "now", Visibility: "league", Reason: "Seed realistic week lineup",
					Args:     commissioner.RawArgs{Lineup: &commissioner.RawLineupChange{Season: 2026, Franchise: franchiseID(team), Week: week, Starters: starters}},
					Expected: rev, Request: fmt.Sprintf("rp-lineup-%02d-%02d-%d", week, team, update),
				})
			}
		}
	}
	for rev < realPileupTargetEvents {
		appendFast(commissioner.RawCommand{
			League: bracketLeague, Command: commissioner.NotePost,
			Effective: "now", Visibility: "league", Reason: "Real-size pileup history",
			Args:     commissioner.RawArgs{Note: &commissioner.RawNote{Text: fmt.Sprintf("History note %d", rev)}},
			Expected: rev, Request: fmt.Sprintf("rp-note-%06d", rev),
		})
	}
	if err := saveRosterRestorePoint(ctx, tx, bracketLeague, records); err != nil {
		tb.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		tb.Fatal(err)
	}

	links := make([]PlayerIDLink, 0, realPileupTeams*realPileupStarters)
	for team := 1; team <= realPileupTeams; team++ {
		for slot := range realPileupStarters {
			links = append(links, PlayerIDLink{
				IDType: "gsis", IDValue: realPileupGSIS(team, slot), PlayerID: realPileupPlayerID(team, slot),
			})
		}
	}
	if _, err := refStore.LinkPlayerIDs(ctx, "dynastyprocess", links); err != nil {
		tb.Fatal(err)
	}
	putRealPileupSeasonWeeks(tb, refStore, realPileupWeeks, t0())
	seedBenchDirectoryTB(tb, refStore, benchDirectoryPlayers)

	if _, err := leaguePools.Write().ExecContext(ctx, `VACUUM INTO ?`, leagueOut); err != nil {
		tb.Fatal(err)
	}
	if _, err := refPools.Write().ExecContext(ctx, `VACUUM INTO ?`, refOut); err != nil {
		tb.Fatal(err)
	}
}

func realPileupEnv(base time.Time) *lineupEnvFake {
	env := &lineupEnvFake{
		facts: nativecheck.Facts{},
		locks: map[int]map[string]time.Time{},
		zone:  time.UTC,
	}
	futureKickoff := base.Add(24 * time.Hour)
	for week := 1; week <= realPileupWeeks; week++ {
		env.locks[week] = map[string]time.Time{"PIT": futureKickoff}
	}
	for team := 1; team <= realPileupTeams; team++ {
		for slot := range realPileupStarters {
			pid := realPileupPlayerID(team, slot)
			env.facts[pid] = nativecheck.PlayerFacts{
				Name:     fmt.Sprintf("Player %s", pid),
				Position: realPileupPosition(slot), Team: "PIT",
			}
		}
	}
	return env
}

func putRealPileupSeasonWeeks(tb testing.TB, s *Store, weeks int, at time.Time) {
	tb.Helper()
	body, err := os.ReadFile("../../fantasyscore/source/testdata/weeks.csv")
	if err != nil {
		tb.Fatal(err)
	}
	rows, err := csv.NewReader(bytes.NewReader(body)).ReadAll()
	if err != nil {
		tb.Fatal(err)
	}
	col := map[string]int{}
	for i, name := range rows[0] {
		col[name] = i
	}
	totalPlayers := realPileupTeams*realPileupStarters + realPileupExtraPlayers
	out := make([][]string, 1, 1+totalPlayers*weeks)
	out[0] = rows[0]
	for week := 1; week <= weeks; week++ {
		for team := 1; team <= realPileupTeams; team++ {
			for slot := range realPileupStarters {
				row := append([]string(nil), rows[1]...)
				row[col["player_id"]] = realPileupGSIS(team, slot)
				row[col["season"]] = "2026"
				row[col["week"]] = fmt.Sprint(week)
				row[col["game_id"]] = fmt.Sprintf("2026_%02d_PIT_NYJ", week)
				row[col["passing_yards"]] = fmt.Sprint(100 + 7*team + 5*slot + 3*week)
				out = append(out, row)
			}
		}
		for extra := 1; extra <= realPileupExtraPlayers; extra++ {
			row := append([]string(nil), rows[1]...)
			row[col["player_id"]] = realPileupExtraGSIS(extra)
			row[col["season"]] = "2026"
			row[col["week"]] = fmt.Sprint(week)
			row[col["game_id"]] = fmt.Sprintf("2026_%02d_PIT_NYJ", week)
			row[col["passing_yards"]] = fmt.Sprint(50 + extra%200 + week)
			out = append(out, row)
		}
	}
	var buf strings.Builder
	if err := csv.NewWriter(&buf).WriteAll(out); err != nil {
		tb.Fatal(err)
	}
	feed, ok := s.reg.Feed("stats_player_week")
	if !ok {
		tb.Fatal("missing weekly feed")
	}
	if err := s.Record(tb.Context(), archiveFetch(feed.URLFor(2026), buf.String(), at)); err != nil {
		tb.Fatal(err)
	}
}

func buildRealPileupOverlay(tb testing.TB) *LiveOverlay {
	tb.Helper()
	overlay := &LiveOverlay{}
	for week := 1; week <= realPileupWeeks; week++ {
		lines := make(map[string]source.PlayerWeek, realPileupTeams*realPileupStarters)
		for team := 1; team <= realPileupTeams; team++ {
			for slot := range realPileupStarters {
				pid := realPileupPlayerID(team, slot)
				lines[pid] = source.PlayerWeek{
					Season: 2026, Week: week, Position: string(realPileupPosition(slot)),
					Line: fantasyscore.StatLine{
						Quantities: map[leaguerules.StatID]leaguerules.Decimal{
							"passing_yards": leaguerules.Decimal((100 + 7*team + 5*slot + 3*week) * 10000),
						},
					},
				}
			}
		}
		gen := LiveGeneration{
			ID:        fmt.Sprintf("real-pileup-w%02d", week),
			Season:    2026,
			Week:      week,
			At:        t0(),
			Authority: source.ESPNLive,
			Missing:   livestats.Pending(),
			Lines:     lines,
		}
		var err error
		if week < realPileupWeeks {
			err = overlay.PublishClosed(gen)
		} else {
			err = overlay.Publish(gen)
		}
		if err != nil {
			tb.Fatal(err)
		}
	}
	return overlay
}

func openRealPileupCopy(tb testing.TB, seedDir string) (*bracketFixture, *LiveOverlay, realPileupCounts) {
	tb.Helper()
	ctx := tb.Context()
	work := tb.TempDir()
	refPath := filepath.Join(work, "reference.db")
	leaguePath := filepath.Join(work, "league.db")
	copyBenchFileTB(tb, filepath.Join(seedDir, "reference.db"), refPath)
	copyBenchFileTB(tb, filepath.Join(seedDir, "league.db"), leaguePath)
	reg, err := measures.Embedded()
	if err != nil {
		tb.Fatal(err)
	}
	refPools, err := db.Open(ctx, refPath, ReferenceSchemaVersion())
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = refPools.Close() })
	leaguePools, err := db.OpenWithReference(ctx, leaguePath, LeagueSchemaVersion(), refPools)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = leaguePools.Close() })
	leaguePools.Read().SetMaxOpenConns(pileupLeagueReadC)
	leaguePools.Read().SetMaxIdleConns(pileupLeagueReadC)
	s := New(leaguePools, reg)
	s.SetClock(t0)
	if err := s.Initialize(ctx); err != nil {
		tb.Fatal(err)
	}
	s.SetSeasonScoreCache(true)
	s.SetLineupEnvironment(realPileupEnv(t0()))
	overlay := buildRealPileupOverlay(tb)
	s.SetLiveOverlay(overlay)
	var counts realPileupCounts
	if err := leaguePools.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM league_event WHERE league=? AND stream=?`, bracketLeague, commissioner.Stream).Scan(&counts.events); err != nil {
		tb.Fatal(err)
	}
	if err := leaguePools.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM league_event WHERE league=? AND stream=? AND kind=?`, bracketLeague, commissioner.Stream, commissioner.LineupCorrect).Scan(&counts.lineupEvents); err != nil {
		tb.Fatal(err)
	}
	counts.statRows = (realPileupTeams*realPileupStarters + realPileupExtraPlayers) * realPileupWeeks
	return &bracketFixture{s: s, pools: leaguePools}, overlay, counts
}

func realPileupLineupEditorOp(ctx context.Context, t *testing.T, s *Store, req string, doWrite bool) (readDur, writeDur time.Duration) {
	t.Helper()
	t0 := time.Now()
	records, err := s.nativeRecords(ctx, bracketLeague)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := commissioner.LedgerWeekLineup(records, franchiseID(1), 2026, 1); err != nil {
		t.Fatal(err)
	}
	readDur = time.Since(t0)
	if !doWrite {
		return readDur, 0
	}
	starters := make([]string, realPileupStarters)
	for slot := range realPileupStarters {
		starters[slot] = realPileupPlayerID(1, slot)
	}
	raw := commissioner.RawCommand{
		League: bracketLeague, Command: commissioner.LineupCorrect,
		Effective: "now", Visibility: "league", Reason: "Real pileup editor write probe",
		Args:     commissioner.RawArgs{Lineup: &commissioner.RawLineupChange{Season: 2026, Franchise: franchiseID(1), Week: 1, Starters: starters}},
		Expected: revision(t, s), Request: req, //nolint:contextcheck // test helper reads t.Context() internally.
	}
	tw := time.Now()
	if _, err := s.ExecuteCommissioner(t.Context(), raw, "creator", nil); err != nil { //nolint:contextcheck // write uses t.Context(), not read ctx.
		t.Fatal(err)
	}
	writeDur = time.Since(tw)
	return readDur, writeDur
}

func logPileupRatio(t *testing.T, label string, base, got pileupStats) {
	t.Helper()
	if base.total > 0 {
		t.Logf("%-28s ratio=%.2fx (total=%v vs 1w=%v)", label, float64(got.total)/float64(base.total), got.total, base.total)
	}
}

// TestResultsReadRealSizePileup reproduces a real-size 32-team league pile-up: 21 starters/team (672
// starters/week), ~7,500 ledger events, ~18,000 weekly stat rows, 55k-player directory, 4 league
// readers, and 11 published weeks, measuring both LiveOverlay ON and LiveOverlay OFF.
// Opt-in: TWR_BENCH=1. Set TWR_PROFILE_DIR and TWR_PROFILE_SUFFIX to capture pprof profiles.
func TestResultsReadRealSizePileup(t *testing.T) {
	if os.Getenv("TWR_BENCH") == "" {
		t.Skip("set TWR_BENCH=1 to measure")
	}
	seedDir := cachedRealPileupSeed(t)
	f, _, counts := openRealPileupCopy(t, seedDir)
	hosted := commissioner.WithCredentialAdmission(t.Context(), nil)
	first := readResults(t, f)
	t.Logf("events=%d lineupEvents=%d statRows=%d starters=%d teams=%d weeks=%d",
		counts.events, counts.lineupEvents, counts.statRows, realPileupTeams*realPileupStarters, realPileupTeams, realPileupWeeks)
	t.Logf("GOMAXPROCS=%d leagueReaders=%d", runtime.GOMAXPROCS(0), pileupLeagueReadC)

	runCase := func(fixture *bracketFixture, label string, weeks []int, cold bool, writeID string) pileupStats {
		if cold {
			changeScore(t, fixture, first.Games[0].Home, writeID) //nolint:contextcheck // test helper uses t.Context() internally.
		}
		st := measureDistinctWeeks(hosted, t, fixture.s, weeks)
		t.Logf("%-28s min=%v median=%v max=%v total=%v over5s=%d/%d",
			label, st.min, st.median, st.max, st.total, st.overCap, len(weeks))
		return st
	}

	// Overlay ON suite.
	on1w := runCase(f, "overlay 1w cold", []int{1}, true, "rp-on-1w-cold")
	runCase(f, "overlay 1w warm", []int{1}, false, "")
	baseRead, baseWrite := realPileupLineupEditorOp(hosted, t, f.s, "rp-lineup-base", true)
	t.Logf("%-28s read=%v write=%v", "lineup editor alone", baseRead, baseWrite)

	profDir := os.Getenv("TWR_PROFILE_DIR")
	suffix := os.Getenv("TWR_PROFILE_SUFFIX")
	if suffix == "" {
		suffix = fmt.Sprintf("real-g%d", runtime.GOMAXPROCS(0))
	}
	stopProf := startBurstProfiles(t, profDir, suffix)
	on5w := runCase(f, "overlay 5w cold", []int{1, 2, 3, 4, 5}, true, "rp-on-5w-cold")
	runCase(f, "overlay 5w warm", []int{1, 2, 3, 4, 5}, false, "")
	allWeeks := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}
	on11w := runCase(f, "overlay 11w cold", allWeeks, true, "rp-on-11w-cold")
	runCase(f, "overlay 11w warm", allWeeks, false, "")
	stopProf()
	logPileupRatio(t, "ratio overlay 5w/1w", on1w, on5w)
	logPileupRatio(t, "ratio overlay 11w/1w", on1w, on11w)

	changeScore(t, f, first.Games[0].Home, "rp-on-5w-editor")
	var concRead, concWrite time.Duration
	var wg sync.WaitGroup
	wg.Go(func() {
		concRead, concWrite = realPileupLineupEditorOp(hosted, t, f.s, "rp-lineup-conc", true)
	})
	stConc := measureDistinctWeeks(hosted, t, f.s, []int{1, 2, 3, 4, 5})
	wg.Wait()
	t.Logf("%-28s min=%v median=%v max=%v total=%v over5s=%d/5",
		"overlay 5w cold + editor", stConc.min, stConc.median, stConc.max, stConc.total, stConc.overCap)
	t.Logf("%-28s read=%v write=%v (vs alone read=%v write=%v)",
		"lineup editor concurrent", concRead, concWrite, baseRead, baseWrite)

	schedule, err := commissioner.ScheduleReading(bracketLeague, mustRecords(t, f.s))
	if err != nil {
		t.Fatal(err)
	}
	teams := make([]commissioner.RecordedTeamResult, 0, realPileupTeams*10)
	for week := 1; week <= 10; week++ {
		for team := 1; team <= realPileupTeams; team++ {
			result := "W"
			if team%2 == 0 {
				result = "L"
			}
			teams = append(teams, commissioner.RecordedTeamResult{
				Franchise: franchiseID(team), Week: week, Points: leaguerules.Decimal(1000000 + team*1000 + week*100), Result: result,
			})
		}
	}
	held := &commissioner.RawRecordedResults{Season: 2026, CutoverWeek: 11, Teams: teams}
	runScoreCommand(t, f.s, commissioner.RawCommand{
		League: bracketLeague, Command: commissioner.ScheduleGenerate,
		Args:     commissioner.RawArgs{Schedule: &commissioner.RawScheduleArgs{Weeks: realPileupWeeks, Fixtures: schedule.Weeks, Recorded: held}},
		Expected: revision(t, f.s), Request: "rp-recorded-generate",
		Effective: "now", Visibility: "league",
	}, "creator")
	runScoreCommand(t, f.s, commissioner.RawCommand{
		League: bracketLeague, Command: commissioner.SchedulePublish,
		Args:     commissioner.RawArgs{Schedule: &commissioner.RawScheduleArgs{}},
		Expected: revision(t, f.s), Request: "rp-recorded-publish",
		Effective: "now", Visibility: "league",
	}, "creator")
	runCase(f, "5w cold (recorded)", []int{1, 2, 3, 4, 5}, true, "rp-on-5w-rec-cold")
	runCase(f, "11w cold (recorded)", allWeeks, true, "rp-on-11w-rec-cold")

	// Overlay OFF suite on a clean temp copy.
	fOff, _, _ := openRealPileupCopy(t, seedDir)
	fOff.s.SetLiveOverlay(nil)
	off1w := runCase(fOff, "no-overlay 1w cold", []int{1}, true, "rp-off-1w-cold")
	off5w := runCase(fOff, "no-overlay 5w cold", []int{1, 2, 3, 4, 5}, true, "rp-off-5w-cold")
	off11w := runCase(fOff, "no-overlay 11w cold", allWeeks, true, "rp-off-11w-cold")
	logPileupRatio(t, "ratio no-overlay 5w/1w", off1w, off5w)
	logPileupRatio(t, "ratio no-overlay 11w/1w", off1w, off11w)
}

func resetColdBenchStore(s *Store) {
	s.SetSeasonScoreCache(true)
	s.results = readingMemo[commissioner.NativeResults]{}
}

func runResultsPileupBench(hosted context.Context, b *testing.B, s *Store, weeks []int) {
	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		resetColdBenchStore(s)
		b.StartTimer()
		errs := make([]error, len(weeks))
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i, w := range weeks {
			wg.Go(func() {
				<-start
				out, err := s.NativeResults(hosted, bracketLeague, 2026, w)
				if err == nil {
					_, err = encodeLikeWorkflow(out)
				}
				errs[i] = err
			})
		}
		close(start)
		wg.Wait()
		for i, w := range weeks {
			if err := errs[i]; err != nil {
				b.Fatalf("week %d: %v", w, err)
			}
		}
	}
}

// BenchmarkLiveResultsReadPileup measures cold distinct-week NativeResults bursts on the cached
// real-size pile-up fixture with zero ledger drift across -count runs.
func BenchmarkLiveResultsReadPileup(b *testing.B) {
	seedDir := cachedRealPileupSeed(b)
	b.Run("Overlay1wCold", func(b *testing.B) {
		f, _, _ := openRealPileupCopy(b, seedDir)
		runResultsPileupBench(commissioner.WithCredentialAdmission(b.Context(), nil), b, f.s, []int{1})
	})
	b.Run("Overlay5wCold", func(b *testing.B) {
		f, _, _ := openRealPileupCopy(b, seedDir)
		runResultsPileupBench(commissioner.WithCredentialAdmission(b.Context(), nil), b, f.s, []int{1, 2, 3, 4, 5})
	})
	b.Run("NoOverlay5wCold", func(b *testing.B) {
		f, _, _ := openRealPileupCopy(b, seedDir)
		f.s.SetLiveOverlay(nil)
		runResultsPileupBench(commissioner.WithCredentialAdmission(b.Context(), nil), b, f.s, []int{1, 2, 3, 4, 5})
	})
}
