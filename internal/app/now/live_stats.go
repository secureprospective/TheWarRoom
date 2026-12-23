package now

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/fantasyscore/source"
	"github.com/secureprospective/TheWarRoom/internal/ingestion/livegame"
	"github.com/secureprospective/TheWarRoom/internal/ingestion/livestats"
	"github.com/secureprospective/TheWarRoom/internal/store/history"
)

// Live stat polling: while any NFL game is being played, every minute the ESPN box scores of the
// games in progress (and those just finished, until the final feed lands) are read, matched to
// league players through the held id directory, and held as the newest live revision. League
// screens re-read on the moves signal, so a running score moves without a click. Between games it
// checks the scoreboard every few minutes and holds nothing.
const (
	liveStatsBusy = time.Minute
	liveStatsIdle = 5 * time.Minute
)

// liveFinalReread is how often a finished game's box score is read again: stat corrections after the
// final whistle still arrive, but not every minute.
const liveFinalReread = 10 * time.Minute

// LiveStatsPoller holds what the live-stats poller keeps between polls. Only the poller goroutine
// touches it.
type LiveStatsPoller struct {
	finals liveFinals // finished games' box scores
	scope  [2]int
	said   string // live-stats state last logged
}

// LiveStatsHistory is the live poll's identity lookup and held-evidence store.
type LiveStatsHistory interface {
	SourceIDs(context.Context, string) (map[string]string, error)
	SetLiveStats(context.Context, int, int, time.Time, string, []string, map[string]source.PlayerWeek) error
}

// LiveStatsRun is what one poll reads from the running app.
type LiveStatsRun struct {
	History *history.Store
	// Evidence lets the hosted collector reuse acquisition without writing desktop chronology.
	Evidence        LiveStatsHistory
	RequireComplete bool
	Client          *http.Client      // optional shared hosted client
	Network         http.RoundTripper // nil is http.DefaultTransport
	Season          int
	Week            func() int
	// Scoreboard reads one named week's board instead of the current one (a finished week); empty is current.
	Scoreboard string
	Board      func(int, livegame.Held) // publishes the validated scoreboard; may be nil
	Changed    func(context.Context)    // the moves signal; may be nil
}

// Poll reads the board once, holds any live lines, and says how long to wait before the next poll.
func (p *LiveStatsPoller) Poll(ctx context.Context, run LiveStatsRun) time.Duration {
	if run.Evidence != nil {
		return p.poll(ctx, run, run.Evidence)
	}
	if run.History == nil {
		return liveStatsIdle
	}
	return p.poll(ctx, run, run.History)
}

func (p *LiveStatsPoller) poll(ctx context.Context, run LiveStatsRun, held LiveStatsHistory) time.Duration {
	season, week, at := run.Season, run.Week(), time.Now()
	p.weekScope(season, week)
	endpoints, err := LiveEndpoints()
	if err != nil {
		log.Printf("live stats: %v", err)
		return liveStatsIdle
	}
	if run.Scoreboard != "" {
		endpoints.ESPN = run.Scoreboard
	}
	fetch := livegame.HTTPFetch(run.httpClient(), endpoints)
	adapter := livegame.Adapter{Fetch: fetch}
	body, err := fetch(ctx, "espn", "")
	if err != nil {
		log.Printf("live stats: scoreboard: %v", err)
		p.sleeperFallback(ctx, run, held, season, week, at)
		return liveStatsIdle
	}
	games, err := livegame.ParseScoreboard(body)
	if err != nil {
		log.Printf("live stats: scoreboard: %v", err)
		p.sleeperFallback(ctx, run, held, season, week, at)
		return liveStatsIdle
	}
	if run.Board != nil {
		run.Board(week, livegame.Held{Games: games, Source: "ESPN", At: at})
	}
	delay := LiveStatsInterval(games)
	espn, err := held.SourceIDs(ctx, "espn")
	if err != nil {
		log.Printf("live stats: %v", err)
		p.sleeperFallback(ctx, run, held, season, week, at)
		return liveStatsIdle
	}
	lines, acquired := liveStatLines(ctx, adapter, games, invertIDs(espn), &p.finals, at)
	p.reportLines(season, week, len(lines), len(games), len(espn))
	if run.RequireComplete && !acquired {
		// Nothing partial is held, and a game that failed to read is retried at the board's own
		// cadence: one bad summary must not hold every game's scores back for the idle interval.
		return delay
	}
	sleeperAcquired := fillLiveSleeper(ctx, run, held, games, lines)
	if acquired || sleeperAcquired {
		if err := held.SetLiveStats(ctx, season, week, at, livestats.Authority,
			livestats.Pending(), lines); err != nil {
			log.Printf("live stats: capture: %v", err)
			return liveStatsIdle
		}
		if run.Changed != nil {
			run.Changed(ctx)
		}
	}
	return delay
}

// liveFinals holds the box-score lines of finished games between re-reads, keyed by ESPN game id.
// Only the poller goroutine touches it.
type liveFinals map[string]liveFinal

type liveFinal struct {
	at    time.Time
	lines []livestats.Line
}

// liveStatLines reads the box score of every game in progress or finished on the board and keys
// each athlete line by league player id. A finished game's lines are reused for liveFinalReread.
// An athlete the directory cannot place is left out: a missing line stays pending, never a zero.
func liveStatLines(ctx context.Context, adapter livegame.Adapter, games []livegame.Game,
	byESPN map[string]string, finals *liveFinals, now time.Time) (map[string]source.PlayerWeek, bool) {
	if *finals == nil {
		*finals = liveFinals{}
	}
	out := map[string]source.PlayerWeek{}
	acquired := true
	for _, g := range games {
		if g.Status == "pre" || g.SeasonType == 1 || g.SeasonType == 3 {
			continue
		}
		if g.Season == 0 || g.Week == 0 || g.SeasonType != 2 {
			acquired = false
			continue
		}
		lines, err := finals.game(ctx, adapter, g, now)
		if err != nil {
			log.Printf("live stats: game %s: %v", g.ID, err)
			acquired = false
		}

		for _, l := range lines {
			player, ok := byESPN[l.SourceID]
			if !ok {
				continue
			}
			out[player] = source.PlayerWeek{Season: g.Season, Week: g.Week, GameID: g.ID, SeasonType: "REG", Line: l.Stats}
		}
	}
	return out, acquired
}

func (f *liveFinals) game(ctx context.Context, adapter livegame.Adapter, g livegame.Game, now time.Time) ([]livestats.Line, error) {
	held, fresh := (*f)[g.ID]
	if g.Status == "post" && fresh && now.Sub(held.at) < liveFinalReread {
		return held.lines, nil
	}
	lines, err := gameLines(ctx, adapter, g.ID)
	if err != nil {
		return held.lines, err
	}
	if g.Status == "post" {
		(*f)[g.ID] = liveFinal{at: now, lines: lines}
	}
	return lines, nil
}

func gameLines(ctx context.Context, adapter livegame.Adapter, id string) ([]livestats.Line, error) {
	body, err := adapter.Fetch(ctx, "summary", id)
	if err != nil {
		return nil, err //nolint:wrapcheck // The caller names the game.
	}
	game, err := livegame.ParseSummary(body)
	if err != nil {
		return nil, err //nolint:wrapcheck // The caller names the game.
	}
	return livestats.Lines(game) //nolint:wrapcheck // The caller names the game.
}
func invertIDs(byPlayer map[string]string) map[string]string {
	out := make(map[string]string, len(byPlayer))
	for player, id := range byPlayer {
		out[id] = player
	}
	return out
}

// A scoreboard outage must not disable the independent weekly raw-stat feed.
func (p *LiveStatsPoller) sleeperFallback(ctx context.Context, run LiveStatsRun, held LiveStatsHistory,
	season, week int, at time.Time) {
	lines := map[string]source.PlayerWeek{}
	fillLiveSleeper(ctx, run, held, []livegame.Game{{Season: season, Week: week, SeasonType: 2, Status: "in"}}, lines)
	if len(lines) == 0 {
		return
	}
	if err := held.SetLiveStats(ctx, season, week, at, source.Sleeper, livestats.Pending(), lines); err != nil {
		log.Printf("live stats: capture: %v", err)
		return
	}
	if run.Changed != nil {
		run.Changed(ctx)
	}
}

func (p *LiveStatsPoller) weekScope(season, week int) {
	if p.scope != [2]int{season, week} {
		p.finals = nil
		p.scope = [2]int{season, week}
	}
}

func (p *LiveStatsPoller) reportLines(season, week, players, games, ids int) {
	if state := fmt.Sprintf("%t/%d/%d", players > 0, season, week); state != p.said {
		p.said = state
		log.Printf("live stats: %d players from %d games, season %d week %d, %d ESPN ids held", players, games, season, week, ids)
	}
}

// LiveStatsInterval keeps the server and desktop on the same acquisition cadence.
func LiveStatsInterval(games []livegame.Game) time.Duration {
	if slices.ContainsFunc(games, func(g livegame.Game) bool { return g.Status == "in" }) {
		return liveStatsBusy
	}
	return liveStatsIdle
}

func (run LiveStatsRun) httpClient() *http.Client {
	if run.Client != nil {
		return run.Client
	}
	return &http.Client{Timeout: 10 * time.Second, Transport: run.Network}
}

//go:embed livegame_sources.json
var liveGameSources []byte

// LiveEndpoints is the checked-in ESPN endpoint set the live-game poller reads.
func LiveEndpoints() (livegame.Endpoints, error) {
	var endpoints livegame.Endpoints
	if err := json.Unmarshal(liveGameSources, &endpoints); err != nil {
		return livegame.Endpoints{}, fmt.Errorf("live game sources: %w", err)
	}
	if err := endpoints.Validate(); err != nil {
		return livegame.Endpoints{}, fmt.Errorf("live game sources: %w", err)
	}
	return endpoints, nil
}
