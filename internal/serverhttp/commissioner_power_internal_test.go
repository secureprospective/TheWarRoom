package serverhttp

import (
	"testing"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/governance"
)

// ADR 0009: a commissioner who owns a team needs a fresh authenticator code only for commissioner powers.
// Reads every member sees and actions for the team they own need only the session; reads that show a
// commissioner more, actions for any other team (a caretaker seat included) and commissioner commands keep
// the proof. A commissioner who owns no team keeps the proof for everything.
func TestAuthenticatorProofOnlyForCommissionerPowers(t *testing.T) {
	t.Parallel()
	owner, err := governance.Replay([]governance.Event{
		governance.LeagueCreated{Creator: "boss", Franchises: []governance.FranchiseID{"f1", "f2", "f3"}},
		governance.SeatReplaced{Franchise: "f1", Principal: "boss"},
		governance.SeatReplaced{Franchise: "f2", Principal: "other"},
		governance.CaretakerSeated{Franchise: "f3", Principal: "boss"},
	})
	if err != nil {
		t.Fatal(err)
	}
	solo, err := governance.Replay([]governance.Event{
		governance.LeagueCreated{Creator: "boss", Franchises: []governance.FranchiseID{"f1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	read := func(op string) commissioner.Access { return commissioner.Access{Mode: "read", Operation: op} }
	act := func(command, franchise string) commissioner.Access {
		return commissioner.Access{Mode: "execute", Operation: command, Raw: commissioner.RawCommand{Command: command,
			Args: commissioner.RawArgs{Draft: &commissioner.RawDraftArgs{Season: 2026, Startup: true,
				Act: &commissioner.RawDraftAct{Franchise: franchise, Player: "1001", Amount: 1}}}}}
	}
	pick := func(franchise string) commissioner.Access {
		return commissioner.Access{Mode: "execute", Operation: commissioner.DraftPick,
			DraftPick: &commissioner.DraftPickInput{Franchise: franchise, Player: "1001"}}
	}
	for _, tc := range []struct {
		name   string
		policy governance.State
		access commissioner.Access
		proof  bool
	}{
		{"owner reads the draft room", owner, read("draft.read"), false},
		{"owner reads their own queue", owner, commissioner.Access{Mode: "read", Operation: "draft.queue.read",
			Franchise: "f1"}, false},
		{"commissioner ledger view", owner, read("commish.ledger.read"), true},
		{"own team's lineup", owner, commissioner.Access{Mode: "read", Operation: "lineup.read", Franchise: "f1"}, false},
		{"another team's lineup", owner, commissioner.Access{Mode: "read", Operation: "lineup.read",
			Franchise: "f2"}, true},
		{"people view", owner, read("commish.people.read"), true},
		{"unsettled stats queue", owner, read("stats.queue.read"), true},
		{"bid for own team", owner, act(commissioner.DraftBid, "f1"), false},
		{"nominate for own team", owner, act(commissioner.DraftNominate, "f1"), false},
		{"autodraft own team", owner, act(commissioner.DraftAutodraft, "f1"), false},
		{"bid for another owner's team", owner, act(commissioner.DraftBid, "f2"), true},
		{"pick for own team", owner, pick("f1"), false},
		{"pick as caretaker of an empty team", owner, pick("f3"), true},
		{"queue for another team", owner, commissioner.Access{Mode: "execute", Operation: "draft.queue.set",
			Franchise: "f2"}, true},
		{"rule change", owner, commissioner.Access{Mode: "execute", Operation: commissioner.RulesSet,
			Raw: commissioner.RawCommand{Command: commissioner.RulesSet}}, true},
		{"commissioner with no team reads", solo, read("draft.read"), true},
		{"backdated cut on own team", owner, commissioner.Access{Mode: "execute", Operation: commissioner.RosterCut,
			Raw: commissioner.RawCommand{Command: commissioner.RosterCut, Effective: "2026-01-01T00:00:00Z",
				Args: commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Franchise: "f1", Player: "1001"}}}}, true},
		{"cut on own team now", owner, commissioner.Access{Mode: "execute", Operation: commissioner.RosterCut,
			Raw: commissioner.RawCommand{Command: commissioner.RosterCut, Effective: "now",
				Args: commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Franchise: "f1", Player: "1001"}}}}, false},
		{"rules read the same for everyone", owner, read("commish.rules.read"), false},
		{"a new commissioner reading keeps the proof", owner, read("commish.someday.read"), true},
	} {
		if got := commissionerPower(tc.access, tc.policy, "boss"); got != tc.proof {
			t.Errorf("%s: proof needed = %v, want %v", tc.name, got, tc.proof)
		}
	}
}
