package history

import (
	"context"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
)

func autodraftArgs(franchise, auto string) commissioner.RawArgs {
	return commissioner.RawArgs{Draft: &commissioner.RawDraftArgs{Season: 2026, Startup: true,
		Act: &commissioner.RawDraftAct{Franchise: franchise, Auto: auto}}}
}

func TestAutodraftPicksAtOnceOnlyForTheOwnerWhoTurnedItOn(t *testing.T) {
	facts := testFacts(6)
	f := newAutoPickFixture(t, "native.autodraft", commissioner.PresetDefault32, 2, 1, "",
		[]string{"franchise.01", "franchise.02"}, facts)
	f.seat("franchise.01", "owner.one")
	f.seat("franchise.02", "owner.two")
	f.setRule("draft.onExpire", `"wait"`)
	f.setRule("draft.clock", "10000000000")
	f.openStartup()
	rank := fixedDraftRanking{order: []string{"1001", "1002"}}
	process := func() {
		t.Helper()
		if err := f.s.ProcessDueAutoPicks(t.Context(), f.league, f.c.now, facts, rank); err != nil {
			t.Fatal(err)
		}
	}
	recs, err := f.s.nativeRecords(t.Context(), f.league)
	if err != nil {
		t.Fatal(err)
	}
	raw := commissioner.RawCommand{League: f.league, Command: commissioner.DraftAutodraft,
		Args: autodraftArgs("franchise.01", commissioner.AutodraftOn), Expected: int64(len(recs)),
		Request: "req.steal", Effective: "now", Visibility: "league"}
	if _, err := f.s.ExecuteCommissionerWithFacts(t.Context(), raw, "owner.two", nil, facts,
		time.UTC); err == nil {
		t.Fatal("another owner switched autodraft on for franchise.01")
	}
	process()
	if f.draftReading("franchise.01").Draft.Picks[0].Player != "" {
		t.Fatal("picked for a seated owner with autodraft off before the deadline")
	}
	f.s.SetDraftQueues(func(_ context.Context, _, franchise string) ([]string, error) {
		if franchise == "franchise.01" {
			return []string{"9999", "1002"}, nil // 9999 is not in the pool
		}
		return nil, nil
	})
	stale := commissioner.RawCommand{League: f.league, Command: commissioner.DraftAutodraft,
		Args: autodraftArgs("franchise.01", commissioner.AutodraftOn), Expected: 1, Request: "req.on",
		Reason: "Autodraft on", Effective: "now", Visibility: "league"}
	if _, err := f.s.ExecuteCommissionerWithFacts(t.Context(), stale, "owner.one", nil, facts,
		time.UTC); err != nil {
		t.Fatalf("autodraft refused from an older view of the league: %v", err)
	}
	process()
	d := f.draftReading("franchise.01")
	if d.Draft.Picks[0].Player != "1002" {
		t.Fatalf("autodraft did not take the first legal queued player at once: %+v", d.Draft.Picks)
	}
	if d.Draft.OnClock == nil || d.Draft.OnClock.Owner != "franchise.02" {
		t.Fatalf("franchise.02, autodraft off, should be on the clock: %+v", d.Draft.OnClock)
	}
}
