package flight

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestGroupJoinsAndClonesConcurrentCallers(t *testing.T) {
	var g Group[string, []int]
	var runs atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	var wg sync.WaitGroup
	results := make([][]int, 2)
	joined := make([]bool, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() {
			results[i], joined[i], errs[i] = g.Do(t.Context(), "k", slices.Clone, func(context.Context) ([]int, error) {
				if runs.Add(1) == 1 {
					close(started)
				}
				<-release
				return []int{1, 2, 3}, nil
			})
		})
	}
	<-started
	time.Sleep(15 * time.Millisecond)
	close(release)
	wg.Wait()

	if runs.Load() != 1 {
		t.Fatalf("runs = %d, want 1", runs.Load())
	}
	for i := range 2 {
		if errs[i] != nil {
			t.Fatalf("caller %d err = %v", i, errs[i])
		}
	}
	if joined[0] == joined[1] {
		t.Fatalf("joined = %v, want one leader and one joiner", joined)
	}
	results[0][0] = 99
	if results[1][0] != 1 {
		t.Fatalf("joiner saw leader mutation: %v", results[1])
	}
}

func TestGroupCancelsOnlyWhenAllWaitersCancel(t *testing.T) {
	var g Group[string, string]
	started := make(chan struct{})
	release := make(chan struct{})
	ctx1, cancel1 := context.WithCancel(t.Context())
	defer cancel1()

	err1 := make(chan error, 1)
	res2 := make(chan string, 1)
	err2 := make(chan error, 1)

	go func() {
		_, _, err := g.Do(ctx1, "k", nil, func(ctx context.Context) (string, error) {
			close(started)
			select {
			case <-release:
				return "ok", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		})
		err1 <- err
	}()
	<-started

	go func() {
		v, _, err := g.Do(t.Context(), "k", nil, func(context.Context) (string, error) {
			return "unexpected", nil
		})
		res2 <- v
		err2 <- err
	}()
	time.Sleep(15 * time.Millisecond)
	cancel1()
	if err := <-err1; !errors.Is(err, context.Canceled) {
		t.Fatalf("caller 1 err = %v, want context.Canceled", err)
	}
	close(release)
	if err := <-err2; err != nil {
		t.Fatalf("caller 2 err = %v", err)
	}
	if got := <-res2; got != "ok" {
		t.Fatalf("caller 2 got %q, want ok", got)
	}

	ctx3, cancel3 := context.WithCancel(t.Context())
	flightCanceled := make(chan struct{})
	started3 := make(chan struct{})
	err3 := make(chan error, 1)
	go func() {
		_, _, err := g.Do(ctx3, "k2", nil, func(ctx context.Context) (string, error) {
			close(started3)
			<-ctx.Done()
			close(flightCanceled)
			return "", ctx.Err()
		})
		err3 <- err
	}()
	<-started3
	cancel3()
	if err := <-err3; !errors.Is(err, context.Canceled) {
		t.Fatalf("caller 3 err = %v, want context.Canceled", err)
	}
	select {
	case <-flightCanceled:
	case <-time.After(time.Second):
		t.Fatal("flight context was not cancelled after sole waiter left")
	}
}

func TestGroupRecoversPanicAndClosesDone(t *testing.T) {
	var g Group[string, int]
	_, _, err := g.Do(t.Context(), "boom", nil, func(context.Context) (int, error) {
		panic("kaboom")
	})
	if err == nil || !strings.Contains(err.Error(), "kaboom") {
		t.Fatalf("err = %v, want panic message", err)
	}
	got, _, err := g.Do(t.Context(), "boom", nil, func(context.Context) (int, error) {
		return 7, nil
	})
	if err != nil || got != 7 {
		t.Fatalf("follow-up got (%d, %v), want (7, nil)", got, err)
	}
}

func TestGroupGivesLeaderPrivateCopyWhenShared(t *testing.T) {
	var g Group[string, []int]
	shared := []int{1, 2, 3}
	started := make(chan struct{})
	release := make(chan struct{})

	var wg sync.WaitGroup
	results := make([][]int, 2)
	joined := make([]bool, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() {
			results[i], joined[i], errs[i] = g.Do(t.Context(), "k", slices.Clone, func(context.Context) ([]int, error) {
				close(started)
				<-release
				return shared, nil
			})
		})
	}
	<-started
	deadline := time.Now().Add(time.Second)
	for g.Waiters() < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := g.Waiters(); got != 2 {
		close(release)
		wg.Wait()
		t.Fatalf("waiters = %d, want 2", got)
	}
	close(release)
	wg.Wait()

	leaderIdx, joinerIdx := 0, 1
	if joined[0] {
		leaderIdx, joinerIdx = 1, 0
	}
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("errs = %v", errs)
	}
	if joined[leaderIdx] || !joined[joinerIdx] {
		t.Fatalf("joined = %v, want one leader and one joiner", joined)
	}
	results[leaderIdx][0] = 99
	if shared[0] != 1 || results[joinerIdx][0] != 1 {
		t.Fatalf("leader mutation leaked: shared=%v joiner=%v", shared, results[joinerIdx])
	}
	results[joinerIdx][1] = 88
	if shared[1] != 2 || results[leaderIdx][1] != 2 {
		t.Fatalf("joiner mutation leaked: shared=%v leader=%v", shared, results[leaderIdx])
	}
}
