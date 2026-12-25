package commissioner

import (
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestExtendReplayCacheRulesParity(t *testing.T) {
	t.Parallel()
	const league = "native.cache"
	base, baseAt := baseGovernanceRecords(t)
	t0 := baseAt.Add(time.Minute)
	prior := WithReplayCache(base)

	wantBase, err := rulesInForce(prior, 2026, t0)
	if err != nil {
		t.Fatalf("baseline rulesInForce: %v", err)
	}
	gotBase, err := RulesInForce(prior, 2026, t0)
	if err != nil {
		t.Fatalf("cached RulesInForce: %v", err)
	}
	if !reflect.DeepEqual(gotBase, wantBase) {
		t.Fatalf("base RulesInForce mismatch")
	}
	priorMemo := memoFor(prior)
	if priorMemo == nil || priorMemo.rules == nil {
		t.Fatal("expected initialized rulesCache on prior")
	}

	nonRule := []struct {
		name string
		cmd  RawCommand
	}{
		{"DraftPick", RawCommand{League: league, Command: DraftPick, Request: "dp1", Effective: "now", Visibility: "league"}},
		{"NotePost", RawCommand{League: league, Command: NotePost, Request: "np1", Effective: "now", Visibility: "league"}},
		{"LineupSet", RawCommand{League: league, Command: LineupSet, Request: "ls1", Effective: "now", Visibility: "league"}},
		{"StatApprove", RawCommand{League: league, Command: StatApprove, Request: "sa1", Effective: "now", Visibility: "league"}},
	}

	extended := slices.Clone(prior)
	for i, tc := range nonRule {
		extended = append(extended, mustCanonicalRecord(t, "nr."+tc.name, "owner.a", int64(3+i),
			t0.Add(time.Duration(i+1)*time.Minute), tc.cmd))
	}
	extCached := ExtendReplayCache(prior, extended)
	extMemo := memoFor(extCached)
	if extMemo == nil || extMemo.rules != priorMemo.rules {
		t.Fatalf("non-rule ExtendReplayCache should reuse prior *rulesCache pointer")
	}
	for _, at := range []time.Time{t0, t0.Add(2 * time.Minute), t0.Add(10 * time.Minute)} {
		got, err := RulesInForce(extCached, 2026, at)
		if err != nil {
			t.Fatalf("extended RulesInForce(%v): %v", at, err)
		}
		want, err := rulesInForce(extCached, 2026, at)
		if err != nil {
			t.Fatalf("extended uncached rulesInForce(%v): %v", at, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("extended RulesInForce(%v) mismatch", at)
		}
	}

	// memoForPrefix fallback: appending a non-rule record directly without ExtendReplayCache still hits priorMemo.rules.
	prefixNonRule := append(slices.Clone(prior), mustCanonicalRecord(t, "nr.prefix", "owner.a", 3,
		t0.Add(time.Minute), nonRule[1].cmd))
	gotPrefix, err := RulesInForce(prefixNonRule, 2026, t0.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("prefix non-rule RulesInForce: %v", err)
	}
	wantPrefix, err := rulesInForce(prefixNonRule, 2026, t0.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("prefix non-rule uncached: %v", err)
	}
	if !reflect.DeepEqual(gotPrefix, wantPrefix) {
		t.Fatal("prefix non-rule RulesInForce mismatch")
	}

	// Every ruleRelevantRecord command must invalidate and allocate a fresh *rulesCache.
	ruleCmds := []string{
		Create, NativeSeed, Cutover, SeasonRollover, RulesSet, ContractActionSet,
		WindowSet, WindowMove, WindowRemove, DraftOrderPattern, DraftOrderTiebreak,
		Revert, CorrectTransaction, DraftRevert,
	}
	for i, cmdName := range ruleCmds {
		args := RawArgs{}
		switch cmdName {
		case CorrectTransaction:
			args.Correction = &RawCorrection{Entry: "e999"}
		case DraftRevert:
			args.Draft = &RawDraftArgs{Season: 2026, Act: &RawDraftAct{To: "e999"}}
		}
		rec := mustCanonicalRecord(t, "rc."+cmdName, "commish", int64(3+i), t0.Add(time.Minute), RawCommand{
			League: league, Command: cmdName, Request: "req." + cmdName, Effective: "now", Visibility: "league",
			Args: args,
		})
		if !ruleRelevantRecord(rec) {
			t.Fatalf("ruleRelevantRecord(%q) = false, want true", cmdName)
		}
		withRule := append(slices.Clone(prior), rec)
		rebuilt := ExtendReplayCache(prior, withRule)
		rebuiltMemo := memoFor(rebuilt)
		if rebuiltMemo == nil || rebuiltMemo.rules == nil {
			t.Fatalf("missing rulesCache for %s", cmdName)
		}
		if rebuiltMemo.rules == priorMemo.rules {
			t.Fatalf("ExtendReplayCache reused *rulesCache across rule-relevant command %s", cmdName)
		}
	}

	// Concurrent reads across prior and extended slices sharing *rulesCache.
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			target := prior
			if id%2 == 1 {
				target = extCached
			}
			for j := range 20 {
				at := t0.Add(time.Duration(j) * time.Second)
				got, err := RulesInForce(target, 2026, at)
				if err != nil {
					t.Errorf("concurrent RulesInForce: %v", err)
					return
				}
				if !reflect.DeepEqual(got, wantBase) {
					t.Errorf("concurrent RulesInForce mismatch at %v", at)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}
