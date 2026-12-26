package commissioner

import (
	"maps"
	"slices"
	"sync"

	"github.com/secureprospective/TheWarRoom/internal/governance"
)

// replayKey includes every input to compensation replay, including draft restores.
// It deliberately excludes payloads read by the other domain folds.
type replayKey struct {
	entry, command, principal, name, target, correction, restore string
	revision                                                     int64
	season                                                       int
	startup                                                      bool
}

func replayKeyFor(r Record) replayKey {
	k := replayKey{entry: r.Receipt.Entry, revision: r.Receipt.Revision, command: r.Command.Command,
		principal: r.Principal, name: r.Command.Args.Name, target: r.Command.Args.Entry}
	if c := r.Command.Args.Correction; c != nil {
		k.correction = c.Entry
	}
	if d := r.Command.Args.Draft; d != nil {
		k.season, k.startup = d.Season, d.Startup
		if d.Act != nil {
			k.restore = d.Act.To
		}
	}
	return k
}

type replayMemo struct {
	keys       []replayKey
	projection Projection
}

// governanceCache holds people-state folds for one held revision. It is separate from replayMemo so it
// survives WithoutClosedBooks (verified identities strip the projection memo); keys and canonical
// requests revalidate it on every use.
type governanceCache struct {
	keys      []replayKey
	canonical []string

	mu      sync.Mutex
	views   map[governanceMemoKey]*governanceEntry
	atViews map[governanceAtKey]*governanceEntry

	assets  assetsCache
	epochs  readingEpochs
	rules   *rulesCache
	names   namesCache
	lineups lineupsCache
	scores  scoresCache
}

// ruleRelevantRecord reports whether a ledger command can change RulesInForce, RolloverInstants, or countedShape.
func ruleRelevantRecord(r Record) bool {
	switch r.Command.Command {
	case Create, NativeSeed, Cutover, SeasonRollover, RulesSet, ContractActionSet,
		WindowSet, WindowMove, WindowRemove, DraftOrderPattern, DraftOrderTiebreak,
		Revert, CorrectTransaction, DraftRevert:
		return true
	}
	return false
}

// governanceMemoKey separates policy views: verified identities and closed books change the fold.
type governanceMemoKey struct {
	principals string
	books      *closedBooks
}

type governanceAtKey struct {
	principals string
	books      *closedBooks
	cut        int
}

// maxGovernanceViews bounds the policy views held per revision; a held revision rarely sees more than two.
const maxGovernanceViews = 8

type governanceEntry struct {
	load func() (governance.State, error)
}

type lineupScopeKey struct {
	franchise string
	season    int
	week      int
}

type lineupsCache struct {
	mu     sync.Mutex
	loadFn func() (map[lineupScopeKey]RecordedLineup, error)
}

type scoresCache struct {
	mu     sync.Mutex
	loadFn func() *scoreIndex
}

func readOnlyActive(records []Record, memo *governanceCache) map[string]bool {
	if len(records) > 0 && records[0].replay != nil &&
		len(records[0].replay.keys) == len(memo.keys) &&
		&records[0].replay.keys[0] == &memo.keys[0] {
		return records[0].replay.projection.Active
	}
	return Replay(records).Active
}

func foldLineups(records []Record, memo *governanceCache) (map[lineupScopeKey]RecordedLineup, error) {
	active := readOnlyActive(records, memo)
	by := map[lineupScopeKey]RecordedLineup{}
	for _, r := range records {
		if !isLineupCommand(r.Command.Command) {
			continue
		}
		change, err := DecodeLineupChange(r.Command.Args, r.Command.Command)
		if err != nil {
			return nil, err
		}
		if !active[r.Receipt.Entry] {
			continue
		}
		corrected := r.Command.Command == LineupCorrect
		by[lineupScopeKey{change.Franchise, change.Season, change.Week}] = RecordedLineup{
			Starters:  slices.Clone(change.Starters),
			Entry:     r.Receipt.Entry,
			By:        r.Principal,
			Corrected: corrected,
			Synced:    corrected && isSyncedLineupRequest(r.Command.Request),
			Reason:    r.Command.Reason,
			At:        r.Receipt.RecordedAt,
		}
	}
	return by, nil
}

func (c *lineupsCache) load(records []Record, memo *governanceCache) (map[lineupScopeKey]RecordedLineup, error) {
	c.mu.Lock()
	if c.loadFn == nil {
		snap := slices.Clone(records)
		c.loadFn = sync.OnceValues(func() (map[lineupScopeKey]RecordedLineup, error) {
			return foldLineups(snap, memo)
		})
	}
	fn := c.loadFn
	c.mu.Unlock()
	return fn()
}

func (c *scoresCache) load(records []Record) *scoreIndex {
	c.mu.Lock()
	if c.loadFn == nil {
		snap := slices.Clone(records)
		c.loadFn = sync.OnceValue(func() *scoreIndex {
			return newScoreIndex(snap)
		})
	}
	fn := c.loadFn
	c.mu.Unlock()
	return fn()
}

// WithReplayCache attaches a memory-only projection to an independently owned outer slice.
// The store bounds retained revisions; edited, truncated or extended copies replay normally.
func WithReplayCache(records []Record) []Record {
	return buildReplayCache(nil, records)
}

// ExtendReplayCache builds a replay cache for records, reusing prior's rulesCache when records
// extends prior with no rule-relevant entries appended.
func ExtendReplayCache(prior, records []Record) []Record {
	return buildReplayCache(prior, records)
}

func buildReplayCache(prior, records []Record) []Record {
	out := slices.Clone(records)
	if len(out) == 0 {
		return out
	}
	out[0].replay = nil
	out[0].govern = nil
	memo := &replayMemo{keys: make([]replayKey, len(out)), projection: Replay(out)}
	gov := &governanceCache{keys: memo.keys, canonical: make([]string, len(out)), rules: &rulesCache{}}
	for i, r := range out {
		memo.keys[i] = replayKeyFor(r)
		gov.canonical[i] = r.Canonical
	}
	if len(prior) > 0 && len(out) >= len(prior) {
		if priorMemo := memoFor(prior); priorMemo != nil && priorMemo.rules != nil &&
			memoMatchesPrefix(out, priorMemo) && !slices.ContainsFunc(out[len(prior):], ruleRelevantRecord) {
			gov.rules = priorMemo.rules
		}
	}
	out[0].replay, out[0].govern = memo, gov
	return out
}

func memoMatchesPrefix(records []Record, memo *governanceCache) bool {
	if memo == nil || len(records) < len(memo.keys) {
		return false
	}
	for i, k := range memo.keys {
		if replayKeyFor(records[i]) != k || records[i].Canonical != memo.canonical[i] {
			return false
		}
	}
	return true
}

func cachedReplay(records []Record) (Projection, bool) {
	if len(records) == 0 {
		return Projection{}, false
	}
	memo := records[0].replay
	if memo == nil || len(records) != len(memo.keys) {
		return Projection{}, false
	}
	for i, r := range records {
		if replayKeyFor(r) != memo.keys[i] {
			return Projection{}, false
		}
	}
	p := memo.projection
	p.Active = maps.Clone(p.Active)
	return p, true
}

// cachedTrialReplay answers a priced proposal: a held, cached ledger with one proposed statistics decision
// appended. That record is active, reverses nothing and restores no draft, so the replay is the held
// projection plus that entry (TestTrialReplayMatchesFullReplay).
func cachedTrialReplay(records []Record) (Projection, bool) {
	n := len(records)
	if n < 2 || !proposedStatDecision(records) || records[0].replay == nil || len(records[0].replay.keys) != n-1 {
		return Projection{}, false
	}
	p, ok := cachedReplay(records[:n-1])
	if !ok {
		return Projection{}, false
	}
	p.Active[records[n-1].Receipt.Entry] = true
	return p, true
}

// memoFor returns the memo only when records are exactly the revision it was built from, payloads included
// (Canonical is the recorded request, so it covers every argument a fold reads).
func memoFor(records []Record) *governanceCache {
	if len(records) == 0 {
		return nil
	}
	memo := records[0].govern
	if memo == nil || len(records) != len(memo.keys) || !memoMatchesPrefix(records, memo) {
		return nil
	}
	return memo
}

// memoForPrefix returns memo and the matched prefix length when records equals or extends the memo's revision.
func memoForPrefix(records []Record) (*governanceCache, int) {
	if len(records) == 0 {
		return nil, 0
	}
	memo := records[0].govern
	if memo == nil || !memoMatchesPrefix(records, memo) {
		return nil, 0
	}
	return memo, len(memo.keys)
}

// cachedGovernance folds people state once per held ledger revision and policy view. State is
// value-immutable to callers (Apply clones), so the same result is shared.
func cachedGovernance(records []Record, fold func([]Record) (governance.State, error)) (governance.State, error) {
	memo := memoFor(records)
	if memo == nil {
		return fold(records)
	}
	key := governanceMemoKey{principals: records[0].principals.Key(), books: records[0].books}
	memo.mu.Lock()
	entry, ok := memo.views[key]
	if !ok {
		if memo.views == nil || len(memo.views) >= maxGovernanceViews {
			memo.views = map[governanceMemoKey]*governanceEntry{}
		}
		snap := slices.Clone(records)
		entry = &governanceEntry{load: sync.OnceValues(func() (governance.State, error) {
			return fold(snap)
		})}
		memo.views[key] = entry
	}
	memo.mu.Unlock()
	return entry.load()
}

func cachedGovernanceAt(records []Record, cut int, memo *governanceCache, fold func([]Record) (governance.State, error)) (governance.State, error) {
	key := governanceAtKey{principals: records[0].principals.Key(), books: records[0].books, cut: cut}
	memo.mu.Lock()
	entry, ok := memo.atViews[key]
	if !ok {
		if memo.atViews == nil || len(memo.atViews) >= maxGovernanceViews {
			memo.atViews = map[governanceAtKey]*governanceEntry{}
		}
		prefix := slices.Clone(records[:cut:cut])
		entry = &governanceEntry{load: sync.OnceValues(func() (governance.State, error) {
			return fold(prefix)
		})}
		memo.atViews[key] = entry
	}
	memo.mu.Unlock()
	return entry.load()
}
