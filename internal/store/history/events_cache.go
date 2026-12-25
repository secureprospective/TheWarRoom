package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/deepclone"
)

// maxCachedEvents bounds the decoded whole-stream events held across all streams.
const maxCachedEvents = 100_000

type eventStreamKey struct{ league, stream string }

// eventRevision is one stream's decoded prefix; callers receive deep copies.
type eventRevision struct {
	revision int64
	lastID   string
	events   []LeagueEvent
}

// wholeStream serves Events(ctx, league, stream, 0). Commissioner events share s.records
// instead of keeping a second decoded ledger in s.events; non-commissioner streams cache
// their decoded prefix in s.events so background polls avoid re-decoding unchanged streams.
func (s *Store) wholeStream(ctx context.Context, league, stream string) ([]LeagueEvent, error) {
	if stream == commissioner.Stream {
		return s.cachedCommissionerEvents(ctx, league)
	}
	key := eventStreamKey{league, stream}
	// The lock guards only the map: the database reads run outside it, so one slow reader does not hold up
	// the others. Held events are never changed in place (the tail goes onto a clipped copy).
	s.eventsMu.Lock()
	seen := s.events[key]
	s.eventsMu.Unlock()
	hit := seen
	if hit.revision > 0 && !s.prefixHeld(ctx, key, hit) {
		hit = eventRevision{}
	}
	tail, err := s.eventsAfter(ctx, league, stream, hit.revision)
	if err != nil {
		return nil, err
	}
	if len(tail) == 0 && hit.revision > 0 {
		return deepclone.Of(hit.events), nil
	}
	hit.events = append(slices.Clip(hit.events), tail...)
	if n := len(hit.events); n > 0 {
		hit.revision, hit.lastID = hit.events[n-1].Revision, hit.events[n-1].ID
	}
	s.eventsMu.Lock()
	// Another reader may have held a newer copy meanwhile; keep it rather than going back.
	if now := s.events[key]; now.revision == seen.revision && now.lastID == seen.lastID {
		s.cacheEvents(key, hit)
	}
	s.eventsMu.Unlock()
	return deepclone.Of(hit.events), nil
}

// prefixHeld reports whether the held newest entry is still the stream's entry at that revision,
// so a replaced or restored database drops the held prefix. A failed check also drops it.
func (s *Store) prefixHeld(ctx context.Context, key eventStreamKey, hit eventRevision) bool {
	var id string
	err := s.pools.Read().QueryRowContext(ctx, `SELECT id FROM league_event WHERE league=? AND stream=? AND revision=?`,
		key.league, key.stream, hit.revision).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false
	}
	return err == nil && id == hit.lastID
}

// cacheEvents runs under eventsMu; oversized streams are still read, just not held.
func (s *Store) cacheEvents(key eventStreamKey, hit eventRevision) {
	delete(s.events, key)
	if hit.revision == 0 || len(hit.events) > maxCachedEvents {
		return
	}
	held := len(hit.events)
	for _, other := range s.events {
		held += len(other.events)
	}
	if held > maxCachedEvents {
		clear(s.events)
	}
	if s.events == nil {
		s.events = map[eventStreamKey]eventRevision{}
	}
	s.events[key] = hit
}

func (s *Store) cachedCommissionerEvents(ctx context.Context, league string) ([]LeagueEvent, error) {
	tx, err := s.pools.Read().BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("read league events: %w", err)
	}
	entry, err := s.cachedTransactionEntry(ctx, tx, league)
	_ = tx.Rollback()
	var cacheErr commissionerCacheError
	if errors.As(err, &cacheErr) {
		return s.eventsAfter(ctx, league, commissioner.Stream, 0)
	}
	if err != nil {
		return nil, err
	}
	if len(entry.records) == 0 {
		return []LeagueEvent{}, nil
	}
	if len(entry.meta) != len(entry.records) {
		return s.eventsAfter(ctx, league, commissioner.Stream, 0)
	}
	out := make([]LeagueEvent, len(entry.records))
	for i, r := range entry.records {
		m := entry.meta[i]
		clean := commissioner.Record{
			CommandVersion:    r.CommandVersion,
			TokenAuditID:      r.TokenAuditID,
			GeneratedSchedule: r.GeneratedSchedule,
			Before:            r.Before,
			Command:           r.Command,
			Principal:         r.Principal,
			Role:              r.Role,
			Gravity:           r.Gravity,
			Canonical:         r.Canonical,
			Receipt:           r.Receipt,
		}
		rec := deepclone.Of(clean)
		out[i] = LeagueEvent{
			ID:          rec.Receipt.Entry,
			League:      rec.Command.League,
			Stream:      commissioner.Stream,
			Revision:    rec.Receipt.Revision,
			EffectiveAt: m.effectiveAt,
			RecordedAt:  rec.Receipt.RecordedAt,
			Actor:       rec.Principal,
			Scope:       rec.Command.Visibility,
			Kind:        m.kind,
			Payload: EventPayload{
				Version:      m.version,
				Commissioner: &rec,
				MoneyCents:   deepclone.Of(m.moneyCents),
				Details:      deepclone.Of(m.details),
			},
			InputHash:     m.inputHash,
			CorrelationID: m.correlationID,
			Supersedes:    m.supersedes,
		}
	}
	return out, nil
}
