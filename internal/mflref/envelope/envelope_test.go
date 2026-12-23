package envelope

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/domain"
	"github.com/secureprospective/TheWarRoom/internal/playerid"
	"github.com/secureprospective/TheWarRoom/internal/snapshot"
)

func testEnvelope(t *testing.T) (Envelope, time.Time, snapshot.Snapshot) {
	t.Helper()
	at := time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)
	id, err := playerid.New("0531")
	if err != nil {
		t.Fatal(err)
	}
	e, err := New(at, Spec{
		Intent: "roster.ir", LeagueID: "1", FranchiseID: "0001",
		Subject:  Subject{Players: []playerid.PlayerID{id}},
		Expected: ExpectedChange{Player: id, RosterStatus: domain.RosterIR},
		Gravity:  G2, Undo: Reversible, Target: Target{Kind: Mapped, URL: "https://fixture.invalid/options?O=18"},
	}, func() string { return "id" })
	if err != nil {
		t.Fatal(err)
	}
	roster := snapshot.Roster{FranchiseID: "0001",
		Players: []snapshot.RosterPlayer{{ID: id, RosterStatus: domain.RosterActive}}}
	fresh := domain.Freshness{State: domain.FreshLive, FetchedAt: at.Format(time.RFC3339)}
	snap := snapshot.Snapshot{Rosters: snapshot.Sourced[[]snapshot.Roster]{
		Value: []snapshot.Roster{roster}, Provenance: snapshot.Provenance{Freshness: fresh},
	}}
	return e, at, snap
}

func TestDeadlineStaleAndValueIsolation(t *testing.T) {
	e, at, _ := testEnvelope(t)
	deadline := at
	e.spec.Deadline = &deadline
	e.state = Ready
	e, err := e.HandOff(at)
	if err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		event Event
		want  State
	}{{NoChange, NotYetDone}, {Invalidate, Stale}} {
		obsAt := at.Add(time.Duration(i+1) * time.Minute)
		e, err = e.move(obsAt, tc.event, "test")
		if err != nil || e.State() != tc.want {
			t.Fatalf("%+v %v", e, err)
		}
	}
	if _, err := e.HandOff(at.Add(time.Hour)); err == nil {
		t.Fatal("stale handed off")
	}
	rebased, err := e.move(at.Add(time.Hour), Rebase, "explicit revalidation required")
	if err != nil || rebased.State() != Draft {
		t.Fatal(rebased, err)
	}
	log := NewMemoryLog()
	if err := log.Append(e); err != nil {
		t.Fatal(err)
	}
	receipt := e.Receipt()
	receipt.Spec.Subject.Players[0] = playerid.PlayerID{}
	receipt.Audit[0].Note = "mutated"
	*receipt.Spec.Deadline = time.Time{}
	if reflect.DeepEqual(receipt, e.Receipt()) {
		t.Fatal("receipt aliases envelope")
	}
	listed := log.List(Filter{LeagueID: "1"})
	listed[0].Audit[0].Note = "mutated"
	if log.List(Filter{})[0].Audit[0].Note == "mutated" || len(log.List(Filter{LeagueID: "2"})) != 0 {
		t.Fatal("audit log isolation/filter")
	}
}

func TestConstructorAndZeroValueRejectInvalid(t *testing.T) {
	e, at, _ := testEnvelope(t)
	for name, mutate := range map[string]func(*Spec){
		"no intent":       func(s *Spec) { s.Intent = "" },
		"bad gravity":     func(s *Spec) { s.Gravity = "G9" },
		"bad undo":        func(s *Spec) { s.Undo = "maybe" },
		"no subject":      func(s *Spec) { s.Subject.Players = nil },
		"no status":       func(s *Spec) { s.Expected.RosterStatus = "" },
		"http target":     func(s *Spec) { s.Target.URL = "http://fixture.invalid" },
		"unmapped w/ URL": func(s *Spec) { s.Target = Target{Kind: Unmapped, URL: "https://fixture.invalid"} },
	} {
		s := e.Receipt().Spec
		mutate(&s)
		if _, err := New(at, s, func() string { return "id" }); err == nil {
			t.Fatal("invalid spec accepted:", name)
		}
	}
	if _, err := New(at, e.spec, func() string { return "" }); err == nil {
		t.Fatal("empty ID")
	}
	if _, err := (Envelope{}).HandOff(at); err == nil {
		t.Fatal("zero envelope")
	}
	if _, err := e.move(at.Add(-time.Second), ChecksPass, ""); err == nil {
		t.Fatal("time reversed")
	}
}

func TestRestoreReplaysAndRejectsCorruption(t *testing.T) {
	e, at, _ := testEnvelope(t)
	ready, err := e.move(at.Add(time.Second), ChecksPass, "ok")
	if err != nil {
		t.Fatal(err)
	}
	handed, err := ready.HandOff(at.Add(2 * time.Second))
	if err != nil {
		t.Fatal(err)
	}
	landed, err := handed.move(at.Add(3*time.Second), Match, "landed")
	if err != nil {
		t.Fatal(err)
	}
	r := landed.Receipt()
	restored, err := Restore(landed.ID(), landed.Created(), r.Spec, r.Audit)
	if err != nil || !reflect.DeepEqual(restored, landed) {
		t.Fatalf("restore: %+v, %v", restored, err)
	}
	for name, corrupt := range map[string]func([]AuditEntry){
		"wrong From":    func(a []AuditEntry) { a[1].From = Draft },
		"wrong To":      func(a []AuditEntry) { a[1].To = Landed },
		"backwards":     func(a []AuditEntry) { a[1].At = at },
		"unknown event": func(a []AuditEntry) { a[1].Event = "bogus" },
	} {
		t.Run(name, func(t *testing.T) {
			audit := append([]AuditEntry{}, r.Audit...)
			corrupt(audit)
			if _, err := Restore(landed.ID(), at, r.Spec, audit); err == nil ||
				!strings.Contains(err.Error(), "entry 1") {
				t.Fatalf("corruption: %v", err)
			}
		})
	}
	early := append([]AuditEntry{}, r.Audit...)
	early[0].At = at.Add(-time.Second)
	if _, err := Restore(landed.ID(), at, r.Spec, early); err == nil ||
		!strings.Contains(err.Error(), "entry 0") {
		t.Fatalf("before created: %v", err)
	}
	bad := r.Spec
	bad.Intent = ""
	if _, err := Restore(landed.ID(), at, bad, r.Audit); err == nil {
		t.Fatal("invalid spec restored")
	}
	r.Audit[0].Note = "mutated"
	if reflect.DeepEqual(r.Audit, restored.Receipt().Audit) {
		t.Fatal("restored audit aliases input")
	}
}

func TestRestoreNormalizesLegacyIntents(t *testing.T) {
	id := mustTestID(t)
	at := time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)
	spec := Spec{
		Intent: "lineup.set", LeagueID: "1", FranchiseID: "0001",
		Subject:  Subject{Players: []playerid.PlayerID{id}},
		Expected: ExpectedChange{Lineup: &ExpectedLineup{Week: 1, Starters: []playerid.PlayerID{id}}},
		Gravity:  G1, Undo: Reversible, Target: Target{Kind: Mapped, URL: "https://fixture.invalid/lineup"},
	}
	got, err := Restore("legacy-1", at, spec, nil)
	if err != nil || got.Receipt().Spec.Intent != "mfl.lineup.set" {
		t.Fatalf("legacy intent restore: %+v, %v", got.Receipt(), err)
	}
}

func mustTestID(t *testing.T) playerid.PlayerID {
	t.Helper()
	id, err := playerid.New("0531")
	if err != nil {
		t.Fatal(err)
	}
	return id
}
