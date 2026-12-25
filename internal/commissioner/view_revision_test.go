package commissioner

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/governance"
	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

func referenceRecipientRevision(records []Record, principal string, at time.Time) int64 {
	if len(records) == 0 {
		return 0
	}
	league := records[0].Command.League
	state, err := GovernanceState(records)
	privileged := err == nil && privilegedLedgerReader(league, principal, GovernanceAuthorizer{State: state})
	rules, rulesErr := RulesNow(records, at)
	mode, modeErr := nativecheck.BidMode(rules.Bids, leaguerules.UFAProcess)
	open := rulesErr == nil && modeErr == nil && mode == leaguerules.Open
	roots := reversalRoots(records)
	ids := []string{league, PrincipalFor(records, principal)}
	who := governance.Principal(PrincipalFor(records, principal))
	holds := func(franchise string) bool {
		return err == nil && state.HoldsSeat(governance.FranchiseID(franchise), who)
	}
	for _, r := range records {
		target := records[roots[r.Receipt.Entry]]
		own := SamePrincipal(records, target.Principal, principal) || SamePrincipal(records, r.Principal, principal)
		publicContractEffect := target.Command.Command == ContractDecisionSet
		if own || ledgerEntryVisibleTo(r, target, records, principal, privileged, holds) || publicContractEffect ||
			(open && privateBidRecord(r, records)) {
			ids = append(ids, r.Receipt.Entry)
		}
	}
	slices.Sort(ids[2:])
	h := sha256.New()
	for _, id := range ids {
		_, _ = h.Write([]byte(id))
		_, _ = h.Write([]byte{0})
	}
	return max(2, int64(binary.BigEndian.Uint64(h.Sum(nil)[:8])&((1<<53)-1)))
}

func TestRevisionSnapshotMatchesReference(t *testing.T) {
	at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	if got := NewRevisionSnapshot(nil, at).For("owner.one"); got != 0 {
		t.Fatalf("empty snapshot got %d, want 0", got)
	}

	buildLedger := func(openBids bool) []Record {
		records := contractDecisionSeats(t)
		add := func(entry, principal, visibility, cmd string, args RawArgs) {
			records = append(records, Record{
				Command: RawCommand{
					League:     "native.test",
					Command:    cmd,
					Args:       args,
					Effective:  "now",
					Visibility: visibility,
				},
				Principal: principal,
				Receipt: Receipt{
					Entry:      entry,
					League:     "native.test",
					Revision:   int64(len(records) + 1),
					RecordedAt: at,
				},
			})
		}

		// Public note and private role grant.
		add("note.pub", "commissioner", "league", NotePost, RawArgs{Note: &RawNote{Text: "hello"}})
		add("role.priv", "commissioner", "private", "commish.role.grant",
			RawArgs{People: &RawPeople{Principal: "deputy", Role: governance.CoCommissioner}})

		// Private owner lineup and automatic clock lineup.
		add("lineup.priv", "owner.one", "private", LineupSet,
			RawArgs{Lineup: &RawLineupChange{Season: 2026, Week: 1, Franchise: "franchise.01", Starters: []string{"0001"}}})
		add("lineup.auto", LineupClockPrincipal, "private", LineupSet,
			RawArgs{Lineup: &RawLineupChange{Season: 2026, Week: 1, Franchise: "franchise.01", Starters: []string{"0002"}}})

		// Pending and processed waivers.
		add("waiver.pending", "owner.one", "private", WaiverClaim,
			RawArgs{Waiver: &RawWaiverArgs{Franchise: "franchise.01", Player: "0010", Window: "w1"}})
		add("waiver.proc", "commissioner", "league", WaiverProcess,
			RawArgs{Waiver: &RawWaiverArgs{Window: "w2"}})
		add("waiver.done", "owner.two", "private", WaiverClaim,
			RawArgs{Waiver: &RawWaiverArgs{Franchise: "franchise.02", Player: "0011", Window: "w2"}})
		add("waiver.order", "owner.one", "private", WaiverClaimOrderSet,
			RawArgs{Waiver: &RawWaiverArgs{Franchise: "franchise.01", Order: []string{"waiver.pending"}}})

		// Open vs blind bid mode.
		if openBids {
			add("rules.open", "commissioner", "league", RulesSet,
				RawArgs{Field: "bids.ufa.mode", Value: json.RawMessage(`"open"`)})
		}
		add("bid.one", "owner.one", "private", BidPlace,
			RawArgs{Bid: &RawBidArgs{Franchise: "franchise.01", Player: "0020", Side: "offense", Salary: 500, Years: 1}})
		add("bid.rev", "commissioner", "private", Revert,
			RawArgs{Entry: "bid.one"})

		// Private contract decision (always enters public projection).
		add("contract.priv", "owner.two", "private", ContractDecisionSet,
			RawArgs{ContractDecision: &RawContractDecision{Franchise: "franchise.02", Player: "0030", Action: "hold"}})

		// Reversal of a private role entry.
		add("role.rev", "commissioner", "private", Revert,
			RawArgs{Entry: "role.priv"})

		// Attach principal aliases so SamePrincipal/PrincipalFor paths are exercised.
		ownerOneAccount, err := governance.AccountPrincipal("00000000-0000-4000-8000-000000000001")
		if err != nil {
			t.Fatal(err)
		}
		aliases, err := governance.NewPrincipals("native.test", []governance.VerifiedAlias{
			{League: "native.test", Alias: "owner.one", Account: ownerOneAccount},
		})
		if err != nil {
			t.Fatal(err)
		}
		records[0].principals = aliases
		return records
	}

	principals := []string{
		"commissioner",
		"deputy",
		"owner.one",
		"acct.00000000-0000-4000-8000-000000000001",
		"owner.two",
		"outsider",
	}

	for _, tc := range []struct {
		name     string
		openBids bool
	}{
		{name: "blind_bids", openBids: false},
		{name: "open_bids", openBids: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			records := buildLedger(tc.openBids)
			snap := NewRevisionSnapshot(records, at)
			for _, principal := range principals {
				want := referenceRecipientRevision(records, principal, at)
				if got := snap.For(principal); got != want {
					t.Fatalf("principal %q: snap.For=%d, ref=%d", principal, got, want)
				}
				if got := RecipientRevision(records, principal, at); got != want {
					t.Fatalf("principal %q: RecipientRevision=%d, ref=%d", principal, got, want)
				}
			}
		})
	}
}
