package serverhttp

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
)

func TestInvalidationPollFailureDoesNotAdvance(t *testing.T) {
	refused := errors.New("read refused")
	poll := invalidationPoll{head: 1, revision: 7,
		read: func(context.Context) (int64, error) { return 0, refused },
	}
	if changed, err := poll.changed(t.Context(), 2); changed || !errors.Is(err, refused) {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if poll.head != 1 || poll.revision != 7 {
		t.Fatal("failed read advanced poll")
	}
}

// TestInvalidationPollWakesOnDeadline: the clock passing the next public deadline wakes the device once
// with no new entry; a failed read does not consume it; an untimed league never wakes on the clock.
func TestInvalidationPollWakesOnDeadline(t *testing.T) {
	start := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	now, next, timed := start, start.Add(time.Hour), true
	head := int64(10)
	var readErr error
	poll := invalidationPoll{head: head, revision: 3, next: next,
		read:     func(context.Context) (int64, error) { return 3, readErr },
		deadline: func(context.Context) (time.Time, time.Time, bool) { return next, now, timed },
	}
	if changed, err := poll.changed(t.Context(), head); err != nil || changed {
		t.Fatalf("idle changed=%v err=%v", changed, err)
	}
	now, next = start.Add(time.Hour), start.Add(2*time.Hour)
	if changed, err := poll.changed(t.Context(), head); err != nil || !changed {
		t.Fatalf("deadline changed=%v err=%v", changed, err)
	}
	if changed, _ := poll.changed(t.Context(), head); changed {
		t.Fatal("one deadline wakes once")
	}
	now, next, head = start.Add(2*time.Hour), start.Add(3*time.Hour), head+1
	readErr = errors.New("read refused")
	if _, err := poll.changed(t.Context(), head); err == nil {
		t.Fatal("the read must fail")
	}
	readErr = nil
	if changed, err := poll.changed(t.Context(), head); err != nil || !changed {
		t.Fatalf("a failed read must not consume the deadline: changed=%v err=%v", changed, err)
	}
	now, timed = start.Add(4*time.Hour), false
	if changed, _ := poll.changed(t.Context(), head); !changed {
		t.Fatal("the passed deadline still wakes")
	}
	now = start.Add(5 * time.Hour)
	if changed, _ := poll.changed(t.Context(), head); changed {
		t.Fatal("an untimed league never wakes on the clock")
	}
}

func TestInvalidationCacheBuildsOncePerHeadAndOwner(t *testing.T) {
	at := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	records := []commissioner.Record{
		{
			Command:   commissioner.RawCommand{League: "league.a", Command: commissioner.NotePost, Effective: "now", Visibility: "league"},
			Principal: "commissioner",
			Receipt:   commissioner.Receipt{Entry: "e1", League: "league.a", Revision: 1, RecordedAt: at},
		},
	}
	var builds, loads atomic.Int64
	cache := newInvalidationCache()
	cache.buildSnapshot = func(recs []commissioner.Record, ts time.Time) *commissioner.RevisionSnapshot {
		builds.Add(1)
		return commissioner.NewRevisionSnapshot(recs, ts)
	}
	load := func(context.Context) ([]commissioner.Record, error) {
		loads.Add(1)
		return records, nil
	}

	const owners = 4
	const devicesPerOwner = 2
	var wg sync.WaitGroup
	revs := make([][]int64, owners)
	for o := range owners {
		revs[o] = make([]int64, devicesPerOwner)
	}
	for o := range owners {
		for d := range devicesPerOwner {
			wg.Add(1)
			go func(owner, dev int) {
				defer wg.Done()
				snap, _, ok, err := cache.get(t.Context(), "league.a", 1, at, nil, load)
				if err != nil || !ok {
					t.Errorf("owner %d dev %d: ok=%v err=%v", owner, dev, ok, err)
					return
				}
				principal := fmt.Sprintf("owner.%d", owner)
				revs[owner][dev] = snap.revisionFor(principal)
			}(o, d)
		}
	}
	wg.Wait()

	if loads.Load() != 1 || builds.Load() != 1 {
		t.Fatalf("head 1: loads=%d builds=%d, want 1 each", loads.Load(), builds.Load())
	}
	for o := range owners {
		if revs[o][0] == 0 || revs[o][0] != revs[o][1] {
			t.Fatalf("owner %d devices disagree: %v", o, revs[o])
		}
	}

	// Advancing head triggers exactly one more load/build.
	records = append(records, commissioner.Record{
		Command:   commissioner.RawCommand{League: "league.a", Command: commissioner.NotePost, Effective: "now", Visibility: "league"},
		Principal: "commissioner",
		Receipt:   commissioner.Receipt{Entry: "e2", League: "league.a", Revision: 2, RecordedAt: at},
	})
	snap, _, ok, err := cache.get(t.Context(), "league.a", 2, at, nil, load)
	if err != nil || !ok {
		t.Fatalf("head 2: ok=%v err=%v", ok, err)
	}
	if loads.Load() != 2 || builds.Load() != 2 {
		t.Fatalf("head 2: loads=%d builds=%d, want 2 each", loads.Load(), builds.Load())
	}
	if got := snap.revisionFor("owner.0"); got == revs[0][0] {
		t.Fatal("revision did not change after head advance")
	}
	if got := snap.revisionFor("owner.0"); got == 0 {
		t.Fatal("expected non-zero cached revision")
	}
}

// TestInvalidationCacheSurvivesAPanickedBuild: a build that panics fails its own caller and leaves the
// league's next stream able to build again.
func TestInvalidationCacheSurvivesAPanickedBuild(t *testing.T) {
	at := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	load := func(context.Context) ([]commissioner.Record, error) {
		return []commissioner.Record{{
			Command:   commissioner.RawCommand{League: "league.a", Command: commissioner.NotePost, Effective: "now", Visibility: "league"},
			Principal: "commissioner",
			Receipt:   commissioner.Receipt{Entry: "e1", League: "league.a", Revision: 1, RecordedAt: at},
		}}, nil
	}
	cache := newInvalidationCache()
	cache.buildSnapshot = func([]commissioner.Record, time.Time) *commissioner.RevisionSnapshot { panic("boom") }
	if _, _, _, err := cache.get(t.Context(), "league.a", 1, at, nil, load); err == nil {
		t.Fatal("a panicked build reported no error")
	}
	cache.buildSnapshot = commissioner.NewRevisionSnapshot
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if snap, _, ok, err := cache.get(ctx, "league.a", 1, at, nil, load); err != nil || !ok || snap == nil {
		t.Fatalf("league stayed blocked after a panicked build: ok=%v err=%v", ok, err)
	}
}

func TestInvalidationCacheRebuildsOnClockAdvanceEpoch(t *testing.T) {
	at := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	kickoffs := []time.Time{at.Add(30 * time.Minute)}
	var loads atomic.Int32
	load := func(context.Context) ([]commissioner.Record, error) {
		loads.Add(1)
		return []commissioner.Record{{
			Command:   commissioner.RawCommand{League: "league.a", Command: commissioner.NotePost, Effective: "now", Visibility: "league"},
			Principal: "commissioner",
			Receipt:   commissioner.Receipt{Entry: "e1", League: "league.a", Revision: 1, RecordedAt: at},
		}}, nil
	}
	cache := newInvalidationCache()
	if _, _, ok, err := cache.get(t.Context(), "league.a", 1, at, kickoffs, load); err != nil || !ok {
		t.Fatalf("initial get: ok=%v err=%v", ok, err)
	}
	if _, _, ok, err := cache.get(t.Context(), "league.a", 1, at.Add(10*time.Minute), kickoffs, load); err != nil || !ok {
		t.Fatalf("same-epoch get: ok=%v err=%v", ok, err)
	}
	if loads.Load() != 1 {
		t.Fatalf("loads before epoch advance = %d, want 1", loads.Load())
	}
	if _, _, ok, err := cache.get(t.Context(), "league.a", 1, at.Add(time.Hour), kickoffs, load); err != nil || !ok {
		t.Fatalf("post-kickoff get: ok=%v err=%v", ok, err)
	}
	if loads.Load() != 2 {
		t.Fatalf("loads after clock advance across kickoff = %d, want 2", loads.Load())
	}
}

func TestInvalidationCacheDropsOnLastStreamAndIgnoresLateBuild(t *testing.T) {
	at := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	records := []commissioner.Record{{
		Command:   commissioner.RawCommand{League: "league.a", Command: commissioner.NotePost, Effective: "now", Visibility: "league"},
		Principal: "commissioner",
		Receipt:   commissioner.Receipt{Entry: "e1", League: "league.a", Revision: 1, RecordedAt: at},
	}}
	budget := &streamBudget{devices: make(map[string]int), active: make(map[string]int)}
	cache := newInvalidationCache()
	if !budget.acquire("league.a", "dev1", 1) || !budget.acquire("league.a", "dev2", 1) {
		t.Fatal("acquire failed")
	}
	if _, _, ok, err := cache.get(t.Context(), "league.a", 1, at, nil, func(context.Context) ([]commissioner.Record, error) { return records, nil }); err != nil || !ok {
		t.Fatalf("initial get: ok=%v err=%v", ok, err)
	}
	if budget.release("league.a", "dev1") {
		t.Fatal("first release unexpectedly reported last stream")
	}
	if !budget.release("league.a", "dev2") {
		t.Fatal("second release did not report last stream")
	}
	cache.drop("league.a")
	cache.mu.Lock()
	remaining := len(cache.leagues)
	cache.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("cache.leagues after drop = %d, want 0", remaining)
	}

	started := make(chan struct{})
	releaseLoad := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, _, _, err := cache.get(t.Context(), "league.a", 2, at, nil, func(context.Context) ([]commissioner.Record, error) {
			close(started)
			<-releaseLoad
			return records, nil
		})
		done <- err
	}()
	<-started
	cache.drop("league.a")
	close(releaseLoad)
	if err := <-done; err != nil {
		t.Fatalf("in-flight get failed: %v", err)
	}
	cache.mu.Lock()
	remaining = len(cache.leagues)
	cache.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("late build re-inserted into dropped cache: len=%d, want 0", remaining)
	}
}

func TestInvalidationCacheServesLaggingReadsFromNewerSnapshot(t *testing.T) {
	at := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	var loads atomic.Int32
	load := func(context.Context) ([]commissioner.Record, error) {
		loads.Add(1)
		return []commissioner.Record{{
			Command:   commissioner.RawCommand{League: "league.a", Command: commissioner.NotePost, Effective: "now", Visibility: "league"},
			Principal: "commissioner",
			Receipt:   commissioner.Receipt{Entry: "e2", League: "league.a", Revision: 5, RecordedAt: at},
		}}, nil
	}
	cache := newInvalidationCache()
	if snap, _, ok, err := cache.get(t.Context(), "league.a", 5, at, nil, load); err != nil || !ok || snap.head != 5 {
		t.Fatalf("initial get at head 5: ok=%v err=%v", ok, err)
	}
	for range 10 {
		snap, _, ok, err := cache.get(t.Context(), "league.a", 4, at, nil, load)
		if err != nil || !ok || snap.head != 5 {
			t.Fatalf("lagging get at head 4: snap=%+v ok=%v err=%v", snap, ok, err)
		}
	}
	if loads.Load() != 1 {
		t.Fatalf("loads for head 5 + 10 lagging reads at head 4 = %d, want 1", loads.Load())
	}
}
