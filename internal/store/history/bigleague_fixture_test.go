//go:build leaguebench

package history

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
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

const (
	bigLeagueID       = "native.bigleague"
	bigLeagueStarters = 20
)

// TestMain creates a temporary directory shared by benchmark calibration/count runs.
// When BENCH_LEAGUE_SCRATCH is unset, it falls back to the OS temp directory so
// `go test -tags leaguebench ./internal/store/history` works without extra env setup.
func TestMain(m *testing.M) {
	scratch := os.Getenv("BENCH_LEAGUE_SCRATCH")
	dir, err := os.MkdirTemp(scratch, "bigleague-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.Setenv("BENCH_LEAGUE_BINARY_DIR", dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	root, err := os.OpenRoot(filepath.Dir(dir))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	if err := root.RemoveAll(filepath.Base(dir)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		code = 1
	}
	if err := root.Close(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		code = 1
	}
	os.Exit(code)
}

type leagueVolume struct {
	year, transactions, trades, addRows, ir, taxi, loads, lifecycle, picks int
	adds, drops, assets                                                    int
	proposals, accepts, rejects, revokes, expired                          int
}

func legacyVolumes() []leagueVolume {
	return []leagueVolume{
		{2013, 1483, 5, 1451, 24, 0, 0, 0, 1696, 1522, 574, 14, 0, 0, 0, 0, 0},
		{2014, 1059, 88, 904, 39, 0, 8, 0, 170, 908, 910, 306, 0, 0, 0, 0, 0},
		{2015, 1192, 209, 949, 34, 0, 0, 0, 170, 817, 686, 649, 0, 0, 0, 0, 0},
		{2016, 1177, 204, 891, 36, 0, 4, 42, 170, 698, 616, 583, 22, 16, 4, 0, 0},
		{2017, 1461, 255, 997, 34, 0, 140, 35, 176, 422, 593, 656, 19, 10, 3, 3, 0},
		{2018, 1145, 151, 864, 26, 0, 84, 20, 200, 374, 521, 658, 11, 2, 3, 4, 0},
		{2019, 1240, 137, 943, 77, 0, 67, 16, 164, 574, 413, 591, 8, 2, 3, 3, 0},
		{2020, 1303, 226, 842, 90, 0, 115, 30, 178, 559, 341, 922, 15, 4, 3, 8, 0},
		{2021, 1276, 206, 633, 109, 94, 160, 74, 166, 374, 334, 973, 37, 13, 12, 9, 3},
		{2022, 1483, 222, 735, 107, 136, 174, 109, 163, 468, 333, 980, 53, 16, 20, 18, 2},
		{2023, 1680, 316, 703, 87, 133, 212, 229, 163, 419, 300, 1323, 112, 43, 41, 30, 3},
		{2024, 1534, 258, 683, 91, 105, 157, 240, 162, 394, 346, 1101, 120, 30, 44, 46, 0},
		{2025, 1378, 248, 535, 117, 115, 261, 102, 160, 316, 240, 1107, 51, 10, 15, 26, 0},
		{2026, 809, 109, 458, 45, 42, 112, 43, 160, 287, 224, 453, 22, 4, 8, 9, 0},
	}
}

// thickVolumes is the seed-only startup followed by the three busiest real seasons,
// 2022-2024 (4,697 transactions).
func thickVolumes() []leagueVolume {
	legacy := legacyVolumes()
	out := []leagueVolume{{year: 2021, picks: legacy[0].picks}}
	return append(out, legacy[9:12]...)
}

// thinVolumes is the quick smoke tier used when iterating on benchmark wiring.
func thinVolumes() []leagueVolume {
	return []leagueVolume{
		{year: 2021},
		{year: 2022, picks: 2, adds: 2, drops: 2, trades: 1, assets: 1, proposals: 1, accepts: 1},
		{year: 2023, picks: 2, adds: 2, drops: 2, trades: 1, assets: 1, proposals: 1, rejects: 1},
		{year: 2024, picks: 2, adds: 2, drops: 2, trades: 1, assets: 1, proposals: 1, revokes: 1},
	}
}

func volumesForTier(t testing.TB, tier string) []leagueVolume {
	t.Helper()
	switch tier {
	case "thick3":
		return thickVolumes()
	case "thin3":
		return thinVolumes()
	default:
		t.Fatalf("unknown bigleague tier %q", tier)
		return nil
	}
}

func TestBigLeagueVolumeModel(t *testing.T) {
	got := thickVolumes()
	if len(got) != 4 || got[0].picks != 1696 || got[0].adds != 0 || got[0].year != 2021 || got[3].year != 2024 {
		t.Fatal("thick tier must be one seed-only startup and three seasons")
	}
	var transactions int
	for _, v := range got {
		transactions += v.transactions
	}
	if transactions != 1483+1680+1534 {
		t.Fatalf("thick tier transactions=%d, want the 2022-2024 total", transactions)
	}
}

type bigLeagueBuilder struct {
	t         testing.TB
	s         *Store
	now       time.Time
	firstYear int
	revision  int64
	nextID    int
	facts     nativecheck.Facts
	players   []leagueOwner
	offered   []commissioner.TradeAsset
}

type leagueOwner struct{ ID, Franchise string }

func bigTeam(n int) string  { return fmt.Sprintf("franchise.%02d", n%32+1) }
func bigOwner(n int) string { return fmt.Sprintf("owner.%02d", n%32+1) }

func openBigLeague(t testing.TB, path string) (*Store, *db.Pools) {
	t.Helper()
	reg, err := measures.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	p, err := db.Open(context.Background(), path, SchemaVersion())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	})
	s := New(p, reg)
	if err := s.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s, p
}

func (g *bigLeagueBuilder) command(who, command string, args commissioner.RawArgs, private bool) commissioner.Receipt {
	g.t.Helper()
	visibility := "league"
	if private {
		visibility = "private"
	}
	raw := commissioner.RawCommand{
		League: bigLeagueID, Command: command, Args: args,
		Expected: g.revision, Request: fmt.Sprintf("generated.%08d", g.revision),
		Reason: "Deterministic growth fixture", Effective: "now", Visibility: visibility,
	}
	got, err := g.s.ExecuteCommissionerWithFacts(context.Background(), raw, who, nil, g.facts, time.UTC)
	if err != nil {
		g.t.Fatalf("year %d revision %d %s: %v", g.now.Year(), g.revision, command, err)
	}
	if command == commissioner.Create {
		recs, err := g.s.nativeRecords(context.Background(), bigLeagueID)
		if err != nil {
			g.t.Fatalf("read revision after create: %v", err)
		}
		g.revision = int64(len(recs))
	} else {
		g.revision = got.Revision
	}
	g.now = g.now.Add(time.Microsecond)
	return got
}

func (g *bigLeagueBuilder) set(field, value string) {
	g.command("creator", commissioner.RulesSet, commissioner.RawArgs{Field: field, Value: json.RawMessage(value)}, false)
}

func (g *bigLeagueBuilder) player(year int) string {
	g.nextID++
	id := fmt.Sprintf("%08d", g.nextID)
	g.facts[id] = nativecheck.PlayerFacts{
		Name: "Generated " + id, Position: leaguerules.LB,
		DraftYear: year, DraftYearHeld: true, DesignationHeld: true, CareerGamesHeld: true,
	}
	return id
}

func (g *bigLeagueBuilder) assets() *commissioner.RawNativeSnapshot {
	g.t.Helper()
	got, err := g.s.NativeAssets(context.Background(), bigLeagueID)
	if err != nil {
		g.t.Fatal(err)
	}
	if got.Snapshot == nil {
		g.t.Fatal("generated league has no assets")
	}
	return got.Snapshot
}

func (g *bigLeagueBuilder) start(firstYear, lastYear int) {
	g.command("creator", commissioner.Create, commissioner.RawArgs{
		Name: "Big league", Preset: commissioner.PresetLegacy, Source: commissioner.SourceMFLImport,
		Season: firstYear, FranchiseCount: 32,
	}, false)
	seed := &commissioner.RawNativeSnapshot{Season: firstYear, RosterAt: g.now, DraftAt: g.now, FutureAt: g.now}
	for n := range 32 {
		team := bigTeam(n)
		seed.Franchises = append(seed.Franchises, commissioner.NativeFranchise{
			ID: team, HeldID: fmt.Sprintf("%04d", n+1),
			Name: fmt.Sprintf("Team %02d", n+1), Abbreviation: fmt.Sprintf("T%02d", n+1), Division: "Generated",
		})
		seed.StandingsOrder = append(seed.StandingsOrder, team)
	}
	for n := range 1696 {
		id := g.player(firstYear - 1)
		seed.Players = append(seed.Players, commissioner.NativePlayer{
			ID: id, Name: g.facts[id].Name,
			Franchise: bigTeam(n), Status: domain.RosterActive, Salary: 100000000,
			ExpirationYear: lastYear + 1, ContractStatus: domain.CStatusUFA, AcquiredVia: "held",
		})
	}
	for year := firstYear + 1; year <= lastYear+2; year++ {
		for round := 1; round <= 5; round++ {
			for n := range 32 {
				seed.Picks = append(seed.Picks, commissioner.NativePick{Season: year, Round: round, Original: bigTeam(n), Owner: bigTeam(n)})
			}
		}
	}
	for _, p := range seed.Players {
		g.players = append(g.players, leagueOwner{p.ID, p.Franchise})
	}
	g.command("creator", commissioner.NativeSeed, commissioner.RawArgs{Native: seed}, false)
	g.set("roster.limits", `{"min":0,"max":10000}`)
	g.set("cap.amount", `100000000000000`)
	g.set("calendar.timezone", `"UTC"`)
	g.set("calendar.boundary", `"start_of_day"`)
	g.set("calendar.windows", `{"native":{"start":{"month":1,"day":1},"opens":["cut","waiver_claim","ufa_bid","trade"]}}`)
	g.set("calendar.tradeDeadline", fmt.Sprintf(`"%d-12-31T00:00:00Z"`, firstYear))
	g.set("trades.review", `"commissioner"`)
	g.set("draft.laterPattern", `"linear"`)
	g.set("draft.maximumPicks", `100`)
	for n := range 32 {
		g.command("creator", "commish.seat.replace", commissioner.RawArgs{People: &commissioner.RawPeople{
			Franchise: bigTeam(n), Principal: bigOwner(n),
		}}, false)
	}
}

func (g *bigLeagueBuilder) moves(v leagueVolume) {
	players := slices.Clone(g.players)
	if len(players) < v.drops {
		g.t.Fatal("not enough players for measured drops")
	}
	waivers := min(v.adds/2, v.drops)
	windows := make([]string, v.drops)
	for n := range v.drops {
		p := players[n]
		who := ""
		for team := range 32 {
			if p.Franchise == bigTeam(team) {
				who = bigOwner(team)
			}
		}
		r := g.command(who, commissioner.RosterCut, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{
			Player: p.ID, Franchise: p.Franchise,
		}}, false)
		windows[n] = r.Entry
		g.players = slices.DeleteFunc(g.players, func(p leagueOwner) bool { return p.ID == players[n].ID })
	}
	order := make([]string, 32)
	for n := range 32 {
		order[n] = bigTeam(n)
	}
	g.command("creator", commissioner.WaiverOrderSet, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Order: order}}, false)
	for n := range waivers {
		team := (n + 1) % 32
		if players[n].Franchise == bigTeam(team) {
			team = (team + 1) % 32
		}
		g.command(bigOwner(team), commissioner.WaiverClaim, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{
			Window: windows[n], Franchise: bigTeam(team),
		}}, true)
	}
	bids := make([]string, v.adds-waivers)
	for n := range bids {
		id := g.player(v.year - 3)
		bids[n] = id
		g.command(bigOwner(n), commissioner.BidPlace, commissioner.RawArgs{Bid: &commissioner.RawBidArgs{
			Player: id, Franchise: bigTeam(n), Salary: 100000000, Years: 1,
		}}, true)
	}
	g.now = g.now.Add(25 * time.Hour)
	for n, window := range windows {
		g.command("creator", commissioner.WaiverProcess, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window}}, false)
		if n < waivers {
			team := (n + 1) % 32
			if players[n].Franchise == bigTeam(team) {
				team = (team + 1) % 32
			}
			g.players = append(g.players, leagueOwner{players[n].ID, bigTeam(team)})
		}
	}
	for n, player := range bids {
		g.command("creator", commissioner.BidsProcess, commissioner.RawArgs{Bid: &commissioner.RawBidArgs{Player: player}}, false)
		g.players = append(g.players, leagueOwner{player, bigTeam(n)})
	}
}

func (g *bigLeagueBuilder) offer(count int) (commissioner.Receipt, string, string) {
	players := g.players
	if len(players) < count {
		g.t.Fatal("not enough trade assets")
	}
	from := players[0].Franchise
	to, proposer, receiver := bigTeam(0), "", bigOwner(0)
	if from == to {
		to, receiver = bigTeam(1), bigOwner(1)
	}
	for n := range 32 {
		if from == bigTeam(n) {
			proposer = bigOwner(n)
		}
	}
	assets := make([]commissioner.TradeAsset, 0, count)
	for _, p := range players {
		if p.Franchise != from {
			continue
		}
		assets = append(assets, commissioner.TradeAsset{From: from, To: to, Player: p.ID})
		if len(assets) == count {
			break
		}
	}
	if len(assets) != count {
		g.t.Fatal("not enough assets held by trade proposer")
	}
	g.offered = assets
	r := g.command(proposer, commissioner.TradeOffer, commissioner.RawArgs{Trade: &commissioner.RawTradeArgs{
		Franchise: from, Parties: []string{from, to}, Assets: assets,
	}}, false)
	return r, to, receiver
}

func (g *bigLeagueBuilder) trades(v leagueVolume) {
	for n := range v.trades {
		count := v.assets / v.trades
		if n < v.assets%v.trades {
			count++
		}
		r, to, receiver := g.offer(count)
		g.command(receiver, commissioner.TradeAccept, commissioner.RawArgs{Trade: &commissioner.RawTradeArgs{ID: r.Entry, Franchise: to}}, false)
		g.command("creator", commissioner.TradeReview, commissioner.RawArgs{Trade: &commissioner.RawTradeArgs{ID: r.Entry, Decision: "approve"}}, false)
		for i := range g.players {
			for _, a := range g.offered {
				if g.players[i].ID == a.Player {
					g.players[i].Franchise = a.To
				}
			}
		}
	}
	responses := v.accepts + v.rejects + v.revokes + v.expired
	for n := range max(v.proposals, responses) {
		r, to, receiver := g.offer(1)
		switch {
		case n < v.accepts:
			g.command(receiver, commissioner.TradeAccept, commissioner.RawArgs{Trade: &commissioner.RawTradeArgs{ID: r.Entry, Franchise: to}}, false)
		case n < v.accepts+v.rejects:
			g.command(receiver, commissioner.TradeDecline, commissioner.RawArgs{Trade: &commissioner.RawTradeArgs{ID: r.Entry, Franchise: to}}, false)
		case n < v.accepts+v.rejects+v.revokes:
			from, who := g.players[0].Franchise, ""
			for team := range 32 {
				if from == bigTeam(team) {
					who = bigOwner(team)
				}
			}
			g.command(who, commissioner.TradeWithdraw, commissioner.RawArgs{Trade: &commissioner.RawTradeArgs{ID: r.Entry, Franchise: from}}, false)
		}
	}
	g.now = g.now.Add(8 * 24 * time.Hour)
}

func (g *bigLeagueBuilder) draft(v leagueVolume) {
	if v.year == g.firstYear || v.picks == 0 {
		return
	}
	order := make([]string, 32)
	for n := range 32 {
		order[n] = bigTeam(n)
	}
	g.command("creator", commissioner.DraftOrderSet, commissioner.RawArgs{Draft: &commissioner.RawDraftArgs{Season: v.year, Order: order}}, false)
	g.command("creator", commissioner.DraftStart, commissioner.RawArgs{Draft: &commissioner.RawDraftArgs{Season: v.year, At: g.now.Add(time.Second)}}, false)
	g.now = g.now.Add(2 * time.Second)
	for n := range v.picks {
		id := g.player(v.year)
		command := commissioner.DraftAssign
		act := &commissioner.RawDraftAct{Round: n/32 + 1, Original: bigTeam(n)}
		if n >= 160 {
			command, act.Round, act.Original, act.Franchise = commissioner.DraftInsert, 5, bigTeam(31), bigTeam(n)
		}
		act.Player = id
		g.command("creator", command, commissioner.RawArgs{Draft: &commissioner.RawDraftArgs{Season: v.year, Act: act}}, false)
		g.players = append(g.players, leagueOwner{id, bigTeam(n)})
	}
	g.command("creator", commissioner.DraftArchive, commissioner.RawArgs{Draft: &commissioner.RawDraftArgs{Season: v.year}}, false)
}

type bigLeagueEnvironment struct{}

func (bigLeagueEnvironment) BidEnvironment(context.Context, string, time.Time) (market.BidEnvironment, error) {
	return market.BidEnvironment{Season: nativecheck.BidSeason{Week: 1, WeekKnown: true}}, nil
}

func generateBigLeague(t testing.TB, s *Store, volumes []leagueVolume) {
	t.Helper()
	g := &bigLeagueBuilder{
		t: t, s: s, now: time.Date(volumes[0].year, 4, 1, 12, 0, 0, 0, time.UTC),
		facts: nativecheck.Facts{}, nextID: 10000000, firstYear: volumes[0].year,
	}
	s.SetClock(func() time.Time { return g.now })
	s.SetBidEnvironment(bigLeagueEnvironment{})
	started := time.Now()
	g.start(volumes[0].year, volumes[len(volumes)-1].year)
	for i, v := range volumes {
		if i != 0 {
			g.now = time.Date(v.year, 4, 1, 12, 0, 0, 0, time.UTC)
			g.command("creator", commissioner.SeasonRollover, commissioner.RawArgs{Rollover: &commissioner.RawRolloverArgs{To: v.year}}, false)
		}
		g.draft(v)
		g.moves(v)
		g.trades(v)
		fmt.Printf("BUILD season=%d cumulative-seconds=%.3f revision=%d\n", v.year, time.Since(started).Seconds(), g.revision)
	}
	got := g.assets()
	actual := make([]leagueOwner, 0, len(got.Players))
	for _, p := range got.Players {
		actual = append(actual, leagueOwner{p.ID, p.Franchise})
	}
	if !slices.Equal(g.players, actual) {
		t.Fatal("in-memory roster ownership/order differs from ledger")
	}
	if got.Season != volumes[len(volumes)-1].year || len(got.Franchises) != 32 {
		t.Fatal("generated league lost its season or franchises")
	}
}

type bigLeagueLineups map[string][]commissioner.Starter

func (l bigLeagueLineups) WeekLineup(_ context.Context, _ []commissioner.Record, _, franchise string, _, _ int) (commissioner.WeekLineup, error) {
	return commissioner.WeekLineup{Set: true, Starters: l[franchise]}, nil
}

func installBigLeagueLineups(t testing.TB, s *Store) bigLeagueLineups {
	t.Helper()
	assets, err := s.NativeAssets(context.Background(), bigLeagueID)
	if err != nil {
		t.Fatal(err)
	}
	lineups := bigLeagueLineups{}
	for _, p := range assets.Snapshot.Players {
		if len(lineups[p.Franchise]) < bigLeagueStarters {
			lineups[p.Franchise] = append(lineups[p.Franchise], commissioner.Starter{Player: p.ID, Name: p.Name})
		}
	}
	for n := range 32 {
		if len(lineups[bigTeam(n)]) != bigLeagueStarters {
			t.Fatal("not enough starters on every roster")
		}
	}
	s.SetNativeLineups(lineups)
	return lineups
}

func setupBigLeagueScoring(t testing.TB, s *Store, season int) {
	t.Helper()
	records, err := s.nativeRecords(context.Background(), bigLeagueID)
	if err != nil {
		t.Fatal(err)
	}
	g := &bigLeagueBuilder{
		t: t, s: s, revision: int64(len(records)),
		now: time.Date(season, 5, 1, 12, 0, 0, 0, time.UTC), facts: nativecheck.Facts{},
	}
	s.SetClock(func() time.Time { return g.now })
	g.command("creator", commissioner.ScheduleGenerate, commissioner.RawArgs{Schedule: &commissioner.RawScheduleArgs{Weeks: 1}}, false)
	g.command("creator", commissioner.SchedulePublish, commissioner.RawArgs{Schedule: &commissioner.RawScheduleArgs{}}, false)
	lineups := installBigLeagueLineups(t, s)
	links := make([]PlayerIDLink, 0, 32*bigLeagueStarters)
	for n := range 32 {
		for j, p := range lineups[bigTeam(n)] {
			links = append(links, PlayerIDLink{IDType: "gsis", IDValue: fmt.Sprintf("00-%07d", n*bigLeagueStarters+j+1), PlayerID: p.Player})
		}
	}
	if _, err := s.LinkPlayerIDs(context.Background(), "dynastyprocess", links); err != nil {
		t.Fatal(err)
	}
	fetches, copies := 24, 9
	feed, ok := s.reg.Feed("stats_player_week")
	if !ok {
		t.Fatal("weekly feed missing")
	}
	for n := range fetches {
		body := bigLeagueStatsCSV(t, season, n%copies)
		f := archiveFetch(feed.URLFor(season), body, g.now.Add(time.Duration(n)*time.Second))
		if err := s.Record(context.Background(), f); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("SYNTHETIC D2 starters=%d fetches=%d distinct=%d rows-per-body=%d", 32*bigLeagueStarters, fetches, copies, 32*bigLeagueStarters*2)
}

func bigLeagueStatsCSV(t testing.TB, season, version int) string {
	t.Helper()
	body, err := os.ReadFile("../../fantasyscore/source/testdata/weeks.csv")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(bytes.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	header := rows[0]
	columns := map[string]int{}
	for i, name := range header {
		columns[name] = i
	}
	var template []string
	for _, row := range rows[1:] {
		if row[columns["position"]] == "LB" {
			template = row
			break
		}
	}
	if template == nil {
		t.Fatal("LB statistics template missing")
	}
	var out bytes.Buffer
	w := csv.NewWriter(&out)
	if err := w.Write(header); err != nil {
		t.Fatal(err)
	}
	for player := 1; player <= 32*bigLeagueStarters; player++ {
		for week := 1; week <= 2; week++ {
			row := append([]string(nil), template...)
			row[columns["player_id"]] = fmt.Sprintf("00-%07d", player)
			row[columns["season"]], row[columns["week"]] = strconv.Itoa(season), strconv.Itoa(week)
			row[columns["def_tackles_solo"]] = strconv.Itoa(version + 1)
			row[columns["game_id"]] = fmt.Sprintf("%d_%02d_GEN_SYN", season, week)
			if err := w.Write(row); err != nil {
				t.Fatal(err)
			}
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func bigLeagueKey(t testing.TB) string {
	t.Helper()
	files, err := filepath.Glob("bigleague*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintf(h, "%s\x00%d\x00%s", file, len(body), body); err != nil {
			t.Fatal(err)
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func copyLeagueFile(t testing.TB, from, to string) {
	t.Helper()
	src, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := src.Close(); err != nil {
			t.Error(err)
		}
	}()
	dst, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil {
		t.Fatal(copyErr)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
}

func cachedBigLeague(t testing.TB, tier string) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "logs", "TheWarRoom", "bigleague-fixtures")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, tier+"-"+bigLeagueKey(t)+".db")
	if _, err := os.Stat(path); err == nil {
		fmt.Printf("CACHE tier=%s path=%s\n", tier, path)
		return path
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatalf("cache build lock (remove only after checking its builder is dead): %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Remove(path + ".lock"); err != nil {
			t.Error(err)
		}
	}()
	tmp := filepath.Join(t.TempDir(), "build.db")
	s, pools := openBigLeague(t, tmp)
	volumes := volumesForTier(t, tier)
	start := time.Now()
	fmt.Printf("BUILD tier=%s path=%s\n", tier, path)
	generateBigLeague(t, s, volumes)
	setupBigLeagueScoring(t, s, volumes[len(volumes)-1].year)
	assets, err := s.NativeAssets(context.Background(), bigLeagueID)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("BUILD revision=%d\n", assets.Revision)
	if err := pools.Close(); err != nil {
		t.Fatal(err)
	}
	copyLeagueFile(t, tmp, path+".partial")
	if err := os.Rename(path+".partial", path); err != nil {
		t.Fatal(err)
	}
	fmt.Printf("BUILD complete tier=%s seconds=%.3f path=%s\n", tier, time.Since(start).Seconds(), path)
	return path
}

func TestBigLeagueBuild(t *testing.T) {
	for _, tier := range []string{"thick3"} {
		t.Run(tier, func(t *testing.T) { cachedBigLeague(t, tier) })
	}
}

func seedGrowthRules(t testing.TB, s *Store, g *bigLeagueBuilder, count int) {
	t.Helper()
	ctx := context.Background()
	events, err := s.Events(ctx, bigLeagueID, commissioner.Stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	records, err := commissionerRecords(events)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.pools.Write().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	for range count {
		raw := commissioner.RawCommand{
			League: bigLeagueID, Command: commissioner.RulesSet,
			Args:     commissioner.RawArgs{Field: "cap.amount", Value: []byte(fmt.Sprintf("%d", 100000000000000+g.revision%2))},
			Expected: g.revision, Request: fmt.Sprintf("generated.%08d", g.revision),
			Reason: "Deterministic growth fixture", Effective: "now", Visibility: "league",
		}
		prepared, canonical, err := preparedCommand(raw, "creator", true)
		if err != nil {
			t.Fatal(err)
		}
		receipt, err := s.appendCommissioner(ctx, tx, appendRequest{
			deferRosterRestore: true,
			raw:                prepared, principal: "creator", role: "commissioner", canonical: canonical, at: g.now,
			records: records,
		})
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, commissioner.Record{
			CommandVersion: commissioner.DurableCommandVersion,
			Command:        prepared, Principal: "creator", Role: "commissioner",
			Canonical: canonical, Receipt: receipt,
		})
		g.revision = receipt.Revision
		g.now = g.now.Add(time.Microsecond)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func seedClosedSeasons(t testing.TB, s *Store, size, firstYear, lastYear int) *bigLeagueBuilder {
	t.Helper()
	g := &bigLeagueBuilder{
		t: t, s: s, firstYear: firstYear, nextID: 10000000,
		now: time.Date(firstYear, 4, 1, 12, 0, 0, 0, time.UTC), facts: nativecheck.Facts{},
	}
	s.SetClock(func() time.Time { return g.now })
	g.start(firstYear, lastYear)
	perSeason := size / (lastYear - firstYear + 1)
	for year := firstYear; year <= lastYear; year++ {
		if year > firstYear {
			g.now = time.Date(year, 4, 1, 12, 0, 0, 0, time.UTC)
			g.command("creator", commissioner.SeasonRollover, commissioner.RawArgs{Rollover: &commissioner.RawRolloverArgs{To: year}}, false)
		}
		seedGrowthRules(t, s, g, perSeason)
	}
	return g
}

func testStoredBooksFallback(t *testing.T, s *Store, league string, original []byte, mode string, full []commissioner.Record) {
	t.Helper()
	tx, err := s.pools.Write().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	var originalRaw commissioner.RawClosedBooks
	if err := json.Unmarshal(original, &originalRaw); err != nil {
		t.Fatal(err)
	}
	cached, ok := commissioner.WithClosedBooks(full, originalRaw)
	if !ok {
		t.Fatal("test could not prime cached checkpoint")
	}
	switch mode {
	case "latest-missing":
		if _, err := tx.ExecContext(t.Context(), `DELETE FROM league_season_summary WHERE revision=(SELECT MAX(revision) FROM league_season_summary)`); err != nil {
			t.Fatal(err)
		}
	case "missing":
		if _, err := tx.ExecContext(t.Context(), `DELETE FROM league_season_summary`); err != nil {
			t.Fatal(err)
		}
	default:
		body := original
		var raw commissioner.RawClosedBooks
		if err := json.Unmarshal(original, &raw); err != nil {
			t.Fatal(err)
		}
		switch mode {
		case "json":
			body = []byte("{")
		case "source":
			raw.SourceHash = strings.Repeat("0", 64)
		case "version":
			raw.Version++
		case "metadata":
			raw.Season++
		}
		if mode == "source" || mode == "version" || mode == "metadata" {
			body, err = json.Marshal(raw)
			if err != nil {
				t.Fatal(err)
			}
		}
		hash := sha256.Sum256(body)
		expected := hex.EncodeToString(hash[:])
		if mode == "checksum" {
			expected = strings.Repeat("0", 64)
		}
		if _, err := tx.ExecContext(t.Context(), `UPDATE league_season_summary SET payload=?,payload_hash=?`, body, expected); err != nil {
			t.Fatal(err)
		}
	}
	records, err := loadClosedBooks(t.Context(), tx, league, cached)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(records, full) {
		t.Fatal("invalid summary did not fall back to full replay")
	}
	got, gotErr := commissioner.PeopleReading(league, "creator", records)
	want, wantErr := commissioner.PeopleReading(league, "creator", full)
	if !reflect.DeepEqual(got, want) || (gotErr != nil) != (wantErr != nil) {
		t.Fatalf("people differs: %v / %v", gotErr, wantErr)
	}
	gotAssets, gotErr := commissioner.NativeAssetsReading(league, records, s.now())
	wantAssets, wantErr := commissioner.NativeAssetsReading(league, full, s.now())
	if !reflect.DeepEqual(gotAssets, wantAssets) || (gotErr != nil) != (wantErr != nil) {
		t.Fatalf("assets differs: %v / %v", gotErr, wantErr)
	}
}

func addBooksReadings(t *testing.T, s *Store, g *bigLeagueBuilder, probes map[string]booksProbe) {
	t.Helper()
	at, team := g.now, bigTeam(0)
	probes["managed-schedule"] = readingProbe(func(r []commissioner.Record) (commissioner.ManagedSchedule, error) {
		return commissioner.ManagedScheduleReading(bigLeagueID, "creator", r)
	})
	probes["lineup-check"] = readingProbe(func(r []commissioner.Record) (commissioner.NativeLineupCheck, error) {
		return commissioner.NativeLineupCheckReading(commissioner.RawNativeLineup{League: bigLeagueID, Franchise: team}, r, at, g.facts)
	})
	for _, command := range []string{commissioner.WaiverProcess, commissioner.BidsProcess, commissioner.TradeReview} {
		probes["market/"+command] = readingProbe(func(r []commissioner.Record) (market.Market, error) {
			return market.ChoicesReading(bigLeagueID, command, "creator", r, at, time.UTC, g.facts)
		})
	}
	for _, kind := range []string{"setup", "rules", "people", "notices", "corrections"} {
		probes["filtered-ledger/"+kind] = readingProbe(func(r []commissioner.Record) (commissioner.Ledger, error) {
			state, err := commissioner.GovernanceState(r)
			if err != nil {
				return commissioner.Ledger{}, err
			}
			return commissioner.FilteredReading(bigLeagueID, "creator", r, commissioner.GovernanceAuthorizer{State: state}, commissioner.RawLedgerFilter{Kind: kind})
		})
	}
	for year := 2020; year <= 2025; year++ {
		probes[fmt.Sprintf("final-standings/%d", year)] = readingProbe(func(r []commissioner.Record) (commissioner.NativeStandings, error) {
			return commissioner.FinalStandingsReading(t.Context(), bigLeagueID, r, s.nativeSources(bigLeagueID, year), year, at)
		})
		probes[fmt.Sprintf("stat-queue/%d", year)] = readingProbe(func(r []commissioner.Record) (commissioner.StatQueue, error) {
			return commissioner.StatQueueReading(t.Context(), bigLeagueID, r, seasonStatFeed{store: s, season: year}, s.nativeSources(bigLeagueID, year), year, at)
		})
		probes[fmt.Sprintf("franchise-schedule/%d", year)] = readingProbe(func(r []commissioner.Record) (commissioner.FranchiseSchedule, error) {
			return commissioner.FranchiseScheduleReading(bigLeagueID, team, year, r, nil, time.UTC, at)
		})
		probes[fmt.Sprintf("standings-adjustments/%d", year)] = readingProbe(func(r []commissioner.Record) (commissioner.StandingsAdjustments, error) {
			return commissioner.StandingsAdjustmentsReading(r, year)
		})
		probes[fmt.Sprintf("title/%d", year)] = readingProbe(func(r []commissioner.Record) (commissioner.BracketTitle, error) {
			return commissioner.TitleReading(r, year), nil
		})
		probes[fmt.Sprintf("player-changes/%d", year)] = readingProbe(func(r []commissioner.Record) (commissioner.ScoreChanges, error) {
			return commissioner.PlayerScoreChanges(r, g.players[0].ID, year, 1)
		})
		probes[fmt.Sprintf("franchise-changes/%d", year)] = readingProbe(func(r []commissioner.Record) (commissioner.ScoreChanges, error) {
			return commissioner.FranchiseScoreChanges(r, team, year, 1)
		})
	}
}
