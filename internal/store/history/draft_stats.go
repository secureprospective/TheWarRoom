package history

import (
	"context"
	"strings"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/fantasyscore"
	"github.com/secureprospective/TheWarRoom/internal/fantasyscore/source"
	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
)

type cachedDepth struct {
	count  int64
	newest int64
	rows   []source.RawDepth
}

type depthChoice struct {
	pos      string
	rank     int
	slot     int
	exactPos bool
}

// draftDepth reads the latest archived NFL depth chart spot for each available player. A missing
// or unreadable archive leaves the board without depth rather than failing draft.read.
func (s *Store) draftDepth(ctx context.Context, season int,
	available []commissioner.DraftPlayer) map[string]commissioner.DraftDepth {
	if len(available) == 0 || season < 2021 {
		return nil
	}
	rows := s.latestDepthRows(ctx, season)
	if len(rows) == 0 && season > 2021 {
		rows = s.latestDepthRows(ctx, season-1)
	}
	if len(rows) == 0 {
		return nil
	}
	byGSIS, byESPN := s.draftPlayerDirectory(ctx, available)
	if len(byGSIS) == 0 && len(byESPN) == 0 {
		return nil
	}
	chosen := pickDepthChoices(rows, byGSIS, byESPN)
	if len(chosen) == 0 {
		return nil
	}
	out := make(map[string]commissioner.DraftDepth, len(chosen))
	for id, c := range chosen {
		out[id] = commissioner.DraftDepth{Pos: c.pos, Rank: c.rank}
	}
	return out
}

func (s *Store) latestDepthRows(ctx context.Context, season int) []source.RawDepth {
	url := source.DepthHistoryURL(season)
	count, newest, err := s.ArchiveMark(ctx, url)
	if err != nil || count == 0 {
		return nil
	}
	s.depthMu.Lock()
	if hit, ok := s.depthCache[season]; ok && hit.count == count && hit.newest == newest {
		s.depthMu.Unlock()
		return hit.rows
	}
	s.depthMu.Unlock()

	var rows []source.RawDepth
	_, err = s.ExactArchivedBodies(ctx, url, func(_ string, body []byte, _ time.Time) bool {
		parsed, ok := scanNewestDepth(body)
		if !ok {
			return false
		}
		rows = parsed
		return true
	})
	if err != nil || len(rows) == 0 {
		return nil
	}
	s.depthMu.Lock()
	if s.depthCache == nil {
		s.depthCache = map[int]cachedDepth{}
	}
	s.depthCache[season] = cachedDepth{count: count, newest: newest, rows: rows}
	s.depthMu.Unlock()
	return rows
}

func scanNewestDepth(body []byte) ([]source.RawDepth, bool) {
	var rows []source.RawDepth
	var newest time.Time
	err := source.ScanDepthHistory(body, func(row source.RawDepth) {
		at, _ := time.Parse(time.RFC3339, row.DT)
		if at.After(newest) {
			newest, rows = at, rows[:0]
		}
		if at.Equal(newest) {
			rows = append(rows, row)
		}
	})
	if err != nil || len(rows) == 0 {
		return nil, false
	}
	return rows, true
}

func (s *Store) draftPlayerDirectory(ctx context.Context, available []commissioner.DraftPlayer) (
	byGSIS, byESPN map[string][]commissioner.DraftPlayer) {
	gsis, err := s.SourceIDs(ctx, "gsis")
	if err == nil {
		byGSIS = map[string][]commissioner.DraftPlayer{}
		for _, p := range available {
			if id := gsis[p.ID]; id != "" {
				byGSIS[id] = append(byGSIS[id], p)
			}
		}
	}
	espn, err := s.SourceIDs(ctx, "espn")
	if err == nil {
		byESPN = map[string][]commissioner.DraftPlayer{}
		for _, p := range available {
			if id := espn[p.ID]; id != "" {
				byESPN[id] = append(byESPN[id], p)
			}
		}
	}
	return byGSIS, byESPN
}

func pickDepthChoices(rows []source.RawDepth,
	byGSIS, byESPN map[string][]commissioner.DraftPlayer) map[string]depthChoice {
	chosen := map[string]depthChoice{}
	for _, row := range rows {
		pos, ok := depthPosition(row.Position)
		if !ok {
			continue
		}
		players := matchDepthPlayers(row, byGSIS, byESPN)
		for _, p := range players {
			cand := depthChoice{
				pos:      pos,
				rank:     int(row.Rank),
				slot:     int(row.Slot),
				exactPos: pos == normDraftPos(p.Position),
			}
			if prev, exists := chosen[p.ID]; !exists || betterDepth(cand, prev) {
				chosen[p.ID] = cand
			}
		}
	}
	return chosen
}

func matchDepthPlayers(row source.RawDepth,
	byGSIS, byESPN map[string][]commissioner.DraftPlayer) []commissioner.DraftPlayer {
	if row.GSIS != nil && *row.GSIS != "" {
		if ps := byGSIS[*row.GSIS]; len(ps) > 0 {
			return ps
		}
	}
	if row.ESPN != nil && *row.ESPN != "" {
		return byESPN[*row.ESPN]
	}
	return nil
}

func betterDepth(a, b depthChoice) bool {
	if a.rank != b.rank {
		return a.rank < b.rank
	}
	if a.exactPos != b.exactPos {
		return a.exactPos
	}
	if a.slot != b.slot {
		return a.slot < b.slot
	}
	return a.pos < b.pos
}

func depthPosition(raw string) (string, bool) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "QB":
		return "QB", true
	case "RB":
		return "RB", true
	case "FB":
		return "FB", true
	case "WR":
		return "WR", true
	case "TE":
		return "TE", true
	case "K", "PK":
		return "K", true
	case "DE", "LDE", "RDE":
		return "DE", true
	case "DT", "LDT", "RDT", "NT":
		return "DT", true
	case "LB", "WLB", "SLB", "MLB", "ILB", "OLB", "LILB", "RILB":
		return "LB", true
	case "CB", "LCB", "RCB", "NB", "DB":
		return "CB", true
	case "S", "SS", "FS", "SAF":
		return "S", true
	default:
		return "", false
	}
}

func normDraftPos(pos string) string {
	p := strings.ToUpper(strings.TrimSpace(pos))
	if p == "PK" {
		return "K"
	}
	return p
}

type seasonTotals struct {
	weeks          map[int]bool
	completions    int
	passAttempts   int
	passYds        int
	passTD         int
	intThrown      int
	carries        int
	rushYds        int
	rushTD         int
	targets        int
	rec            int
	recYds         int
	recTD          int
	tackles        int
	sacks          leaguerules.Decimal
	defInt         int
	forcedFumbles  int
	passesDefended int
	fgMade         int
	fgAtt          int
	fgLong         int
	xpMade         int
	xpAtt          int
	totalPts       float64
	scoredGames    int
	scoreFailed    bool
}

// draftSeasonStats aggregates the last completed regular season (draftSeason-1) from held weekly
// stats and scores each game under this league's scoring rules. A missing season or scoring gap
// never fails draft.read.
func (s *Store) draftSeasonStats(ctx context.Context, records []commissioner.Record,
	draftSeason int, available []commissioner.DraftPlayer) (int, map[string]commissioner.DraftStats) {
	statsSeason := draftSeason - 1
	if len(available) == 0 || statsSeason < 2021 {
		return 0, nil
	}
	entry, err := s.cachedHeldSeason(ctx, statsSeason)
	if err != nil || entry == nil || len(entry.files) == 0 {
		return 0, nil
	}
	byGSIS := s.availableByGSIS(ctx, entry.gsis, available)
	if len(byGSIS) == 0 {
		return 0, nil
	}
	rules, rulesErr := commissioner.RulesInForce(records, draftSeason, s.now())
	totals := accumulateSeasonStats(entry.files[0].weeks, byGSIS, rules.Scoring, rulesErr == nil)
	out := buildDraftStatsMap(available, totals)
	if len(out) == 0 {
		return 0, nil
	}
	return statsSeason, out
}

func (s *Store) availableByGSIS(ctx context.Context, gsis map[string]string,
	available []commissioner.DraftPlayer) map[string][]commissioner.DraftPlayer {
	if gsis == nil {
		var err error
		if gsis, err = s.SourceIDs(ctx, "gsis"); err != nil {
			return nil
		}
	}
	byGSIS := map[string][]commissioner.DraftPlayer{}
	for _, p := range available {
		if id := gsis[p.ID]; id != "" {
			byGSIS[id] = append(byGSIS[id], p)
		}
	}
	return byGSIS
}

func buildDraftStatsMap(available []commissioner.DraftPlayer,
	totals map[string]*seasonTotals) map[string]commissioner.DraftStats {
	if len(totals) == 0 {
		return nil
	}
	posByID := make(map[string]string, len(available))
	for _, p := range available {
		posByID[p.ID] = p.Position
	}
	out := make(map[string]commissioner.DraftStats, len(totals))
	for id, t := range totals {
		if len(t.weeks) == 0 {
			continue
		}
		out[id] = buildDraftStats(posByID[id], t)
	}
	return out
}

func accumulateSeasonStats(weeks []source.PlayerWeek, byGSIS map[string][]commissioner.DraftPlayer,
	rules leaguerules.ScoringRules, hasRules bool) map[string]*seasonTotals {
	totals := map[string]*seasonTotals{}
	for _, w := range weeks {
		if w.SeasonType != "REG" {
			continue
		}
		players := byGSIS[w.GSIS]
		if len(players) == 0 {
			continue
		}
		for _, p := range players {
			t := totals[p.ID]
			if t == nil {
				t = &seasonTotals{weeks: map[int]bool{}}
				totals[p.ID] = t
			}
			addWeekStats(t, w)
			scoreWeekStats(t, w, p.Position, rules, hasRules)
		}
	}
	return totals
}

func addWeekStats(t *seasonTotals, w source.PlayerWeek) {
	t.weeks[w.Week] = true
	q := w.Line.Quantities
	t.completions += w.Completions
	t.passAttempts += w.PassAttempts
	t.passYds += decInt(q["passing_yards"])
	t.passTD += decInt(q["passing_td"])
	t.intThrown += decInt(q["interception_thrown"])
	t.carries += decInt(q["rushing_attempt"])
	t.rushYds += decInt(q["rushing_yards"])
	t.rushTD += decInt(q["rushing_td"])
	t.targets += w.Targets
	t.rec += decInt(q["reception"])
	t.recYds += decInt(q["receiving_yards"])
	t.recTD += decInt(q["receiving_td"])
	t.tackles += decInt(q["tackle"]) + decInt(q["assist"])
	t.sacks += q["sack"]
	t.defInt += decInt(q["interception_caught"])
	t.forcedFumbles += decInt(q["forced_fumble"])
	t.passesDefended += decInt(q["pass_defensed"])
	addKickStats(t, w.Line)
}

func addKickStats(t *seasonTotals, line fantasyscore.StatLine) {
	q := line.Quantities
	made := decInt(q["fg_made_0_39"]) + decInt(q["fg_made_40_49"]) +
		decInt(q["fg_made_50_59"]) + decInt(q["fg_made_60_99"])
	// fg_missed_0_29 + fg_missed_30_99 already includes blocked attempts (source/weekly.go).
	missed := decInt(q["fg_missed_0_29"]) + decInt(q["fg_missed_30_99"])
	t.fgMade += made
	t.fgAtt += made + missed
	for _, dist := range line.Events["fg_made_distance"] {
		if d := decInt(dist); d > t.fgLong {
			t.fgLong = d
		}
	}
	xpMade := decInt(q["pat_made"])
	t.xpMade += xpMade
	t.xpAtt += xpMade + decInt(q["pat_missed"]) + decInt(q["pat_blocked"])
}

func scoreWeekStats(t *seasonTotals, w source.PlayerWeek, listedPos string,
	rules leaguerules.ScoringRules, hasRules bool) {
	if !hasRules || t.scoreFailed {
		return
	}
	pos, ok := scoringPositionFor(listedPos, w.Position)
	if !ok {
		t.scoreFailed = true
		return
	}
	pts, _, err := fantasyscore.Score(rules, pos, w.Line)
	if err != nil || pts.State != leaguerules.IsKnown {
		t.scoreFailed = true
		return
	}
	t.totalPts += float64(pts.Value) / 10000
	t.scoredGames++
}

func scoringPositionFor(listed, fallback string) (leaguerules.Position, bool) {
	if pos, ok := projectionPosition(listed); ok {
		return pos, true
	}
	if strings.EqualFold(listed, "PK") {
		return leaguerules.PK, true
	}
	return projectionPosition(fallback)
}

func buildDraftStats(pos string, t *seasonTotals) commissioner.DraftStats {
	games := len(t.weeks)
	out := commissioner.DraftStats{Games: games}
	if !t.scoreFailed && t.scoredGames == games && games > 0 {
		out.PtsPerGame = floatPtr(round1(t.totalPts / float64(games)))
	}
	switch normDraftPos(pos) {
	case "QB":
		fillQBStats(&out, t)
	case "RB":
		fillRBStats(&out, t)
	case "WR", "TE":
		fillRecStats(&out, t)
	case "DT", "DE", "LB", "CB", "S":
		fillIDPStats(&out, t)
	case "K":
		fillKStats(&out, t)
	}
	return out
}

func fillQBStats(out *commissioner.DraftStats, t *seasonTotals) {
	if t.passAttempts > 0 {
		out.CmpPct = floatPtr(round1(100 * float64(t.completions) / float64(t.passAttempts)))
	}
	out.PassYds = intPtr(t.passYds)
	out.PassTD = intPtr(t.passTD)
	out.IntThrown = intPtr(t.intThrown)
	out.RushYds = intPtr(t.rushYds)
	out.RushTD = intPtr(t.rushTD)
}

func fillRBStats(out *commissioner.DraftStats, t *seasonTotals) {
	out.RushAtt = intPtr(t.carries)
	out.RushYds = intPtr(t.rushYds)
	if t.carries > 0 {
		out.YdsPerCarry = floatPtr(round1(float64(t.rushYds) / float64(t.carries)))
	}
	out.Rec = intPtr(t.rec)
	out.RecYds = intPtr(t.recYds)
	out.TotalTD = intPtr(t.rushTD + t.recTD)
}

func fillRecStats(out *commissioner.DraftStats, t *seasonTotals) {
	out.Targets = intPtr(t.targets)
	out.Rec = intPtr(t.rec)
	out.RecYds = intPtr(t.recYds)
	if t.rec > 0 {
		out.YdsPerRec = floatPtr(round1(float64(t.recYds) / float64(t.rec)))
	}
	out.TotalTD = intPtr(t.recTD + t.rushTD)
}

func fillIDPStats(out *commissioner.DraftStats, t *seasonTotals) {
	out.Tackles = intPtr(t.tackles)
	out.Sacks = floatPtr(round1(float64(t.sacks) / 10000))
	out.DefInt = intPtr(t.defInt)
	out.ForcedFumbles = intPtr(t.forcedFumbles)
	out.PassesDefended = intPtr(t.passesDefended)
}

func fillKStats(out *commissioner.DraftStats, t *seasonTotals) {
	out.FGMade = intPtr(t.fgMade)
	out.FGAtt = intPtr(t.fgAtt)
	if t.fgLong > 0 {
		out.FGLong = intPtr(t.fgLong)
	}
	out.XPMade = intPtr(t.xpMade)
	out.XPAtt = intPtr(t.xpAtt)
}

func decInt(v leaguerules.Decimal) int { return int(v / 10000) }
func intPtr(v int) *int                { return &v }
func floatPtr(v float64) *float64      { return &v }
