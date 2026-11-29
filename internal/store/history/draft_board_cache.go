package history

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/fantasyscore/source"
)

// draftBoardCache holds each player's depth chart spot and last-season stat line once worked out, so
// a draft reading after a pick only filters what is held instead of rescoring every week of every
// player. It is keyed by everything those lines are read from: the draft season, the held depth
// charts, the held weekly stats file and the league's scoring rules. Any change starts it afresh.
type draftBoardCache struct {
	mu      sync.Mutex
	key     string
	season  int
	players map[string]draftBoardLine
}

type draftBoardLine struct {
	depth *commissioner.DraftDepth
	stats *commissioner.DraftStats
}

// draftBoardFacts is draftDepth and draftSeasonStats for available, worked out only for players this
// cache does not yet hold.
func (s *Store) draftBoardFacts(ctx context.Context, records []commissioner.Record, season int,
	available []commissioner.DraftPlayer) (map[string]commissioner.DraftDepth, int,
	map[string]commissioner.DraftStats) {
	key, ok := s.draftBoardKey(ctx, records, season)
	if !ok { // no stable key: work it out directly, as before
		depth := s.draftDepth(ctx, season, available)
		statsSeason, stats := s.draftSeasonStats(ctx, records, season, available)
		return depth, statsSeason, stats
	}
	c := &s.boardCache
	c.mu.Lock()
	if c.key != key {
		c.key, c.season, c.players = key, 0, map[string]draftBoardLine{}
	}
	var missing []commissioner.DraftPlayer
	for _, p := range available {
		if _, held := c.players[boardLineID(p)]; !held {
			missing = append(missing, p)
		}
	}
	c.mu.Unlock()
	if len(missing) > 0 {
		depth := s.draftDepth(ctx, season, missing)
		statsSeason, stats := s.draftSeasonStats(ctx, records, season, missing)
		c.mu.Lock()
		if c.key == key {
			if statsSeason != 0 {
				c.season = statsSeason
			}
			for _, p := range missing {
				line := draftBoardLine{}
				if d, ok := depth[p.ID]; ok {
					line.depth = &d
				}
				if st, ok := stats[p.ID]; ok {
					line.stats = &st
				}
				c.players[boardLineID(p)] = line
			}
		}
		c.mu.Unlock()
	}
	return c.collect(available)
}

func (c *draftBoardCache) collect(available []commissioner.DraftPlayer) (map[string]commissioner.DraftDepth,
	int, map[string]commissioner.DraftStats) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var depth map[string]commissioner.DraftDepth
	var stats map[string]commissioner.DraftStats
	for _, p := range available {
		line := c.players[boardLineID(p)]
		if line.depth != nil {
			if depth == nil {
				depth = map[string]commissioner.DraftDepth{}
			}
			depth[p.ID] = *line.depth
		}
		if line.stats != nil {
			if stats == nil {
				stats = map[string]commissioner.DraftStats{}
			}
			stats[p.ID] = *line.stats
		}
	}
	if stats == nil {
		return depth, 0, nil
	}
	return depth, c.season, stats
}

// A player's lines depend on his listed position (depth tiebreak, scoring position), so a position
// change is a new line.
func boardLineID(p commissioner.DraftPlayer) string { return p.ID + "|" + p.Position }

func (s *Store) draftBoardKey(ctx context.Context, records []commissioner.Record,
	season int) (string, bool) {
	parts := []any{season}
	for _, sn := range []int{season, season - 1} {
		count, newest, err := s.ArchiveMark(ctx, source.DepthHistoryURL(sn))
		if err != nil {
			return "", false
		}
		parts = append(parts, count, newest)
	}
	entry, err := s.cachedHeldSeason(ctx, season-1)
	if err != nil {
		return "", false
	}
	held := ""
	if entry != nil {
		held = fmt.Sprintf("%p", entry)
	}
	rules, rulesErr := commissioner.RulesInForce(records, season, s.now())
	scoring, err := json.Marshal(rules.Scoring)
	if err != nil {
		return "", false
	}
	parts = append(parts, held, rulesErr == nil, string(scoring))
	raw, err := json.Marshal(parts)
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), true
}
