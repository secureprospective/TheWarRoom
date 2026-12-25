package history

import (
	"context"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/deepclone"
	"github.com/secureprospective/TheWarRoom/internal/fantasyscore/source"
)

// ledgerView is the part of a held record a reading may see: everything but the private memos.
type ledgerView struct {
	Receipt   commissioner.Receipt
	Command   commissioner.RawCommand
	Principal string
	Canonical string
}

func ledgerViews(records []commissioner.Record) []ledgerView {
	out := make([]ledgerView, len(records))
	for i, r := range records {
		out[i] = deepclone.Of(ledgerView{r.Receipt, r.Command, r.Principal, r.Canonical})
	}
	return out
}

// Readings share one snapshot per revision. A caller that rewrites, appends to or reorders its slice
// must not change what the next caller reads.
func TestSharedRecordsCallerCannotChangeAnother(t *testing.T) {
	t.Parallel()
	f := heldSeasonLeague(t)
	first, err := f.s.nativeRecords(t.Context(), bracketLeague)
	if err != nil || len(first) < 2 {
		t.Fatalf("records: %d, %v", len(first), err)
	}
	want := ledgerViews(first)
	first[0] = commissioner.Record{}
	first[1].Principal = "changed"
	slices.Reverse(first)
	_ = append(first[:1], commissioner.Record{})
	second, err := f.s.nativeRecords(t.Context(), bracketLeague)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ledgerViews(second), want) {
		t.Fatal("one caller changed the records another caller read")
	}
}

// A caller writing its slice during concurrent reads must not change the cached revision or race readers.
func TestSharedRecordsConcurrentReadersAndWriterAreIsolated(t *testing.T) {
	t.Parallel()
	f := heldSeasonLeague(t)
	baseline, err := f.s.nativeRecords(t.Context(), bracketLeague)
	if err != nil || len(baseline) < 2 {
		t.Fatalf("records: %d, %v", len(baseline), err)
	}
	want := ledgerViews(baseline)
	const readers, iterations = 4, 12
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range readers {
		wg.Go(func() {
			<-start
			for range iterations {
				records, err := f.s.nativeRecords(t.Context(), bracketLeague)
				if err != nil {
					t.Error(err)
					return
				}
				if !reflect.DeepEqual(ledgerViews(records), want) {
					t.Error("concurrent caller saw another caller's slice write")
					return
				}
			}
		})
	}
	wg.Go(func() {
		<-start
		for range iterations {
			records, err := f.s.nativeRecords(t.Context(), bracketLeague)
			if err != nil {
				t.Error(err)
				return
			}
			records[0] = commissioner.Record{}
			records[1].Principal = "changed"
			slices.Reverse(records)
			_ = append(records[:1], commissioner.Record{})
		}
	})
	close(start)
	wg.Wait()
	got, err := f.s.nativeRecords(t.Context(), bracketLeague)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ledgerViews(got), want) {
		t.Fatal("concurrent caller changed the cached ledger revision")
	}
}

// The shared snapshot is read-only by contract: every scoring reading must leave it exactly as it was.
func TestSharedRecordsStayUnchangedByReadings(t *testing.T) {
	t.Parallel()
	f := heldSeasonLeague(t)
	if _, err := f.s.nativeRecords(t.Context(), bracketLeague); err != nil {
		t.Fatal(err)
	}
	f.s.recordsMu.Lock()
	held := f.s.records[bracketLeague].records
	f.s.recordsMu.Unlock()
	want := ledgerViews(held)
	if _, err := f.s.NativeStandings(t.Context(), bracketLeague, 2026); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.NativeResults(t.Context(), bracketLeague, 2026, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.NativeBracket(t.Context(), bracketLeague, 2026); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ledgerViews(held), want) {
		t.Fatal("a reading wrote into the shared ledger snapshot")
	}
}

func seedCommissionerReadingsLeague(t *testing.T) (*Store, string) {
	t.Helper()
	s, _, _ := newStore(t)
	ctx := t.Context()
	if _, err := s.TransferIdentity(ctx); err != nil {
		t.Fatal(err)
	}
	const league = "native.test"
	if _, err := s.ExecuteCommissioner(ctx, createCommand(), "creator", nil); err != nil {
		t.Fatal(err)
	}
	note := commissioner.RawCommand{
		League: league, Command: commissioner.NotePost,
		Args:   commissioner.RawArgs{Note: &commissioner.RawNote{Text: "Week 1 note", Pin: true}},
		Reason: "post note", Expected: 1, Request: "note.1", Effective: "now", Visibility: "league",
	}
	if _, err := s.ExecuteCommissioner(ctx, note, "creator", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExecuteCommissioner(ctx, ruleCommand("roster.limits", `{"min":20,"max":70}`, "next_rollover", "rule edit", 2), "creator", nil); err != nil {
		t.Fatal(err)
	}
	executePeople(t, s, "creator", "commish.seat.replace", commissioner.RawPeople{Franchise: "franchise.01", Principal: "owner"}, 3)
	return s, league
}

func assertGovernanceReadingsMatchOwned(t *testing.T, s *Store, league string, owned []commissioner.Record) {
	t.Helper()
	ctx := t.Context()
	people, err := s.CommissionerPeople(ctx, league, "creator")
	if err != nil {
		t.Fatal(err)
	}
	wantPeople, err := commissioner.PeopleReading(league, "creator", owned)
	if err != nil {
		t.Fatal(err)
	}
	wantPeople.Revision = commissioner.ViewRevision(ctx, owned, wantPeople.Revision)
	if !reflect.DeepEqual(people, wantPeople) {
		t.Fatalf("CommissionerPeople mismatch")
	}
	rules, err := s.CommissionerRules(ctx, league)
	if err != nil {
		t.Fatal(err)
	}
	wantRules, err := commissioner.RulesReading(league, owned, s.now())
	if err != nil {
		t.Fatal(err)
	}
	wantRules.Revision = commissioner.ViewRevision(ctx, owned, wantRules.Revision)
	if !reflect.DeepEqual(rules, wantRules) {
		t.Fatalf("CommissionerRules mismatch")
	}
	jobs, err := s.CommissionerJobs(ctx, league)
	if err != nil {
		t.Fatal(err)
	}
	wantJobs, err := commissioner.JobsReading(league, owned, s.now())
	if err != nil {
		t.Fatal(err)
	}
	wantJobs.Revision = commissioner.ViewRevision(ctx, owned, wantJobs.Revision)
	if !reflect.DeepEqual(jobs, wantJobs) {
		t.Fatalf("CommissionerJobs mismatch")
	}
}

func assertNoticeAndDigestReadingsMatchOwned(t *testing.T, s *Store, league string, owned []commissioner.Record) {
	t.Helper()
	ctx := t.Context()
	notes, err := s.CommissionerNotes(ctx, league)
	if err != nil {
		t.Fatal(err)
	}
	wantNotes, err := commissioner.NotesReading(league, owned)
	if err != nil {
		t.Fatal(err)
	}
	wantNotes.Revision = commissioner.ViewRevision(ctx, owned, wantNotes.Revision)
	if !reflect.DeepEqual(notes, wantNotes) {
		t.Fatalf("CommissionerNotes mismatch")
	}
	digests, err := s.CommissionerDigests(ctx, league, "creator", nil)
	if err != nil {
		t.Fatal(err)
	}
	state, err := commissioner.GovernanceState(owned)
	if err != nil {
		t.Fatal(err)
	}
	wantDigests, err := commissioner.DigestsReading(league, "creator", owned, commissioner.GovernanceAuthorizer{State: state})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(digests, wantDigests) {
		t.Fatalf("CommissionerDigests mismatch")
	}
}

func assertConcurrentCommissionerReadings(t *testing.T, s *Store, league string) {
	t.Helper()
	ctx := t.Context()
	calls := []func() error{
		func() error { _, err := s.CommissionerNotes(ctx, league); return err },
		func() error { _, err := s.CommissionerPeople(ctx, league, "creator"); return err },
		func() error { _, err := s.CommissionerRules(ctx, league); return err },
		func() error { _, err := s.CommissionerJobs(ctx, league); return err },
		func() error { _, err := s.CommissionerDigests(ctx, league, "creator", nil); return err },
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, call := range calls {
		for range 2 {
			wg.Go(func() {
				<-start
				for range 6 {
					if err := call(); err != nil {
						t.Error(err)
						return
					}
				}
			})
		}
	}
	close(start)
	wg.Wait()
}

func TestSharedRecordsStayUnchangedByCommissionerReadings(t *testing.T) {
	t.Parallel()
	s, league := seedCommissionerReadingsLeague(t)
	ctx := t.Context()
	if _, err := s.nativeRecords(ctx, league); err != nil {
		t.Fatal(err)
	}
	s.recordsMu.Lock()
	held := s.records[league].records
	s.recordsMu.Unlock()
	want := ledgerViews(held)

	owned, err := s.HeldCommissionerRecords(ctx, league)
	if err != nil {
		t.Fatal(err)
	}
	assertGovernanceReadingsMatchOwned(t, s, league, owned)
	assertNoticeAndDigestReadingsMatchOwned(t, s, league, owned)

	recovery, err := s.RecoveryDigests(ctx)
	if err != nil || len(recovery.Leagues) != 1 || recovery.Leagues[0].Entries != len(owned) {
		t.Fatalf("RecoveryDigests: %+v, err=%v", recovery, err)
	}
	if err := s.CheckTransferCommissioner(ctx, league, "creator"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ledgerViews(held), want) {
		t.Fatal("a commissioner reading wrote into the shared ledger snapshot")
	}
	assertConcurrentCommissionerReadings(t, s, league)
	if !reflect.DeepEqual(ledgerViews(held), want) {
		t.Fatal("concurrent commissioner readings wrote into the shared ledger snapshot")
	}
}

// Joiners of one flight each get their own copy of its result.
func TestJoinedReadingsCannotChangeEachOther(t *testing.T) {
	t.Parallel()
	var flights readingFlights
	release, started := make(chan struct{}), make(chan struct{})
	var once sync.Once
	read := func(_ context.Context) (map[string][]int, error) {
		once.Do(func() { close(started) })
		<-release
		return map[string][]int{"a": {1, 2}}, nil
	}
	const n = 6
	got := make([]map[string][]int, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			v, err := shareReading(t.Context(), &flights, "NativeStandings", "native.x|2026", func(c context.Context) (map[string][]int, error) { return read(c) })
			if err != nil {
				t.Error(err)
			}
			got[i] = v
		})
	}
	<-started
	waitFor(t, func() bool { return flightWaiters(&flights) == n })
	close(release)
	wg.Wait()
	got[0]["a"][0] = 99
	got[0]["b"] = nil
	for i := 1; i < n; i++ {
		if !reflect.DeepEqual(got[i], map[string][]int{"a": {1, 2}}) {
			t.Fatalf("caller %d sees another caller's write: %v", i, got[i])
		}
	}
}

func TestLedgerWriteDoesNotJoinPreviousReadingFlight(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		read func(context.Context, *Store) (int64, error)
	}{
		{"NativeResults", func(ctx context.Context, s *Store) (int64, error) {
			out, err := s.NativeResults(ctx, bracketLeague, 2026, 1)
			return out.Revision, err
		}},
		{"NativeStandings", func(ctx context.Context, s *Store) (int64, error) {
			out, err := s.NativeStandings(ctx, bracketLeague, 2026)
			return out.Revision, err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := bracketTest(t)
			baseline := readResults(t, f)
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			original := f.s.evidence
			var blocked atomic.Bool
			f.s.evidence = func(ctx context.Context, scope source.RawNativeScope) (source.NativeEvidence, error) {
				if blocked.CompareAndSwap(false, true) {
					close(entered)
					<-release
				}
				return original(ctx, scope)
			}
			var oldRevision int64
			var oldErr error
			var wg sync.WaitGroup
			wg.Go(func() { oldRevision, oldErr = tc.read(t.Context(), f.s) })
			defer func() {
				unblock()
				wg.Wait()
			}()
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("pre-write reading did not reach score evidence")
			}

			changeScore(t, f, baseline.Games[0].Home, "flight-write")
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			newRevision, err := tc.read(ctx, f.s)
			if err != nil || newRevision != baseline.Revision+1 {
				t.Fatalf("post-write reading while the old flight is held: revision %d, err %v; want revision %d",
					newRevision, err, baseline.Revision+1)
			}
			unblock()
			wg.Wait()
			if oldErr != nil || oldRevision != baseline.Revision {
				t.Fatalf("pre-write reading: revision %d, err %v; want revision %d", oldRevision, oldErr, baseline.Revision)
			}
		})
	}
}
