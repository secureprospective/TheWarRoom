// Package flight coalesces concurrent in-flight operations that share a key.
package flight

import (
	"context"
	"fmt"
	"sync"
)

// Group joins concurrent identical operations onto the one already in flight. Nothing is retained
// once an operation completes: this is in-flight dedup only, so a later caller runs afresh.
type Group[K comparable, V any] struct {
	mu      sync.Mutex
	flights map[K]*call[V]
}

type call[V any] struct {
	done      chan struct{}
	val       V
	leaderVal V
	err       error
	waiters   int
	cancel    context.CancelFunc
}

// Do runs read once for every concurrent caller with the same key. The caller that started the
// flight receives a private copy when joiners exist; each joiner receives clone(val) when clone
// is non-nil. The flight is detached from any single caller's cancellation and is cancelled only
// when every waiting caller has gone.
func (g *Group[K, V]) Do(ctx context.Context, key K, clone func(V) V,
	read func(context.Context) (V, error),
) (V, bool, error) {
	g.mu.Lock()
	if g.flights == nil {
		g.flights = map[K]*call[V]{}
	}
	fl, joined := g.flights[key]
	if !joined {
		fctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		fl = &call[V]{done: make(chan struct{}), cancel: cancel}
		g.flights[key] = fl
		go g.fly(fctx, key, fl, clone, read)
	}
	fl.waiters++
	g.mu.Unlock()

	var zero V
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

// Waiters returns the total number of callers currently waiting on an in-flight operation.
func (g *Group[K, V]) Waiters() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, fl := range g.flights {
		n += fl.waiters
	}
	return n
}

func (g *Group[K, V]) fly(ctx context.Context, key K, fl *call[V], clone func(V) V,
	read func(context.Context) (V, error),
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
