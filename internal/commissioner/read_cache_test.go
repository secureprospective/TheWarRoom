package commissioner

import (
	"encoding/json"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/governance"
	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
)

func mustCanonicalRecord(t *testing.T, entry, principal string, rev int64, at time.Time, cmd RawCommand) Record {
	t.Helper()
	b, err := json.Marshal(cmd)
	if err != nil {
		t.Fatalf("marshal %s: %v", entry, err)
	}
	return Record{
		Command:   cmd,
		Principal: principal,
		Canonical: string(b),
		Receipt:   Receipt{Entry: entry, Revision: rev, RecordedAt: at},
	}
}

func baseGovernanceRecords(t *testing.T) ([]Record, time.Time) {
	t.Helper()
	const league = "native.cache"
	create, err := RawCommand{
		League: league, Command: Create, Request: "create", Effective: "now", Visibility: "league",
		Args: RawArgs{Name: "Cache League", Preset: PresetDefault32, Source: SourceNative, Season: 2026, FranchiseCount: 2},
	}.Prepared()
	if err != nil {
		t.Fatalf("prepare create: %v", err)
	}
	t0 := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	recs := []Record{
		mustCanonicalRecord(t, "e1", "commish", 1, t0, create),
		mustCanonicalRecord(t, "e2", "commish", 2, t0.Add(time.Minute), RawCommand{
			League: league, Command: "commish.seat.replace", Request: "seat1", Effective: "now", Visibility: "league",
			Args: RawArgs{People: &RawPeople{Franchise: "franchise.01", Principal: "owner.a"}},
		}),
	}
	return recs, t0.Add(2 * time.Minute)
}

func TestGovernanceStateAtCacheAndParity(t *testing.T) {
	const league = "native.cache"

	t.Run("trailing non-mutating reuses GovernanceState cache", func(t *testing.T) {
		recs, closeAt := baseGovernanceRecords(t)
		recs = append(recs,
			mustCanonicalRecord(t, "e3", "owner.a", 3, closeAt.Add(time.Minute), RawCommand{
				League: league, Command: NotePost, Request: "note1", Effective: "now", Visibility: "league",
			}),
			mustCanonicalRecord(t, "e4", "commish", 4, closeAt.Add(2*time.Minute), RawCommand{
				League: league, Command: StatApprove, Request: "stat1", Effective: "now", Visibility: "league",
			}),
		)
		cached := WithReplayCache(recs)
		want, err := governanceFold(recs[:2])
		if err != nil {
			t.Fatalf("baseline fold: %v", err)
		}
		got, err := GovernanceStateAt(cached, closeAt)
		if err != nil {
			t.Fatalf("GovernanceStateAt: %v", err)
		}
		if !got.HoldsSeat(governance.FranchiseID("franchise.01"), governance.Principal("owner.a")) {
			t.Fatal("expected owner.a to hold franchise.01")
		}
		if got.HoldsSeat(governance.FranchiseID("franchise.01"), governance.Principal("owner.b")) !=
			want.HoldsSeat(governance.FranchiseID("franchise.01"), governance.Principal("owner.b")) {
			t.Fatal("seat mismatch vs baseline")
		}
		memo := memoFor(cached)
		if len(memo.atViews) != 0 {
			t.Fatalf("expected zero atViews entries when reusing GovernanceState cache, got %d", len(memo.atViews))
		}
		if len(memo.views) != 1 {
			t.Fatalf("expected 1 views entry, got %d", len(memo.views))
		}
	})

	t.Run("trailing seat replace returns pre-close seat and caches atViews", func(t *testing.T) {
		recs, closeAt := baseGovernanceRecords(t)
		recs = append(recs, mustCanonicalRecord(t, "e3", "commish", 3, closeAt.Add(time.Minute), RawCommand{
			League: league, Command: "commish.seat.replace", Request: "seat2", Effective: "now", Visibility: "league",
			Args: RawArgs{People: &RawPeople{Franchise: "franchise.01", Principal: "owner.b"}},
		}))
		cached := WithReplayCache(recs)
		got, err := GovernanceStateAt(cached, closeAt)
		if err != nil {
			t.Fatalf("GovernanceStateAt: %v", err)
		}
		if !got.HoldsSeat(governance.FranchiseID("franchise.01"), governance.Principal("owner.a")) {
			t.Fatal("expected pre-close owner.a to hold franchise.01")
		}
		if got.HoldsSeat(governance.FranchiseID("franchise.01"), governance.Principal("owner.b")) {
			t.Fatal("post-close owner.b leaked before closeAt")
		}
		memo := memoFor(cached)
		if len(memo.atViews) != 1 {
			t.Fatalf("expected 1 atViews entry, got %d", len(memo.atViews))
		}
	})

	t.Run("trailing revert of seat replace returns pre-close seat", func(t *testing.T) {
		recs, closeAt := baseGovernanceRecords(t)
		recs = append(recs, mustCanonicalRecord(t, "e3", "commish", 3, closeAt.Add(time.Minute), RawCommand{
			League: league, Command: Revert, Request: "rev1", Effective: "now", Visibility: "league",
			Args: RawArgs{Entry: "e2"},
		}))
		cached := WithReplayCache(recs)
		got, err := GovernanceStateAt(cached, closeAt)
		if err != nil {
			t.Fatalf("GovernanceStateAt: %v", err)
		}
		if !got.HoldsSeat(governance.FranchiseID("franchise.01"), governance.Principal("owner.a")) {
			t.Fatal("post-close revert leaked before closeAt")
		}
	})

	t.Run("non-monotonic timestamps fallback", func(t *testing.T) {
		recs, closeAt := baseGovernanceRecords(t)
		recs = append(recs,
			mustCanonicalRecord(t, "e3", "commish", 3, closeAt.Add(5*time.Minute), RawCommand{
				League: league, Command: "commish.seat.replace", Request: "seat-late", Effective: "now", Visibility: "league",
				Args: RawArgs{People: &RawPeople{Franchise: "franchise.01", Principal: "owner.late"}},
			}),
			mustCanonicalRecord(t, "e4", "commish", 4, closeAt.Add(-30*time.Second), RawCommand{
				League: league, Command: "commish.seat.replace", Request: "seat-early", Effective: "now", Visibility: "league",
				Args: RawArgs{People: &RawPeople{Franchise: "franchise.01", Principal: "owner.early"}},
			}),
		)
		cached := WithReplayCache(recs)
		got, err := GovernanceStateAt(cached, closeAt)
		if err != nil {
			t.Fatalf("GovernanceStateAt: %v", err)
		}
		if !got.HoldsSeat(governance.FranchiseID("franchise.01"), governance.Principal("owner.early")) {
			t.Fatal("expected owner.early recorded before closeAt")
		}
		if got.HoldsSeat(governance.FranchiseID("franchise.01"), governance.Principal("owner.late")) {
			t.Fatal("owner.late leaked before closeAt")
		}
		if len(memoFor(cached).atViews) != 0 {
			t.Fatal("non-monotonic ledger should not populate atViews")
		}
	})

	t.Run("concurrent reads are race-free", func(t *testing.T) {
		recs, closeAt := baseGovernanceRecords(t)
		recs = append(recs, mustCanonicalRecord(t, "e3", "commish", 3, closeAt.Add(time.Minute), RawCommand{
			League: league, Command: "commish.seat.replace", Request: "seat2", Effective: "now", Visibility: "league",
			Args: RawArgs{People: &RawPeople{Franchise: "franchise.01", Principal: "owner.b"}},
		}))
		cached := WithReplayCache(recs)
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				for range 20 {
					s, err := GovernanceStateAt(cached, closeAt)
					if err != nil {
						t.Errorf("GovernanceStateAt: %v", err)
						return
					}
					if !s.HoldsSeat(governance.FranchiseID("franchise.01"), governance.Principal("owner.a")) {
						t.Errorf("missing owner.a")
						return
					}
					if _, err := GovernanceState(cached); err != nil {
						t.Errorf("GovernanceState: %v", err)
						return
					}
				}
			})
		}
		wg.Wait()
	})
}

func TestRecordedLineupCacheMatchesScan(t *testing.T) {
	const league = "native.cache"
	t0 := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	recs := []Record{
		mustCanonicalRecord(t, "l1", "owner.a", 1, t0, RawCommand{
			League: league, Command: LineupSet, Request: "lineup.1", Effective: "now", Visibility: "league",
			Args: RawArgs{Lineup: &RawLineupChange{Franchise: "franchise.01", Season: 2026, Week: 1, Starters: []string{"1001", "1002"}}},
		}),
		mustCanonicalRecord(t, "l2", "commish", 2, t0.Add(time.Minute), RawCommand{
			League: league, Command: LineupCorrect, Request: "lineup.2", Reason: "fix", Effective: "now", Visibility: "league",
			Args: RawArgs{Lineup: &RawLineupChange{Franchise: "franchise.01", Season: 2026, Week: 1, Starters: []string{"1003", "1004"}}},
		}),
		mustCanonicalRecord(t, "r1", "commish", 3, t0.Add(2*time.Minute), RawCommand{
			League: league, Command: Revert, Request: "rev.2", Effective: "now", Visibility: "league",
			Args: RawArgs{Entry: "l2"},
		}),
		mustCanonicalRecord(t, "l3", "owner.b", 4, t0.Add(3*time.Minute), RawCommand{
			League: league, Command: LineupSet, Request: "lineup.3", Effective: "now", Visibility: "league",
			Args: RawArgs{Lineup: &RawLineupChange{Franchise: "franchise.02", Season: 2026, Week: 1, Starters: []string{"2001"}}},
		}),
	}
	cached := WithReplayCache(recs)

	for _, q := range []struct {
		franchise string
		season    int
		week      int
	}{
		{"franchise.01", 2026, 1},
		{"franchise.02", 2026, 1},
		{"franchise.03", 2026, 1},
	} {
		want, wantOK, wantErr := RecordedLineupFor(recs, q.franchise, q.season, q.week)
		got, gotOK, gotErr := RecordedLineupFor(cached, q.franchise, q.season, q.week)
		if wantErr != nil || gotErr != nil || wantOK != gotOK || !reflect.DeepEqual(want, got) {
			t.Fatalf("lineup mismatch for %v: got (%v, %v, %v) want (%v, %v, %v)", q, got, gotOK, gotErr, want, wantOK, wantErr)
		}
	}

	got, ok, err := RecordedLineupFor(cached, "franchise.01", 2026, 1)
	if err != nil || !ok {
		t.Fatalf("expected lineup: ok=%v err=%v", ok, err)
	}
	got.Starters[0] = "MUTATED"
	again, _, _ := RecordedLineupFor(cached, "franchise.01", 2026, 1)
	if again.Starters[0] != "1001" {
		t.Fatalf("caller mutated cached Starters slice: %v", again.Starters)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 20 {
				l, ok, err := RecordedLineupFor(cached, "franchise.01", 2026, 1)
				if err != nil || !ok || l.Starters[0] != "1001" {
					t.Errorf("concurrent lineup mismatch: %v %v %v", l, ok, err)
					return
				}
			}
		})
	}
	wg.Wait()

	bad := append(append([]Record{}, recs...), mustCanonicalRecord(t, "bad", "owner.a", 5, t0.Add(4*time.Minute), RawCommand{
		League: league, Command: LineupSet, Request: "lineup.bad", Effective: "now", Visibility: "league",
	}))
	badCached := WithReplayCache(bad)
	_, _, wantErr := RecordedLineupFor(bad, "franchise.02", 2026, 1)
	_, _, gotErr := RecordedLineupFor(badCached, "franchise.02", 2026, 1)
	if wantErr == nil || gotErr == nil || wantErr.Error() != gotErr.Error() {
		t.Fatalf("malformed lineup error mismatch: got %v want %v", gotErr, wantErr)
	}
}

func TestScoreChangesCacheMatchesScan(t *testing.T) {
	const league = "native.cache"
	t0 := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	d1, d2 := leaguerules.Decimal(25000), leaguerules.Decimal(-10000)
	recs := []Record{
		mustCanonicalRecord(t, "s1", "commish", 1, t0, RawCommand{
			League: league, Command: PlayerPosition, Request: "pos.1", Reason: "rb", Effective: "now", Visibility: "league",
			Args: RawArgs{Score: &RawScoreChange{Player: "1001", Position: leaguerules.RB}},
		}),
		mustCanonicalRecord(t, "s2", "commish", 2, t0.Add(time.Minute), RawCommand{
			League: league, Command: ScorePlayer, Request: "sp.1", Reason: "bonus", Effective: "now", Visibility: "league",
			Args: RawArgs{Score: &RawScoreChange{Player: "1001", Season: 2026, Week: 1, Delta: &d1}},
		}),
		mustCanonicalRecord(t, "s3", "commish", 3, t0.Add(2*time.Minute), RawCommand{
			League: league, Command: ScorePlayer, Request: "sp.2", Reason: "undo me", Effective: "now", Visibility: "league",
			Args: RawArgs{Score: &RawScoreChange{Player: "1001", Season: 2026, Week: 1, Delta: &d2}},
		}),
		mustCanonicalRecord(t, "r1", "commish", 4, t0.Add(3*time.Minute), RawCommand{
			League: league, Command: Revert, Request: "rev.3", Effective: "now", Visibility: "league",
			Args: RawArgs{Entry: "s3"},
		}),
		mustCanonicalRecord(t, "f1", "commish", 5, t0.Add(4*time.Minute), RawCommand{
			League: league, Command: ScoreFranchise, Request: "sf.1", Reason: "penalty", Effective: "now", Visibility: "league",
			Args: RawArgs{Score: &RawScoreChange{Franchise: "franchise.01", Season: 2026, Week: 1, Delta: &d2}},
		}),
	}
	cached := WithReplayCache(recs)

	wantP, wantPErr := PlayerScoreChanges(recs, "1001", 2026, 1)
	gotP, gotPErr := PlayerScoreChanges(cached, "1001", 2026, 1)
	if wantPErr != nil || gotPErr != nil || !reflect.DeepEqual(wantP, gotP) {
		t.Fatalf("player score changes mismatch: got (%v, %v) want (%v, %v)", gotP, gotPErr, wantP, wantPErr)
	}
	gotP.Changes[0].Status = "MUTATED"
	againP, err := PlayerScoreChanges(cached, "1001", 2026, 1)
	if err != nil || againP.Changes[0].Status != "Applied" {
		t.Fatalf("caller mutated cached score changes: %v err=%v", againP, err)
	}

	wantF, wantFErr := FranchiseScoreChanges(recs, "franchise.01", 2026, 1)
	gotF, gotFErr := FranchiseScoreChanges(cached, "franchise.01", 2026, 1)
	if wantFErr != nil || gotFErr != nil || !reflect.DeepEqual(wantF, gotF) {
		t.Fatalf("franchise score changes mismatch: got (%v, %v) want (%v, %v)", gotF, gotFErr, wantF, wantFErr)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 20 {
				p, err := PlayerScoreChanges(cached, "1001", 2026, 1)
				if err != nil || p.Delta != d1 {
					t.Errorf("concurrent player score mismatch: %v %v", p, err)
					return
				}
				f, err := FranchiseScoreChanges(cached, "franchise.01", 2026, 1)
				if err != nil || f.Delta != d2 {
					t.Errorf("concurrent franchise score mismatch: %v %v", f, err)
					return
				}
			}
		})
	}
	wg.Wait()

	bad := append(append([]Record{}, recs...), mustCanonicalRecord(t, "bad", "commish", 6, t0.Add(5*time.Minute), RawCommand{
		League: league, Command: ScorePlayer, Request: "sp.bad", Effective: "now", Visibility: "league",
	}))
	badCached := WithReplayCache(bad)
	_, wantErr := PlayerScoreChanges(bad, "1001", 2026, 1)
	_, gotErr := PlayerScoreChanges(badCached, "1001", 2026, 1)
	if wantErr == nil || gotErr == nil || wantErr.Error() != gotErr.Error() {
		t.Fatalf("malformed score error mismatch: got %v want %v", gotErr, wantErr)
	}
}
