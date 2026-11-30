package leagueservice

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/db"
	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
	"github.com/secureprospective/TheWarRoom/internal/measures"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
	"github.com/secureprospective/TheWarRoom/internal/store/history"
)

// The hosted worker runs a startup auction among computer teams from start to finish, through the same
// admission the live server uses: it nominates, bids and records each sale when the bid clock runs out.
func TestDueWorkerRunsAComputerAuction(t *testing.T) {
	t.Parallel()
	const league = "native.workerauction"
	clock := &dueTestClock{}
	clock.instant.Store(time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC).UnixNano())
	pools, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "history.db"), history.SchemaVersion())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	store := history.New(pools, &measures.Registry{})
	if err := store.Initialize(t.Context()); err != nil {
		t.Fatal(err)
	}
	store.SetClock(clock.Now)
	facts := nativecheck.Facts{
		"1001": {Name: "Alpha", Position: leaguerules.QB, Team: "KC"},
		"1002": {Name: "Beta", Position: leaguerules.WR, Team: "MIN"},
		"1003": {Name: "Gamma", Position: leaguerules.RB, Team: "DET"},
	}
	exec := func(cmd string, args commissioner.RawArgs) {
		t.Helper()
		events, err := store.Events(t.Context(), league, commissioner.Stream, 0)
		if err != nil {
			t.Fatal(err)
		}
		raw := commissioner.RawCommand{League: league, Command: cmd, Args: args,
			Expected: int64(len(events)), Request: fmt.Sprintf("w.%d.%s", len(events), cmd),
			Reason: "Setup", Effective: "now", Visibility: "league"}
		if _, err := store.ExecuteCommissionerWithFacts(t.Context(), raw, "creator", nil, facts, time.UTC); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
	}
	exec(commissioner.Create, commissioner.RawArgs{Name: "Worker Auction",
		Preset: commissioner.PresetDefault32, Source: commissioner.SourceNative, Season: 2026, FranchiseCount: 2})
	exec(commissioner.RulesSet, commissioner.RawArgs{Field: "draft.startupRounds", Value: json.RawMessage("1")})
	exec(commissioner.RulesSet, commissioner.RawArgs{Field: "draft.startupMethod", Value: json.RawMessage(`"auction"`)})
	exec(commissioner.DraftStartupOpen, commissioner.RawArgs{
		Draft: &commissioner.RawDraftArgs{Season: 2026, Startup: true}})
	clock.instant.Add(int64(time.Second))

	worker := NewDueWorkerWithRanking(history.NewOneFile(store),
		func() nativecheck.Facts { return facts }, clock, workerFixedRank{order: []string{"1002", "1001", "1003"}})
	read := func() *commissioner.DraftAuction {
		t.Helper()
		r, err := store.NativeDraft(t.Context(), commissioner.RawNativeDraftScope{
			League: league, Season: 2026, Franchise: "franchise.01", At: clock.Now(), Startup: true,
		}, time.UTC, facts)
		if err != nil || r.Auction == nil {
			t.Fatalf("auction reading: %v %+v", err, r.Auction)
		}
		return r.Auction
	}
	// After the first pass a player is up: the worker's next wake is his bid clock running out, not its
	// routine check a minute later.
	if _, err := worker.step(t.Context()); err != nil {
		t.Fatalf("first worker pass: %v", err)
	}
	up := read()
	if up.Block == nil {
		t.Fatalf("no player up after the first pass: %+v", up)
	}
	if next, err := worker.processLeague(t.Context(), league); err != nil || !next.Equal(up.Block.Deadline) {
		t.Fatalf("next wake %v (%v), want the bid clock %v", next, err, up.Block.Deadline)
	}
	// Each pass: the bid clock (30 seconds by default) runs out between passes; the last pass records the
	// sale the room already shows once the final clock ran out.
	for pass := range 4 {
		if _, err := worker.step(t.Context()); err != nil {
			t.Fatalf("worker pass %d: %v", pass, err)
		}
		clock.instant.Add(int64(31 * time.Second))
	}
	a := read()
	if a.Phase != "done" || len(a.Sales) != 2 {
		t.Fatalf("the worker did not finish the auction: %+v", a)
	}
	if a.Sales[0].Player != "1002" || a.Sales[1].Player != "1001" {
		t.Fatalf("computer teams should buy the best players first: %+v", a.Sales)
	}
	assets, err := store.NativeAssets(t.Context(), league)
	if err != nil || len(assets.Snapshot.Players) != 2 {
		t.Fatalf("both sales should be on rosters: %v %+v", err, assets.Snapshot.Players)
	}
}
