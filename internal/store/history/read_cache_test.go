package history

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"
	"strings"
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

func TestCommissionerEventsAndRecordsShareOneCache(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	create := createCommand()
	create.Args.Preset = commissioner.PresetLegacy
	receipt, err := s.ExecuteCommissioner(t.Context(), create, "creator", nil)
	if err != nil {
		t.Fatal(err)
	}
	note := commissioner.RawCommand{
		League: receipt.League, Command: commissioner.NotePost,
		Args:     commissioner.RawArgs{Note: &commissioner.RawNote{Text: "hello"}},
		Expected: receipt.Revision, Request: "note-1",
		Reason: "Seed note", Effective: "now", Visibility: "league",
	}
	if _, err := s.ExecuteCommissioner(t.Context(), note, "creator", nil); err != nil {
		t.Fatal(err)
	}

	events, err := s.Events(t.Context(), receipt.League, commissioner.Stream, 0)
	if err != nil || len(events) != 2 {
		t.Fatalf("Events: %d, %v", len(events), err)
	}
	s.recordsMu.Lock()
	recEntry, recCached := s.records[receipt.League]
	s.recordsMu.Unlock()
	if !recCached || recEntry.revision != 2 || len(recEntry.records) != 2 || len(recEntry.meta) != 2 {
		t.Fatalf("s.records not warmed: ok=%v rev=%d recs=%d meta=%d", recCached, recEntry.revision, len(recEntry.records), len(recEntry.meta))
	}
	s.eventsMu.Lock()
	evCount := len(s.events)
	s.eventsMu.Unlock()
	if evCount != 0 {
		t.Fatalf("s.events should stay empty for commissioner stream, got %d", evCount)
	}
	direct, err := s.eventsAfter(t.Context(), receipt.League, commissioner.Stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(events, direct) {
		t.Fatalf("Events mismatch vs eventsAfter:\ngot:  %+v\nwant: %+v", events, direct)
	}

	wantSeed := slices.Clone(events[0].Payload.Commissioner.Command.Args.Seed[0].Value)
	events[0].ID = "mutated"
	events[0].Payload.Commissioner.Receipt.Message = "mutated"
	events[0].Payload.Commissioner.Command.Args.Seed[0].Field = "mutated"
	events[0].Payload.Commissioner.Command.Args.Seed[0].Value[0] ^= 0xff
	s.recordsMu.Lock()
	cachedSeed := s.records[receipt.League].records[0].Command.Args.Seed[0].Value
	cachedMsg := s.records[receipt.League].records[0].Receipt.Message
	s.recordsMu.Unlock()
	if !bytes.Equal(cachedSeed, wantSeed) || cachedMsg == "mutated" {
		t.Fatalf("mutating returned LeagueEvent corrupted s.records")
	}
	second, err := s.Events(t.Context(), receipt.League, commissioner.Stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(second, direct) {
		t.Fatalf("second Events call differed from eventsAfter after caller mutation")
	}

	sib := s.Sibling()
	recs, err := sib.nativeRecords(t.Context(), receipt.League)
	if err != nil || len(recs) != 2 {
		t.Fatalf("sibling nativeRecords: %d, %v", len(recs), err)
	}
	sib.recordReadHook = func() {
		t.Error("sibling Events re-read DB instead of reusing s.records")
	}
	sibEvents, err := sib.Events(t.Context(), receipt.League, commissioner.Stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	sib.eventsMu.Lock()
	sibEvCount := len(sib.events)
	sib.eventsMu.Unlock()
	if sibEvCount != 0 {
		t.Fatalf("sibling s.events should stay empty, got %d", sibEvCount)
	}
	if !reflect.DeepEqual(sibEvents, direct) {
		t.Fatalf("sibling Events mismatch vs eventsAfter")
	}

	contract := eventFixture("contract-1")
	contract.League = receipt.League
	if _, err := s.AppendEvent(t.Context(), contract, 0); err != nil {
		t.Fatal(err)
	}
	contracts, err := s.Events(t.Context(), receipt.League, "contracts", 0)
	if err != nil || len(contracts) != 1 || contracts[0].ID != "contract-1" {
		t.Fatalf("contracts Events: %+v, %v", contracts, err)
	}
	s.eventsMu.Lock()
	_, contractCached := s.events[eventStreamKey{receipt.League, "contracts"}]
	contractsLen := len(s.events)
	s.eventsMu.Unlock()
	if !contractCached || contractsLen != 1 {
		t.Fatalf("contracts stream not cached in s.events: cached=%v len=%d", contractCached, contractsLen)
	}

	var wg sync.WaitGroup
	for g := range 4 {
		wg.Go(func() {
			for range 15 {
				evs, err := s.Events(t.Context(), receipt.League, commissioner.Stream, 0)
				if err != nil || len(evs) < 2 {
					t.Errorf("concurrent Events(%d): len=%d err=%v", g, len(evs), err)
					return
				}
				rs, err := s.nativeRecords(t.Context(), receipt.League)
				if err != nil || len(rs) < 2 {
					t.Errorf("concurrent nativeRecords(%d): len=%d err=%v", g, len(rs), err)
					return
				}
			}
		})
	}
	wg.Go(func() {
		for iter := range 6 {
			rs, err := s.nativeRecords(t.Context(), receipt.League)
			if err != nil {
				t.Error(err)
				return
			}
			rev := int64(len(rs))
			cmd := commissioner.RawCommand{
				League: receipt.League, Command: commissioner.NotePost,
				Args:     commissioner.RawArgs{Note: &commissioner.RawNote{Text: fmt.Sprintf("concurrent %d", iter)}},
				Expected: rev, Request: fmt.Sprintf("conc-note-%d-%d", iter, rev),
				Reason: "Concurrent note", Effective: "now", Visibility: "league",
			}
			if _, err := s.ExecuteCommissioner(t.Context(), cmd, "creator", nil); err != nil {
				t.Error(err)
				return
			}
		}
	})
	wg.Wait()

	finalEvents, err := s.Events(t.Context(), receipt.League, commissioner.Stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	finalDirect, err := s.eventsAfter(t.Context(), receipt.League, commissioner.Stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(finalEvents, finalDirect) {
		t.Fatalf("final Events mismatch vs eventsAfter")
	}
	s.eventsMu.Lock()
	finalEvCount := len(s.events)
	s.eventsMu.Unlock()
	if finalEvCount != 1 {
		t.Fatalf("final s.events len = %d, want 1", finalEvCount)
	}
}

func TestNativeLeaguesReleasesLockDuringScan(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	if _, err := s.ExecuteCommissioner(t.Context(), createCommand(), "creator", nil); err != nil {
		t.Fatal(err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	unlockHook := func() { releaseOnce.Do(func() { close(release) }) }
	s.leagueScanHook = func() {
		enterOnce.Do(func() { close(entered) })
		<-release
	}

	type leaguesResult struct {
		leagues []commissioner.NativeLeague
		err     error
	}
	done := make(chan leaguesResult, 1)
	go func() {
		leagues, err := s.NativeLeagues(t.Context())
		done <- leaguesResult{leagues: leagues, err: err}
	}()
	var drained bool
	defer func() {
		unlockHook()
		if !drained {
			<-done
		}
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for NativeLeagues to enter SQLite scan")
	}

	if !s.leaguesMu.TryLock() {
		t.Fatal("leaguesMu remained locked during SQLite scan")
	}
	s.leaguesMu.Unlock()

	unlockHook()
	res := <-done
	drained = true
	if res.err != nil || len(res.leagues) != 1 {
		t.Fatalf("NativeLeagues: len=%d err=%v", len(res.leagues), res.err)
	}
}

func TestNativeLeaguesConcurrentReadersAndWriters(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	seed := createCommand()
	seed.League = "native.seed"
	seed.Request = "create-seed"
	if _, err := s.ExecuteCommissioner(t.Context(), seed, "creator", nil); err != nil {
		t.Fatal(err)
	}

	const extraLeagues = 5
	expectedIDs := make([]string, 0, 1+extraLeagues)
	expectedIDs = append(expectedIDs, seed.League)
	for i := range extraLeagues {
		expectedIDs = append(expectedIDs, fmt.Sprintf("native.conc-%02d", i))
	}

	var wg sync.WaitGroup
	for g := range 6 {
		wg.Go(func() {
			for range 25 {
				leagues, err := s.NativeLeagues(t.Context())
				if err != nil {
					t.Errorf("reader %d NativeLeagues: %v", g, err)
					return
				}
				if len(leagues) == 0 {
					t.Errorf("reader %d saw empty NativeLeagues", g)
					return
				}
			}
		})
	}
	wg.Go(func() {
		for i := range extraLeagues {
			id := fmt.Sprintf("native.conc-%02d", i)
			cmd := createCommand()
			cmd.League = id
			cmd.Request = fmt.Sprintf("create-%02d", i)
			receipt, err := s.ExecuteCommissioner(t.Context(), cmd, "creator", nil)
			if err != nil {
				t.Errorf("create %s: %v", id, err)
				return
			}
			note := commissioner.RawCommand{
				League: id, Command: commissioner.NotePost,
				Args:     commissioner.RawArgs{Note: &commissioner.RawNote{Text: fmt.Sprintf("note %d", i)}},
				Expected: receipt.Revision, Request: fmt.Sprintf("note-%02d", i),
				Reason: "Concurrent note", Effective: "now", Visibility: "league",
			}
			if _, err := s.ExecuteCommissioner(t.Context(), note, "creator", nil); err != nil {
				t.Errorf("note %s: %v", id, err)
				return
			}
		}
	})
	wg.Wait()

	final, err := s.NativeLeagues(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(final) != len(expectedIDs) {
		t.Fatalf("final NativeLeagues len = %d, want %d (%+v)", len(final), len(expectedIDs), final)
	}
	for _, wantID := range expectedIDs {
		if !slices.ContainsFunc(final, func(l commissioner.NativeLeague) bool { return l.ID == wantID }) {
			t.Fatalf("final NativeLeagues missing %s: %+v", wantID, final)
		}
	}
}

func TestCommissionerEventsPreservePayloadEnvelopeAndFallback(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	receipt, err := s.ExecuteCommissioner(t.Context(), createCommand(), "creator", nil)
	if err != nil {
		t.Fatal(err)
	}
	other, _, _ := newStore(t)
	other.SetClock(s.now)
	if _, err := other.ExecuteCommissioner(t.Context(), createCommand(), "creator", nil); err != nil {
		t.Fatal(err)
	}
	note := commissioner.RawCommand{
		League: receipt.League, Command: commissioner.NotePost,
		Args:     commissioner.RawArgs{Note: &commissioner.RawNote{Text: "envelope"}},
		Expected: receipt.Revision, Request: "note-envelope",
		Reason: "Envelope test", Effective: "now", Visibility: "league",
	}
	if _, err := other.ExecuteCommissioner(t.Context(), note, "creator", nil); err != nil {
		t.Fatal(err)
	}
	built, err := other.eventsAfter(t.Context(), receipt.League, commissioner.Stream, receipt.Revision)
	if err != nil || len(built) != 1 {
		t.Fatalf("build commissioner event: len=%d err=%v", len(built), err)
	}
	cents := int64(12345)
	ev2 := built[0]
	ev2.Payload.MoneyCents = &cents
	ev2.Payload.Details = map[string]string{"note": "kept"}
	if _, err := s.AppendEvent(t.Context(), ev2, receipt.Revision); err != nil {
		t.Fatal(err)
	}

	events, err := s.Events(t.Context(), receipt.League, commissioner.Stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	direct, err := s.eventsAfter(t.Context(), receipt.League, commissioner.Stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(events, direct) {
		t.Fatalf("Events mismatch vs eventsAfter:\ngot:  %+v\nwant: %+v", events, direct)
	}
	if len(events) != 2 || events[1].Payload.MoneyCents == nil || *events[1].Payload.MoneyCents != 12345 || events[1].Payload.Details["note"] != "kept" {
		t.Fatalf("envelope not preserved: %+v", events)
	}

	*events[1].Payload.MoneyCents = 99999
	events[1].Payload.Details["note"] = "mutated"
	second, err := s.Events(t.Context(), receipt.League, commissioner.Stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(second, direct) {
		t.Fatalf("mutating returned payload corrupted cache:\ngot:  %+v\nwant: %+v", second, direct)
	}

	syn := eventFixture("synthetic-non-commissioner")
	syn.League = receipt.League
	syn.Stream = commissioner.Stream
	if _, err := s.AppendEvent(t.Context(), syn, 2); err != nil {
		t.Fatal(err)
	}
	fallback, err := s.Events(t.Context(), receipt.League, commissioner.Stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	fallbackDirect, err := s.eventsAfter(t.Context(), receipt.League, commissioner.Stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fallback, fallbackDirect) {
		t.Fatalf("fallback Events mismatch vs eventsAfter:\ngot:  %+v\nwant: %+v", fallback, fallbackDirect)
	}

	badStore, _, _ := newStore(t)
	badEvent := ev2
	badRec := *ev2.Payload.Commissioner
	badRec.CommandVersion = 2
	badEvent.Payload.Commissioner = &badRec
	tx, err := badStore.pools.Write().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := badStore.insertEvent(t.Context(), tx, badEvent, 0); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := badStore.Events(t.Context(), receipt.League, commissioner.Stream, 0); err == nil || !strings.Contains(err.Error(), "version") {
		t.Fatalf("unsupported CommandVersion should error from Events, got: %v", err)
	}
}

func TestCachedCommissionerEventsCopiesEveryExportedRecordField(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	cmd := createCommand()
	receipt, err := s.ExecuteCommissioner(t.Context(), cmd, "creator", nil)
	if err != nil {
		t.Fatal(err)
	}
	note := commissioner.RawCommand{
		League: receipt.League, Command: commissioner.NotePost,
		Args:     commissioner.RawArgs{Note: &commissioner.RawNote{Text: "field parity"}},
		Expected: receipt.Revision, Request: "note-field-parity",
		Reason: "Parity check", Effective: "now", Visibility: "league",
	}
	if _, err := s.ExecuteCommissioner(t.Context(), note, "creator", nil); err != nil {
		t.Fatal(err)
	}
	gotEndToEnd, err := s.Events(t.Context(), receipt.League, commissioner.Stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	wantEndToEnd, err := s.eventsAfter(t.Context(), receipt.League, commissioner.Stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotEndToEnd, wantEndToEnd) {
		t.Fatalf("Events mismatch vs eventsAfter:\ngot:  %+v\nwant: %+v", gotEndToEnd, wantEndToEnd)
	}

	s2, _, _ := newStore(t)
	tip, err := s2.ExecuteCommissioner(t.Context(), cmd, "creator", nil)
	if err != nil {
		t.Fatal(err)
	}
	now := s2.now().UTC()
	full := commissioner.Record{
		CommandVersion:    commissioner.DurableCommandVersion,
		TokenAuditID:      "audit-42",
		GeneratedSchedule: []commissioner.ScheduleWeek{{Week: 1}},
		Before:            &commissioner.RolloverBefore{NoAssets: true, At: now},
		Command:           cmd,
		Principal:         "creator",
		Role:              "commissioner",
		Gravity:           "G1",
		Canonical:         "canonical-42",
		Receipt:           tip,
	}
	rt := reflect.TypeFor[commissioner.Record]()
	fv := reflect.ValueOf(full)
	for i := range rt.NumField() {
		f := rt.Field(i)
		if f.IsExported() && fv.Field(i).IsZero() {
			t.Fatalf("exported commissioner.Record field %s must be populated in this test", f.Name)
		}
	}
	s2.recordsMu.Lock()
	s2.records = map[string]recordRevision{
		tip.League: {
			revision: tip.Revision,
			lastID:   tip.Entry,
			used:     1,
			records:  []commissioner.Record{full},
			meta:     []recordMeta{{effectiveAt: now, inputHash: "h", correlationID: "c", kind: commissioner.Create, version: eventPayloadVersion}},
		},
	}
	s2.recordsMu.Unlock()

	cached, err := s2.cachedCommissionerEvents(t.Context(), tip.League)
	if err != nil || len(cached) != 1 || cached[0].Payload.Commissioner == nil {
		t.Fatalf("cachedCommissionerEvents: len=%d err=%v", len(cached), err)
	}
	wantPlain := full.Plain()
	wv := reflect.ValueOf(wantPlain)
	gv := reflect.ValueOf(*cached[0].Payload.Commissioner)
	for i := range rt.NumField() {
		f := rt.Field(i)
		if !f.IsExported() {
			continue
		}
		if !reflect.DeepEqual(gv.Field(i).Interface(), wv.Field(i).Interface()) {
			t.Errorf("cachedCommissionerEvents dropped or changed field %s: got %#v, want %#v", f.Name, gv.Field(i).Interface(), wv.Field(i).Interface())
		}
	}
}
