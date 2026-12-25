package history

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/deepclone"
)

// flightGroup joins concurrent identical operations onto the one already in flight. Nothing is kept once
// an operation completes: this is in-flight dedup only, so a later caller runs afresh.
type flightGroup[K comparable, T any] struct {
	mu      sync.Mutex
	flights map[K]*flight[T]
}

type flight[T any] struct {
	done      chan struct{}
	val       T
	leaderVal T
	err       error
	waiters   int
	cancel    context.CancelFunc
}

// do runs read once for every concurrent caller with the same key. The caller that started the flight gets
// a private copy when joiners exist; each joiner gets clone(val) when clone is non-nil. The flight is
// detached from any one caller's cancellation and is cancelled only when every waiting caller has gone.
func (g *flightGroup[K, T]) do(ctx context.Context, key K, clone func(T) T,
	read func(context.Context) (T, error),
) (T, bool, error) {
	g.mu.Lock()
	if g.flights == nil {
		g.flights = map[K]*flight[T]{}
	}
	fl, joined := g.flights[key]
	if !joined {
		fctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		fl = &flight[T]{done: make(chan struct{}), cancel: cancel}
		g.flights[key] = fl
		go g.fly(fctx, key, fl, clone, read)
	}
	fl.waiters++
	g.mu.Unlock()

	var zero T
	select {
	case <-fl.done:
		if fl.err != nil {
			return zero, joined, fl.err
		}
		if joined && clone != nil {
			return clone(fl.val), true, nil
		}
		return fl.leaderVal, joined, nil
	case <-ctx.Done():
		g.mu.Lock()
		fl.waiters--
		if fl.waiters == 0 {
			fl.cancel()
			if g.flights[key] == fl {
				delete(g.flights, key)
			}
		}
		g.mu.Unlock()
		return zero, joined, fmt.Errorf("flight: %w", ctx.Err())
	}
}

func (g *flightGroup[K, T]) fly(ctx context.Context, key K, fl *flight[T], clone func(T) T,
	read func(context.Context) (T, error),
) {
	defer close(fl.done)
	defer fl.cancel()
	defer func() {
		if r := recover(); r != nil {
			fl.err = fmt.Errorf("flight panicked: %v", r)
		}
		g.mu.Lock()
		waiters := fl.waiters
		if g.flights[key] == fl {
			delete(g.flights, key)
		}
		g.mu.Unlock()
		if fl.err == nil && waiters > 1 && clone != nil {
			fl.leaderVal = clone(fl.val)
		} else {
			fl.leaderVal = fl.val
		}
	}()
	fl.val, fl.err = read(ctx)
}

type readingFlights = flightGroup[string, any]

// shareReading runs read once for every concurrent caller with the same kind, args and viewer.
func shareReading[T any](ctx context.Context, f *readingFlights, kind, args string,
	read func(context.Context) (T, error)) (T, error) {
	view, ok := commissioner.ReadingViewKey(ctx)
	if !ok {
		return read(ctx)
	}
	key := kind + "\x00" + args + "\x00" + view
	val, _, err := f.do(ctx, key, func(v any) any {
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
