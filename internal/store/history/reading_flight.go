package history

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/deepclone"
	"github.com/secureprospective/TheWarRoom/internal/flight"
)

type readingFlights = flight.Group[string, any]

// shareReading runs read once for every concurrent caller with the same kind, args and viewer.
func shareReading[T any](ctx context.Context, f *readingFlights, kind, args string,
	read func(context.Context) (T, error)) (T, error) {
	view, ok := commissioner.ReadingViewKey(ctx)
	if !ok {
		return read(ctx)
	}
	key := kind + "\x00" + args + "\x00" + view
	val, _, err := f.Do(ctx, key, func(v any) any {
		typed, _ := v.(T)
		return deepclone.Of(typed)
	}, func(c context.Context) (any, error) {
		return read(c)
	})
	if err != nil {
		var zero T
		return zero, fmt.Errorf("reading %s: %w", kind, err)
	}
	typed, _ := val.(T)
	return typed, nil
}

// oddsArgs names an odds reading's arguments, including every value it is given.
func oddsArgs(league string, season int, values commissioner.OddsValues) string {
	body, err := json.Marshal(values)
	if err != nil {
		return fmt.Sprintf("%s|%d|unkeyed:%p", league, season, &values) // never shared
	}
	sum := sha256.Sum256(body)
	return fmt.Sprintf("%s|%d|%x", league, season, sum)
}

// recordsMark names a slice of ledger records by its length and its last entry, which is enough because
// the ledger is append-only and the records are read through one instant.
func recordsMark(records []commissioner.Record) string {
	if len(records) == 0 {
		return "0"
	}
	return fmt.Sprintf("%d:%s", len(records), records[len(records)-1].Receipt.Entry)
}

// recordsMarkFor names the league's ledger as it stands, so a reading started before a write is never
// joined by a caller that reads after it.
func (s *Store) recordsMarkFor(ctx context.Context, league string) (string, error) {
	records, err := s.nativeRecords(ctx, league)
	if err != nil {
		return "", err
	}
	return recordsMark(records), nil
}
