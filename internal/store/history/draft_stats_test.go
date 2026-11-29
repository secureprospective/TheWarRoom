package history

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/parquet-go/parquet-go"
	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/fantasyscore/source"
	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

func putDraftWeeklyFixture(t *testing.T, s *Store, season int, custom [][]string, at time.Time) {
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
	blank := append([]string(nil), rows[1]...)
	for i := range blank {
		blank[i] = "0"
	}
	for _, empty := range []string{"fg_made_list", "fg_missed_list", "fg_blocked_list", "player_name",
		"player_display_name", "position_group", "headshot_url", "team", "opponent_team"} {
		if idx, ok := col[empty]; ok {
			blank[idx] = ""
		}
	}
	out := [][]string{rows[0]}
	for _, pairs := range custom {
		row := append([]string(nil), blank...)
		row[col["season"]] = fmt.Sprint(season)
		row[col["season_type"]] = "REG"
		for i := 0; i+1 < len(pairs); i += 2 {
			idx, ok := col[pairs[i]]
			if !ok {
				t.Fatalf("unknown column %q", pairs[i])
			}
			row[idx] = pairs[i+1]
		}
		out = append(out, row)
	}
	var buf bytes.Buffer
	if err := csv.NewWriter(&buf).WriteAll(out); err != nil {
		t.Fatal(err)
	}
	feed, ok := s.reg.Feed("stats_player_week")
	if !ok {
		t.Fatal("missing stats_player_week feed")
	}
	if err := s.Record(t.Context(), archiveFetch(feed.URLFor(season), buf.String(), at)); err != nil {
		t.Fatal(err)
	}
}

func putDepthFixture(t *testing.T, s *Store, season int, rows []source.RawDepth, at time.Time) {
	t.Helper()
	var buf bytes.Buffer
	if err := parquet.Write(&buf, rows); err != nil {
		t.Fatal(err)
	}
	if err := s.Record(t.Context(), archiveFetch(source.DepthHistoryURL(season), buf.String(), at)); err != nil {
		t.Fatal(err)
	}
}

func TestDraftReadingIncludesDepthAndPriorSeasonStats(t *testing.T) {
	t.Parallel()
	facts := nativecheck.Facts{
		"1001": {Name: "QB One", Position: leaguerules.QB, Team: "BUF"},
		"1002": {Name: "RB One", Position: leaguerules.RB, Team: "ATL"},
		"1003": {Name: "WR One", Position: leaguerules.WR, Team: "CIN"},
		"1004": {Name: "LB One", Position: leaguerules.LB, Team: "GB"},
		"1005": {Name: "K One", Position: leaguerules.PK, Team: "BAL"},
		"1006": {Name: "Rookie WR", Position: leaguerules.WR, Team: "ARI"},
	}
	f := newAutoPickFixture(t, "native.draftstats", commissioner.PresetDefault32, 2, 1, "",
		[]string{"franchise.01", "franchise.02"}, facts)
	f.seat("franchise.01", "owner.one")
	f.seat("franchise.02", "owner.two")
	f.openStartup()

	// Without stats or depth loaded, draft.read succeeds cleanly with both absent.
	empty := f.draftReading("franchise.01")
	if empty.Depth != nil || empty.Stats != nil || empty.StatsSeason != 0 {
		t.Fatalf("empty reading carried unexpected stats/depth: depth=%v stats=%v season=%d",
			empty.Depth, empty.Stats, empty.StatsSeason)
	}

	if _, err := f.s.LinkPlayerIDs(t.Context(), "dynastyprocess", []PlayerIDLink{
		{IDType: "gsis", IDValue: "00-0090001", PlayerID: "1001"},
		{IDType: "gsis", IDValue: "00-0090002", PlayerID: "1002"},
		{IDType: "gsis", IDValue: "00-0090003", PlayerID: "1003"},
		{IDType: "gsis", IDValue: "00-0090004", PlayerID: "1004"},
		{IDType: "gsis", IDValue: "00-0090005", PlayerID: "1005"},
		{IDType: "espn", IDValue: "4999999", PlayerID: "1006"},
	}); err != nil {
		t.Fatal(err)
	}

	// Load 2025 regular-season weeks plus a postseason row that must be excluded.
	putDraftWeeklyFixture(t, f.s, 2025, [][]string{
		{"player_id", "00-0090001", "position", "QB", "week", "1", "game_id", "2025_01_BUF_NYJ",
			"completions", "20", "attempts", "30", "passing_yards", "280", "passing_tds", "3",
			"passing_interceptions", "1", "rushing_yards", "40", "rushing_tds", "1"},
		{"player_id", "00-0090001", "position", "QB", "week", "2", "game_id", "2025_02_BUF_MIA",
			"completions", "25", "attempts", "40", "passing_yards", "320", "passing_tds", "2",
			"passing_interceptions", "0", "rushing_yards", "-2", "rushing_tds", "0"},
		{"player_id", "00-0090001", "position", "QB", "week", "19", "season_type", "POST",
			"game_id", "2025_19_BUF_KC", "completions", "30", "attempts", "30", "passing_yards", "500"},
		{"player_id", "00-0090002", "position", "RB", "week", "1", "game_id", "2025_01_ATL_TB",
			"carries", "20", "rushing_yards", "110", "rushing_tds", "1",
			"receptions", "4", "receiving_yards", "35", "receiving_tds", "1"},
		{"player_id", "00-0090003", "position", "WR", "week", "1", "game_id", "2025_01_CIN_CLE",
			"targets", "10", "receptions", "8", "receiving_yards", "124", "receiving_tds", "2"},
		{"player_id", "00-0090004", "position", "OLB", "week", "1", "game_id", "2025_01_GB_DET",
			"def_tackles_solo", "5", "def_tackles_with_assist", "2", "def_tackle_assists", "3",
			"def_sacks", "1.5", "def_interceptions", "1", "def_fumbles_forced", "2", "def_pass_defended", "3"},
		{"player_id", "00-0090005", "position", "K", "week", "1", "game_id", "2025_01_BAL_BUF",
			"fg_made_30_39", "1", "fg_made_50_59", "1", "fg_made_list", "34;56",
			"fg_missed_40_49", "1", "fg_missed_list", "44", "fg_blocked", "1", "fg_blocked_list", "28",
			"pat_made", "3", "pat_missed", "1"},
	}, f.c.now)

	// Load 2026 depth chart parquet with an older snapshot, a KR conflict for RB, and an ESPN-only rookie.
	g1, g2, g4, g5, e6 := "00-0090001", "00-0090002", "00-0090004", "00-0090005", "4999999"
	putDepthFixture(t, f.s, 2026, []source.RawDepth{
		{DT: "2026-10-01T12:00:00Z", Team: "BUF", Name: "QB One", GSIS: &g1, GroupID: 1, Group: "3WR 1TE", Position: "QB", Slot: 9, Rank: 2},
		{DT: "2026-10-11T12:00:00Z", Team: "BUF", Name: "QB One", GSIS: &g1, GroupID: 1, Group: "3WR 1TE", Position: "QB", Slot: 9, Rank: 1},
		{DT: "2026-10-11T12:00:00Z", Team: "ATL", Name: "RB One", GSIS: &g2, GroupID: 2, Group: "Special Teams", Position: "KR", Slot: 5, Rank: 1},
		{DT: "2026-10-11T12:00:00Z", Team: "ATL", Name: "RB One", GSIS: &g2, GroupID: 1, Group: "3WR 1TE", Position: "RB", Slot: 11, Rank: 2},
		{DT: "2026-10-11T12:00:00Z", Team: "GB", Name: "LB One", GSIS: &g4, GroupID: 16, Group: "Base 4-3 D", Position: "WLB", Slot: 5, Rank: 1},
		{DT: "2026-10-11T12:00:00Z", Team: "BAL", Name: "K One", GSIS: &g5, GroupID: 2, Group: "Special Teams", Position: "PK", Slot: 1, Rank: 1},
		{DT: "2026-10-11T12:00:00Z", Team: "ARI", Name: "Rookie WR", ESPN: &e6, GroupID: 1, Group: "3WR 1TE", Position: "WR", Slot: 8, Rank: 3},
	}, f.c.now)

	d := f.draftReading("franchise.01")
	if d.StatsSeason != 2025 {
		t.Fatalf("statsSeason = %d, want 2025", d.StatsSeason)
	}
	wantDepth := map[string]commissioner.DraftDepth{
		"1001": {Pos: "QB", Rank: 1},
		"1002": {Pos: "RB", Rank: 2},
		"1004": {Pos: "LB", Rank: 1},
		"1005": {Pos: "K", Rank: 1},
		"1006": {Pos: "WR", Rank: 3},
	}
	for id, want := range wantDepth {
		if got := d.Depth[id]; got != want {
			t.Errorf("depth[%s] = %+v, want %+v", id, got, want)
		}
	}
	if _, ok := d.Depth["1003"]; ok {
		t.Errorf("unlisted player 1003 has depth %+v", d.Depth["1003"])
	}

	qb := d.Stats["1001"]
	if qb.Games != 2 || qb.CmpPct == nil || *qb.CmpPct != 64.3 || qb.PassYds == nil || *qb.PassYds != 600 ||
		qb.PassTD == nil || *qb.PassTD != 5 || qb.IntThrown == nil || *qb.IntThrown != 1 ||
		qb.RushYds == nil || *qb.RushYds != 38 || qb.RushTD == nil || *qb.RushTD != 1 ||
		qb.PtsPerGame == nil || *qb.PtsPerGame <= 0 || qb.Targets != nil || qb.Tackles != nil {
		t.Fatalf("unexpected QB stats: %+v", qb)
	}
	rb := d.Stats["1002"]
	if rb.Games != 1 || rb.RushAtt == nil || *rb.RushAtt != 20 || rb.RushYds == nil || *rb.RushYds != 110 ||
		rb.YdsPerCarry == nil || *rb.YdsPerCarry != 5.5 || rb.Rec == nil || *rb.Rec != 4 ||
		rb.RecYds == nil || *rb.RecYds != 35 || rb.TotalTD == nil || *rb.TotalTD != 2 ||
		rb.PtsPerGame == nil || *rb.PtsPerGame <= 0 || rb.PassYds != nil {
		t.Fatalf("unexpected RB stats: %+v", rb)
	}
	wr := d.Stats["1003"]
	if wr.Games != 1 || wr.Targets == nil || *wr.Targets != 10 || wr.Rec == nil || *wr.Rec != 8 ||
		wr.RecYds == nil || *wr.RecYds != 124 || wr.YdsPerRec == nil || *wr.YdsPerRec != 15.5 ||
		wr.TotalTD == nil || *wr.TotalTD != 2 || wr.PtsPerGame == nil || *wr.PtsPerGame <= 0 {
		t.Fatalf("unexpected WR stats: %+v", wr)
	}
	lb := d.Stats["1004"]
	if lb.Games != 1 || lb.Tackles == nil || *lb.Tackles != 10 || lb.Sacks == nil || *lb.Sacks != 1.5 ||
		lb.DefInt == nil || *lb.DefInt != 1 || lb.ForcedFumbles == nil || *lb.ForcedFumbles != 2 ||
		lb.PassesDefended == nil || *lb.PassesDefended != 3 || lb.PtsPerGame == nil || *lb.PtsPerGame <= 0 {
		t.Fatalf("unexpected LB stats: %+v", lb)
	}
	k := d.Stats["1005"]
	if k.Games != 1 || k.FGMade == nil || *k.FGMade != 2 || k.FGAtt == nil || *k.FGAtt != 4 ||
		k.FGLong == nil || *k.FGLong != 56 || k.XPMade == nil || *k.XPMade != 3 ||
		k.XPAtt == nil || *k.XPAtt != 4 || k.PtsPerGame == nil || *k.PtsPerGame <= 0 {
		t.Fatalf("unexpected K stats: %+v", k)
	}
	if _, ok := d.Stats["1006"]; ok {
		t.Fatalf("rookie with no 2025 games has stats: %+v", d.Stats["1006"])
	}

	// Verify wire JSON omits unrelated fields rather than zero-filling them.
	raw, err := json.Marshal(d.Stats["1002"])
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for _, absent := range []string{"passYds", "cmpPct", "tackles", "fgMade", "targets"} {
		if _, ok := fields[absent]; ok {
			t.Errorf("RB JSON unexpectedly contains %q: %s", absent, raw)
		}
	}
}

func TestDraftReadingSurvivesCorruptDepthArchive(t *testing.T) {
	t.Parallel()
	facts := testFacts(2)
	f := newAutoPickFixture(t, "native.baddepth", commissioner.PresetDefault32, 2, 1, "",
		[]string{"franchise.01", "franchise.02"}, facts)
	f.openStartup()
	if err := f.s.Record(t.Context(), archiveFetch(source.DepthHistoryURL(2026), "not parquet", f.c.now)); err != nil {
		t.Fatal(err)
	}
	d := f.draftReading("franchise.01")
	if d.Depth != nil {
		t.Fatalf("corrupt depth archive produced depth: %+v", d.Depth)
	}
}

// A draft reading after the first serves each player's depth and stat line from what it already worked
// out (keyed by the held files and scoring), so a reading after every pick does not rescore every week
// of every player. Changing the held files starts afresh.
func TestDraftReadingReusesWorkedOutBoardLines(t *testing.T) {
	t.Parallel()
	facts := nativecheck.Facts{"1001": {Name: "QB One", Position: leaguerules.QB, Team: "BUF"}}
	f := newAutoPickFixture(t, "native.boardcache", commissioner.PresetDefault32, 2, 1, "",
		[]string{"franchise.01", "franchise.02"}, facts)
	f.seat("franchise.01", "owner.one")
	f.openStartup()
	if _, err := f.s.LinkPlayerIDs(t.Context(), "dynastyprocess", []PlayerIDLink{
		{IDType: "gsis", IDValue: "00-0090001", PlayerID: "1001"}}); err != nil {
		t.Fatal(err)
	}
	putDraftWeeklyFixture(t, f.s, 2025, [][]string{
		{"player_id", "00-0090001", "position", "QB", "week", "1", "game_id", "2025_01_BUF_NYJ",
			"completions", "20", "attempts", "30", "passing_yards", "280"},
	}, f.c.now)
	first := f.draftReading("franchise.01")
	if first.Stats["1001"].PassYds == nil || *first.Stats["1001"].PassYds != 280 {
		t.Fatalf("first reading stats = %+v", first.Stats["1001"])
	}
	// Mark the held line so a reread that recomputed it would be visible.
	f.s.boardCache.mu.Lock()
	for id, line := range f.s.boardCache.players {
		marked := *line.stats
		marked.PassYds = intPtr(9999)
		line.stats = &marked
		f.s.boardCache.players[id] = line
	}
	f.s.boardCache.mu.Unlock()
	if again := f.draftReading("franchise.01"); *again.Stats["1001"].PassYds != 9999 {
		t.Fatalf("second reading recomputed the line: pass yds %d", *again.Stats["1001"].PassYds)
	}
	putDraftWeeklyFixture(t, f.s, 2025, [][]string{
		{"player_id", "00-0090001", "position", "QB", "week", "1", "game_id", "2025_01_BUF_NYJ",
			"completions", "20", "attempts", "30", "passing_yards", "300"},
	}, f.c.now.Add(time.Hour))
	if fresh := f.draftReading("franchise.01"); *fresh.Stats["1001"].PassYds != 300 {
		t.Fatalf("new weekly file kept the old line: pass yds %d", *fresh.Stats["1001"].PassYds)
	}
}

// A startup draft that leaves out the incoming rookie class (the default) must not show those rookies
// on the board: the pick refuses them, so offering them made owners' picks fail and the automatic
// picker skip them every turn.
func TestStartupBoardLeavesOutIncomingRookies(t *testing.T) {
	t.Parallel()
	facts := nativecheck.Facts{
		"1001": {Name: "Vet QB", Position: leaguerules.QB, Team: "BUF", DraftYear: 2018, DraftYearHeld: true},
		"1002": {Name: "Rookie LB", Position: leaguerules.LB, Team: "TBB", DraftYear: 2026, DraftYearHeld: true},
	}
	f := newAutoPickFixture(t, "native.startuppool", commissioner.PresetDefault32, 2, 1, "",
		[]string{"franchise.01", "franchise.02"}, facts)
	f.seat("franchise.01", "owner.one")
	f.openStartup()
	d := f.draftReading("franchise.01")
	var ids []string
	for _, p := range d.Available {
		ids = append(ids, p.ID)
	}
	if len(ids) != 1 || ids[0] != "1001" {
		t.Fatalf("startup board = %v, want only the veteran 1001", ids)
	}
}
