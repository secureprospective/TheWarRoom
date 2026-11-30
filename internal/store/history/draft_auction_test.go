package history

import (
	"fmt"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/domain"
)

func auctionArgs(franchise, player string, amount domain.Money) commissioner.RawArgs {
	return commissioner.RawArgs{Draft: &commissioner.RawDraftArgs{Season: 2026, Startup: true,
		Act: &commissioner.RawDraftAct{Franchise: franchise, Player: player, Amount: int64(amount)}}}
}

// A live auction through the real ledger: owners nominate and bid for their own franchise, a short bid is
// refused, no picks run while it does, and when the bid clock runs out the app records the sale and the
// player joins the winner's roster at the winning bid.
func TestStartupAuctionSellsThroughTheLedger(t *testing.T) {
	facts := testFacts(6)
	f := newAutoPickFixture(t, "native.auction", commissioner.PresetDefault32, 2, 2, "",
		[]string{"franchise.01", "franchise.02"}, facts)
	f.seat("franchise.01", "owner.one")
	f.seat("franchise.02", "owner.two")
	f.setRule("draft.startupMethod", `"auction"`)
	f.openStartup()
	key := commissioner.DraftKey{Season: 2026, Startup: true}
	read := func() commissioner.AuctionReading {
		t.Helper()
		recs, err := f.s.nativeRecords(t.Context(), f.league)
		if err != nil {
			t.Fatal(err)
		}
		a, ok, err := commissioner.ReadAuction(recs, key, f.c.now)
		if err != nil || !ok {
			t.Fatalf("auction: %v %v", ok, err)
		}
		return a
	}
	first := read().Auction.Nominator
	other := map[string]string{"franchise.01": "franchise.02", "franchise.02": "franchise.01"}[first]
	owner := map[string]string{"franchise.01": "owner.one", "franchise.02": "owner.two"}
	minimum := read().Setup.MinimumSalary

	f.exec(owner[first], commissioner.DraftNominate, auctionArgs(first, "1001", minimum))
	f.c.now = f.c.now.Add(5 * time.Second)
	if err := f.try(owner[first], commissioner.DraftBid, auctionArgs(other, "1001", 2*minimum)); err == nil {
		t.Fatal("an owner bid for another franchise")
	}
	if err := f.try(owner[other], commissioner.DraftBid, auctionArgs(other, "1001", minimum)); err == nil {
		t.Fatal("a bid that does not beat the high bid was accepted")
	}
	f.exec(owner[other], commissioner.DraftBid, auctionArgs(other, "1001", 2*minimum))
	if d := f.draftReading(first); d.Draft.OnClock != nil {
		t.Fatalf("a pick went on the clock during the auction: %+v", d.Draft.OnClock)
	}

	recs, _ := f.s.nativeRecords(t.Context(), f.league)
	if _, due, err := commissioner.DueAuctionSale(recs, key, f.c.now); err != nil || due {
		t.Fatalf("sale due before the bid clock ran out: %v %v", due, err)
	}
	f.c.now = f.c.now.Add(31 * time.Second)
	recs, _ = f.s.nativeRecords(t.Context(), f.league)
	sale, due, err := commissioner.DueAuctionSale(recs, key, f.c.now)
	if err != nil || !due {
		t.Fatalf("no sale due after the clock: %v %v", due, err)
	}
	sale.Expected = int64(len(recs))
	if _, err := f.s.ExecuteCommissionerWithFacts(t.Context(), sale, "owner.one", nil, facts, time.UTC); err == nil {
		t.Fatal("an owner recorded a sale")
	}
	if err := f.s.ProcessDueAuctionSales(t.Context(), f.league, facts); err != nil {
		t.Fatalf("the worker's sale was refused: %v", err)
	}
	if err := f.s.ProcessDueAuctionSales(t.Context(), f.league, facts); err != nil {
		t.Fatalf("a second pass with nothing due failed: %v", err)
	}
	assets, err := f.s.NativeAssets(t.Context(), f.league)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range assets.Snapshot.Players {
		if p.ID == "1001" {
			if p.Franchise != other || p.Salary != 2*minimum {
				t.Fatalf("sold player: %+v", p)
			}
			return
		}
	}
	t.Fatal("the sold player is on no roster")
}

// try sends one command and returns its refusal.
func (f *autoPickFixture) try(principal, cmd string, args commissioner.RawArgs) error {
	f.t.Helper()
	recs, err := f.s.nativeRecords(f.t.Context(), f.league)
	if err != nil {
		f.t.Fatal(err)
	}
	raw := commissioner.RawCommand{League: f.league, Command: cmd, Args: args, Expected: int64(len(recs)),
		Request: fmt.Sprintf("try.%d.%s", len(recs), cmd), Effective: "now", Visibility: "league"}
	_, err = f.s.ExecuteCommissionerWithFacts(f.t.Context(), raw, principal, nil, f.facts, time.UTC)
	return err
}
