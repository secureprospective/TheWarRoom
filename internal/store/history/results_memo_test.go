package history

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
)

// changeScore records a franchise score change in week 1, the kind of write that makes every phone re-read.
func changeScore(t *testing.T, f *bracketFixture, franchise, request string) {
	t.Helper()
	raw := scoreCommand(t, commissioner.ScoreFranchise, commissioner.RawScoreChange{Season: 2026, Week: 1,
		Franchise: franchise, Delta: pointsDelta(15001)}, revision(t, f.s), request)
	runScoreCommand(t, f.s, raw, "creator")
}

func readResults(t *testing.T, f *bracketFixture) commissioner.NativeResults {
	t.Helper()
	out, err := f.s.NativeResults(t.Context(), bracketLeague, 2026, 1)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestResultsMemoReusesUntilALedgerWrite: a repeated results read is served from the memo, and the first
// read after a score change shows the change.
func TestResultsMemoReusesUntilALedgerWrite(t *testing.T) {
	t.Parallel()
	f := scoreCacheLeague(t, true)
	first := readResults(t, f)
	if hits, _, _ := f.s.results.stats(); hits != 0 {
		t.Fatalf("first read hit the memo %d times", hits)
	}
	again := readResults(t, f)
	if hits, _, _ := f.s.results.stats(); hits != 1 || !reflect.DeepEqual(again.Games, first.Games) {
		t.Fatalf("repeat read was not reused: hits=%d", hits)
	}
	changeScore(t, f, first.Games[0].Home, "memo-write")
	after := readResults(t, f)
	if reflect.DeepEqual(after.Scores, first.Scores) {
		t.Fatalf("read after a score change still shows the old scores: %+v", first.Games[0])
	}
	if after.Revision == first.Revision {
		t.Fatal("read after a write kept the old revision")
	}
}

// TestStandingsMemoReusesUntilALedgerWrite is the same contract for the season's standings.
func TestStandingsMemoReusesUntilALedgerWrite(t *testing.T) {
	t.Parallel()
	f := scoreCacheLeague(t, true)
	read := func() commissioner.NativeStandings {
		t.Helper()
		out, err := f.s.NativeStandings(t.Context(), bracketLeague, 2026)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	first := read()
	again := read()
	if hits, _, runs := f.s.standings.stats(); hits != 1 || runs != 1 || !reflect.DeepEqual(again, first) {
		t.Fatalf("repeat standings read was not reused: hits=%d runs=%d", hits, runs)
	}
	changeScore(t, f, readResults(t, f).Games[0].Home, "standings-write")
	if after := read(); after.Revision == first.Revision || reflect.DeepEqual(after, first) {
		t.Fatal("standings after a score change were not read afresh")
	}
}

// TestReadingBurstAfterAWriteComputesOnce: right after a score change every phone re-reads the same week at
// once; the reading is computed once and each caller gets its own copy.
func TestReadingBurstAfterAWriteComputesOnce(t *testing.T) {
	t.Parallel()
	f := scoreCacheLeague(t, true)
	first := readResults(t, f)
	if _, err := f.s.NativeStandings(t.Context(), bracketLeague, 2026); err != nil {
		t.Fatal(err)
	}
	changeScore(t, f, first.Games[0].Home, "burst-write")
	_, _, resultsBefore := f.s.results.stats()
	_, _, standingsBefore := f.s.standings.stats()
	const readers = 20
	// Hosted requests never join shareReading's flights, as on the server.
	hosted := commissioner.WithCredentialAdmission(t.Context(), nil)
	start := make(chan struct{})
	outs := make([]commissioner.NativeResults, readers)
	errs := make([]error, 2*readers)
	var wg sync.WaitGroup
	for i := range readers {
		wg.Go(func() {
			<-start
			outs[i], errs[i] = f.s.NativeResults(hosted, bracketLeague, 2026, 1)
		})
		wg.Go(func() {
			<-start
			_, errs[readers+i] = f.s.NativeStandings(hosted, bracketLeague, 2026)
		})
	}
	close(start)
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	_, _, resultsAfter := f.s.results.stats()
	_, _, standingsAfter := f.s.standings.stats()
	if got := fmt.Sprint(resultsAfter-resultsBefore, standingsAfter-standingsBefore); got != "1 1" {
		t.Fatalf("burst of %d readers computed results, standings %s times, want 1 1", readers, got)
	}
	// A kept results reading is frozen and shared read-only; it must still carry the new scores.
	if !outs[0].Frozen() || !outs[1].Frozen() || reflect.DeepEqual(outs[0].Scores, first.Scores) {
		t.Fatal("burst readers were not given the frozen reading or read the old scores")
	}
}

// TestResultsMemoLivePublishKeepsOtherWeekHit: publishing a live generation for week 2 must keep
// week 1's memo entry as a hit while week 2 reads fresh.
func TestResultsMemoLivePublishKeepsOtherWeekHit(t *testing.T) {
	t.Parallel()
	f := scoreCacheLeague(t, true)
	overlay := &LiveOverlay{}
	f.s.SetLiveOverlay(overlay)
	w1 := overlayTestGeneration("week1-final", 10000)
	if err := overlay.PublishClosed(w1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.NativeResults(t.Context(), bracketLeague, 2026, 1); err != nil {
		t.Fatal(err)
	}
	w2 := overlayTestGeneration("week2-a", 10000)
	w2.Week = 2
	line := w2.Lines["0099"]
	line.Week = 2
	w2.Lines["0099"] = line
	if err := overlay.Publish(w2); err != nil {
		t.Fatal(err)
	}
	hitsBefore, _, runsBefore := f.s.results.stats()
	if _, err := f.s.NativeResults(t.Context(), bracketLeague, 2026, 1); err != nil {
		t.Fatal(err)
	}
	hitsAfter, _, runsAfter := f.s.results.stats()
	if hitsAfter != hitsBefore+1 || runsAfter != runsBefore {
		t.Fatalf("live publish to week 2 invalidated week 1 memo: hits %d->%d runs %d->%d",
			hitsBefore, hitsAfter, runsBefore, runsAfter)
	}
	// A second live publish to week 2 still keeps week 1 as a hit.
	w2.ID = "week2-b"
	if err := overlay.Publish(w2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.NativeResults(t.Context(), bracketLeague, 2026, 1); err != nil {
		t.Fatal(err)
	}
	hitsFinal, _, runsFinal := f.s.results.stats()
	if hitsFinal != hitsAfter+1 || runsFinal != runsAfter {
		t.Fatalf("second live publish to week 2 invalidated week 1 memo: hits %d->%d runs %d->%d",
			hitsAfter, hitsFinal, runsAfter, runsFinal)
	}
}

// TestReadingMemoDropsAnAbandonedReading: a read cut short because its first caller left, without
// reporting an error (recordedStartersCache.apply), is neither shared with joiners nor kept.
func TestReadingMemoDropsAnAbandonedReading(t *testing.T) {
	t.Parallel()
	var m readingMemo[string]
	now := time.Now()
	full := func() (readingMemoKey, bool) { return readingMemoKey{revision: "r"}, true }
	started, release := make(chan struct{}), make(chan struct{})
	leaderCtx, leave := context.WithCancel(t.Context())
	defer leave()
	left := make(chan struct{})
	go func() {
		defer close(left)
		_, _ = m.load(leaderCtx, readingFlightKey{}, full, now, func() (string, error) {
			close(started)
			<-release
			return "truncated", nil // the read swallowed its cancelled context
		})
	}()
	<-started
	whole := func() (string, error) { return "full", nil }
	joined := make(chan string, 1)
	go func() {
		out, err := m.load(t.Context(), readingFlightKey{}, full, now, whole)
		if err != nil {
			t.Error(err)
		}
		joined <- out
	}()
	for waiting := 0; waiting < 2; time.Sleep(time.Millisecond) {
		m.flights.mu.Lock()
		waiting = m.flights.flights[readingFlightKey{}].waiters
		m.flights.mu.Unlock()
	}
	leave()
	<-left
	close(release)
	if got := <-joined; got != "full" {
		t.Fatalf("joiner was handed %q", got)
	}
	if got, err := m.load(t.Context(), readingFlightKey{}, full, now, whole); err != nil || got != "full" {
		t.Fatalf("memo kept %q: %v", got, err)
	}
}
