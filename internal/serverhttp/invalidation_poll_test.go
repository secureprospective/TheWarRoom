package serverhttp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // Independent RFC 6238 test code.
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/accounts"
	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/db"
	"github.com/secureprospective/TheWarRoom/internal/leagueservice"
	"github.com/secureprospective/TheWarRoom/internal/measures"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
	accountstore "github.com/secureprospective/TheWarRoom/internal/store/accounts"
	"github.com/secureprospective/TheWarRoom/internal/store/history"
	"github.com/secureprospective/TheWarRoom/tools/hostedfixture"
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

func testHandlerTOTP(t *testing.T, seed string, at time.Time) string {
	t.Helper()
	decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(seed)
	if err != nil {
		t.Fatal(err)
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(at.Unix()/30)) //nolint:gosec // Positive test time.
	mac := hmac.New(sha1.New, decoded)
	_, _ = mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[offset:offset+4])&0x7fffffff)%1000000)
}

func TestInvalidationHandlerDropsCacheOnLastStreamCloseAndRefusal(t *testing.T) {
	ctx := t.Context()
	pools, err := db.Open(ctx, filepath.Join(t.TempDir(), "server.db"), history.SchemaVersion())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	store := history.New(pools, &measures.Registry{})
	if err := store.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	creds := accountstore.New(pools)
	passwords := accounts.New(creds)
	rawCreds := accounts.RawCredentials{Username: "commissioner", Password: "private-password"}
	principal, err := hostedfixture.Bootstrap(ctx, creds, rawCreds)
	if err != nil {
		t.Fatal(err)
	}
	if err := hostedfixture.CreateLeague(ctx, store, principal); err != nil {
		t.Fatal(err)
	}
	var clock atomic.Int64
	clock.Store(time.Now().UTC().UnixNano())
	now := func() time.Time { return time.Unix(0, clock.Load()).UTC() }
	creds.SetClock(now)
	store.SetClock(now)
	sessions := accounts.NewSessions(passwords, creds)
	totp, err := accounts.NewTOTP(passwords, creds, bytes.Repeat([]byte{19}, 32))
	if err != nil {
		t.Fatal(err)
	}
	worker := leagueservice.NewDueWorker(history.NewOneFile(store), func() nativecheck.Facts { return nil }, nil)
	h := Hosted{
		Publisher: NewPublisher(),
		Store:     store,
		Leagues:   history.NewOneFile(store),
		Sessions:  sessions,
		TOTP:      totp,
		Worker:    worker,
	}
	cache := newInvalidationCache()
	srv := httptest.NewTLSServer(h.invalidationHandlerWithCache(http.NotFoundHandler(), cache))
	t.Cleanup(srv.Close)

	cacheLen := func() int {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		return len(cache.leagues)
	}
	waitEmpty := func(label string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if cacheLen() == 0 {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("%s: cache.leagues len = %d, want 0", label, cacheLen())
	}
	open := func(bearer, proof string, wantStatus int) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+InvalidationPath, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-TWR-League", "native.hosted")
		req.Header.Set("Authorization", "Bearer "+bearer)
		if proof != "" {
			req.Header.Set("X-TWR-Recent-Auth", proof)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != wantStatus {
			_ = resp.Body.Close()
			t.Fatalf("status = %d, want %d", resp.StatusCode, wantStatus)
		}
		return resp
	}
	readInitial := func(resp *http.Response) {
		t.Helper()
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			if scanner.Text() == "" {
				return
			}
		}
		t.Fatalf("stream ended before initial frame (err=%v)", scanner.Err())
	}

	session, err := sessions.Login(ctx, rawCreds, "dev")
	if err != nil {
		t.Fatal(err)
	}
	// Sub-case 1 (S8-4 #1): real stream open/close drops cache only when last stream closes.
	r1 := open(session.Bearer, "", http.StatusOK)
	readInitial(r1)
	if cacheLen() != 1 {
		_ = r1.Body.Close()
		t.Fatalf("after stream 1 open: cacheLen = %d, want 1", cacheLen())
	}
	r2 := open(session.Bearer, "", http.StatusOK)
	readInitial(r2)
	_ = r1.Body.Close()
	time.Sleep(100 * time.Millisecond)
	if cacheLen() != 1 {
		_ = r2.Body.Close()
		t.Fatalf("after closing 1 of 2 streams: cacheLen = %d, want 1", cacheLen())
	}
	_ = r2.Body.Close()
	waitEmpty("after closing last stream")

	// Sub-case 2 (S8-3): refused request with zero open streams does not leave league cached.
	setup, err := totp.Begin(ctx, rawCreds)
	if err != nil {
		t.Fatal(err)
	}
	if err := totp.Confirm(ctx, rawCreds, accounts.RawTOTP{Code: testHandlerTOTP(t, setup.Seed, now())}); err != nil {
		t.Fatal(err)
	}
	refused := open(session.Bearer, "", http.StatusForbidden)
	_ = refused.Body.Close()
	if cacheLen() != 0 {
		t.Fatalf("after refused request with no open stream: cacheLen = %d, want 0", cacheLen())
	}

	// Sub-case 3: refused request while an authorized stream is open keeps the league cached.
	clock.Add(int64(30 * time.Second))
	recent, err := totp.StepUp(ctx, rawCreds, accounts.RawTOTP{Code: testHandlerTOTP(t, setup.Seed, now())})
	if err != nil {
		t.Fatal(err)
	}
	authStream := open(session.Bearer, recent.Token, http.StatusOK)
	readInitial(authStream)
	if cacheLen() != 1 {
		_ = authStream.Body.Close()
		t.Fatalf("after authorized stream open: cacheLen = %d, want 1", cacheLen())
	}
	refusedWhileOpen := open(session.Bearer, "", http.StatusForbidden)
	_ = refusedWhileOpen.Body.Close()
	if cacheLen() != 1 {
		_ = authStream.Body.Close()
		t.Fatalf("refused request evicted active stream cache: cacheLen = %d, want 1", cacheLen())
	}
	_ = authStream.Body.Close()
	waitEmpty("after closing authorized stream")
}

func TestInvalidationCacheJoinedUntimedReadChecksHead(t *testing.T) {
	at := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	var loads atomic.Int32
	started1 := make(chan struct{})
	release1 := make(chan struct{})
	load := func(context.Context) ([]commissioner.Record, error) {
		if loads.Add(1) == 1 {
			close(started1)
			<-release1
		}
		return []commissioner.Record{}, nil
	}
	cache := newInvalidationCache()
	type res struct {
		head int64
		ok   bool
		err  error
	}
	ch1 := make(chan res, 1)
	ch2 := make(chan res, 1)
	go func() {
		snap, _, ok, err := cache.get(t.Context(), "league.u", 1, at, nil, load)
		var h int64
		if snap != nil {
			h = snap.head
		}
		ch1 <- res{head: h, ok: ok, err: err}
	}()
	<-started1
	go func() {
		snap, _, ok, err := cache.get(t.Context(), "league.u", 2, at, nil, load)
		var h int64
		if snap != nil {
			h = snap.head
		}
		ch2 <- res{head: h, ok: ok, err: err}
	}()
	deadline := time.Now().Add(time.Second)
	for cache.flights.Waiters() < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := cache.flights.Waiters(); got != 2 {
		close(release1)
		t.Fatalf("waiters = %d, want 2", got)
	}
	close(release1)
	r1 := <-ch1
	r2 := <-ch2
	if r1.err != nil || r1.ok || r1.head != 1 {
		t.Fatalf("caller 1 = %+v, want head=1 ok=false err=nil", r1)
	}
	if r2.err != nil || r2.ok || r2.head != 2 {
		t.Fatalf("caller 2 = %+v, want head=2 ok=false err=nil", r2)
	}
	if got := loads.Load(); got != 2 {
		t.Fatalf("loads = %d, want 2", got)
	}
}
