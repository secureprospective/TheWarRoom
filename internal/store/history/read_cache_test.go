package history

import (
	"bytes"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/deepclone"
)

func TestNativeRecordsCacheTracksCommittedRevision(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	receipt, err := s.ExecuteCommissioner(t.Context(), createCommand(), "creator", nil)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.nativeRecords(t.Context(), receipt.League)
	if err != nil {
		t.Fatal(err)
	}
	if s.records[receipt.League].revision != receipt.Revision {
		t.Fatal("decoded ledger was not cached by revision")
	}
	if len(first) != 1 || first[0].Receipt.Entry != receipt.Entry {
		t.Fatalf("cached ledger: %+v", first)
	}
	s.records[receipt.League].records[0].Receipt.Message = "cached"
	second, err := s.nativeRecords(t.Context(), receipt.League)
	if err != nil || second[0].Receipt.Entry != receipt.Entry || second[0].Receipt.Message != "cached" {
		t.Fatalf("caller changed cached records: %+v, %v", second, err)
	}
	other := New(s.pools, s.reg)
	other.SetClock(s.now)
	reverse, err := other.ExecuteCommissioner(t.Context(), reverseCommand(receipt.Entry, receipt.Revision, "again"), "creator", nil)
	if err != nil {
		t.Fatal(err)
	}
	latest, err := s.nativeRecords(t.Context(), receipt.League)
	if err != nil || len(latest) != 2 || latest[1].Receipt.Entry != reverse.Entry {
		t.Fatalf("append left a stale decoded ledger: %+v, %v", latest, err)
	}
}

func TestNativeLeaguesReuseUntilAnEventIsAppended(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	receipt, err := s.ExecuteCommissioner(t.Context(), createCommand(), "creator", nil)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.NativeLeagues(t.Context())
	if err != nil || len(first) != 1 {
		t.Fatalf("leagues: %+v, %v", first, err)
	}
	first[0].Name = "caller changed this"
	if s.leagues.names[0].Name == first[0].Name {
		t.Fatal("caller changed the cached league list")
	}
	// A sentinel in the private cache proves an idle clock does not query the list again.
	s.leagues.names[0].Name = "cached"
	second, err := s.NativeLeagues(t.Context())
	if err != nil || second[0].Name != "cached" {
		t.Fatalf("idle read rescanned the event table: %+v, %v", second, err)
	}
	if _, err := s.ExecuteCommissioner(t.Context(), reverseCommand(receipt.Entry, receipt.Revision, "again"), "creator", nil); err != nil {
		t.Fatal(err)
	}
	latest, err := s.NativeLeagues(t.Context())
	if err != nil || latest[0].Name == "cached" || latest[0].Name == first[0].Name {
		t.Fatalf("event did not invalidate league names: %+v, %v", latest, err)
	}
}

func TestRecordCacheDoesNotEscapeTransactionSnapshot(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	receipt, err := s.ExecuteCommissioner(t.Context(), createCommand(), "creator", nil)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.pools.Read().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	old, err := s.transactionRecords(t.Context(), tx, receipt.League)
	if err != nil || len(old) != 1 {
		t.Fatalf("old snapshot: %+v, %v", old, err)
	}
	if _, err := s.ExecuteCommissioner(t.Context(), reverseCommand(receipt.Entry, receipt.Revision, "again"), "creator", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.nativeRecords(t.Context(), receipt.League); err != nil {
		t.Fatal(err)
	}
	old, err = s.transactionRecords(t.Context(), tx, receipt.League)
	if err != nil || len(old) != 1 {
		t.Fatalf("cache escaped the transaction's snapshot: %+v, %v", old, err)
	}
}

// Callers own every byte they read: writing through a returned record's nested data must not
// change the cached ledger the next read returns.
func TestRecordCacheReturnsDeepCopies(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	create := createCommand()
	create.Args.Preset = commissioner.PresetLegacy
	receipt, err := s.ExecuteCommissioner(t.Context(), create, "creator", nil)
	if err != nil {
		t.Fatal(err)
	}
	read := func() []commissioner.Record {
		t.Helper()
		tx, err := s.pools.Read().BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		records, err := s.transactionRecords(t.Context(), tx, receipt.League)
		if err != nil || len(records) != 1 || len(records[0].Command.Args.Seed) == 0 {
			t.Fatalf("read: %+v, %v", records, err)
		}
		return records
	}
	for _, first := range [][]commissioner.Record{read(), read()} { // a miss, then a hit
		want := first[0].Command.Args.Seed[0]
		want.Value = slices.Clone(want.Value)
		first[0].Command.Args.Seed[0].Field = "changed"
		first[0].Command.Args.Seed[0].Value[0] = '!'
		if got := read()[0].Command.Args.Seed[0]; got.Field != want.Field || !bytes.Equal(got.Value, want.Value) {
			t.Fatalf("a caller's write reached the cache: %s %s, want %s %s", got.Field, got.Value, want.Field, want.Value)
		}
	}
}

func TestDeepCloneSharesNothing(t *testing.T) {
	t.Parallel()
	type inner struct{ Tags []string }
	type value struct {
		At    time.Time
		Ptr   *inner
		Map   map[string][]int
		Any   any
		Fixed [2]*inner
	}
	src := value{At: time.Unix(5, 0), Ptr: &inner{Tags: []string{"a"}}, Map: map[string][]int{"k": {1}},
		Any: &inner{Tags: []string{"b"}}, Fixed: [2]*inner{{Tags: []string{"c"}}}}
	out := deepclone.Of(src)
	out.Ptr.Tags[0], out.Map["k"][0], out.Fixed[0].Tags[0] = "x", 9, "x"
	out.Any.(*inner).Tags[0] = "x"                                                          //nolint:forcetypeassert // the test built it
	if src.Ptr.Tags[0] != "a" || src.Map["k"][0] != 1 || src.Any.(*inner).Tags[0] != "b" || //nolint:forcetypeassert // the test built it
		src.Fixed[0].Tags[0] != "c" || !out.At.Equal(src.At) || out.Fixed[1] != nil {
		t.Fatalf("clone shared state with its source: %+v", src)
	}
}

func TestRecordCacheConcurrentMultiLeagueAndSnapshots(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	const leagues = 20
	ids := make([]string, leagues)
	for i := range leagues {
		id := fmt.Sprintf("native.race-%02d", i)
		ids[i] = id
		create := createCommand()
		create.League = id
		create.Request = fmt.Sprintf("create-%02d", i)
		if _, err := s.ExecuteCommissioner(t.Context(), create, "creator", nil); err != nil {
			t.Fatal(err)
		}
	}
	snapTx, err := s.pools.Read().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = snapTx.Rollback() }()
	if old, err := s.transactionRecords(t.Context(), snapTx, ids[0]); err != nil || len(old) != 1 {
		t.Fatalf("snapshot seed: %d %v", len(old), err)
	}
	var wg sync.WaitGroup
	for g := range 6 {
		wg.Go(func() {
			for iter := range 20 {
				id := ids[(g*7+iter)%leagues]
				recs, err := s.nativeRecords(t.Context(), id)
				if err != nil || len(recs) == 0 {
					t.Errorf("read %s: %d %v", id, len(recs), err)
					return
				}
				if s.lineupLedgerFor(id, recs) == nil {
					t.Errorf("lineup ledger nil for %s", id)
					return
				}
			}
		})
	}
	wg.Go(func() {
		for iter := range 10 {
			id := ids[iter%4]
			recs, err := s.nativeRecords(t.Context(), id)
			if err != nil {
				t.Error(err)
				return
			}
			rev := int64(len(recs))
			note := commissioner.RawCommand{
				League: id, Command: commissioner.NotePost,
				Args:     commissioner.RawArgs{Note: &commissioner.RawNote{Text: fmt.Sprintf("note %d", iter)}},
				Expected: rev, Request: fmt.Sprintf("race-note-%d-%d", iter, rev),
				Reason: "Concurrent note", Effective: "now", Visibility: "league",
			}
			if _, err := s.ExecuteCommissioner(t.Context(), note, "creator", nil); err != nil {
				t.Error(err)
				return
			}
		}
	})
	wg.Wait()
	if old, err := s.transactionRecords(t.Context(), snapTx, ids[0]); err != nil || len(old) != 1 {
		t.Fatalf("older snapshot saw newer cached records: %d %v", len(old), err)
	}
	s.recordsMu.Lock()
	count := len(s.records)
	s.recordsMu.Unlock()
	if count > maxCachedLeagues {
		t.Fatalf("records cache exceeded maxCachedLeagues: %d > %d", count, maxCachedLeagues)
	}
}

func TestRecordCacheReleasesLockDuringDBRead(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	const leagueA, leagueB = "native.alpha", "native.beta"
	for i, league := range []string{leagueA, leagueB} {
		cmd := createCommand()
		cmd.League = league
		cmd.Request = fmt.Sprintf("create-%d", i)
		if _, err := s.ExecuteCommissioner(t.Context(), cmd, "creator", nil); err != nil {
			t.Fatal(err)
		}
	}
	if recs, err := s.nativeRecords(t.Context(), leagueA); err != nil || len(recs) == 0 {
		t.Fatalf("warm %s: %d %v", leagueA, len(recs), err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	unlockHook := func() { releaseOnce.Do(func() { close(release) }) }
	s.recordReadHook = func() {
		enterOnce.Do(func() { close(entered) })
		<-release
	}

	type readResult struct {
		recs []commissioner.Record
		err  error
	}
	doneB := make(chan readResult, 1)
	go func() {
		recs, err := s.nativeRecords(t.Context(), leagueB)
		doneB <- readResult{recs: recs, err: err}
	}()
	var bDrained bool
	defer func() {
		unlockHook()
		if !bDrained {
			<-doneB
		}
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for leagueB to enter DB read")
	}

	doneA := make(chan readResult, 1)
	go func() {
		recs, err := s.nativeRecords(t.Context(), leagueA)
		doneA <- readResult{recs: recs, err: err}
	}()
	select {
	case res := <-doneA:
		if res.err != nil || len(res.recs) == 0 {
			t.Fatalf("warm read %s: %d %v", leagueA, len(res.recs), res.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("warm cache read blocked while another league read DB")
	}

	unlockHook()
	resB := <-doneB
	bDrained = true
	if resB.err != nil || len(resB.recs) == 0 {
		t.Fatalf("read %s: %d %v", leagueB, len(resB.recs), resB.err)
	}
}

func TestRecordCacheDetectsStalePrefixTipID(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	receipt, err := s.ExecuteCommissioner(t.Context(), createCommand(), "creator", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.nativeRecords(t.Context(), receipt.League); err != nil {
		t.Fatal(err)
	}

	s.recordsMu.Lock()
	hit := s.records[receipt.League]
	hit.lastID = "wrong-tip"
	hit.records[0].Receipt.Message = "stale"
	s.records[receipt.League] = hit
	s.recordsMu.Unlock()

	other := s.Sibling()
	if _, err := other.ExecuteCommissioner(t.Context(), reverseCommand(receipt.Entry, receipt.Revision, "rev2"), "creator", nil); err != nil {
		t.Fatal(err)
	}
	recs, err := s.nativeRecords(t.Context(), receipt.League)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 {
		t.Fatalf("len(recs) = %d, want 2", len(recs))
	}
	if recs[0].Receipt.Message == "stale" {
		t.Fatalf("stale cached prefix survived tip ID mismatch: %+v", recs[0].Receipt)
	}
}
