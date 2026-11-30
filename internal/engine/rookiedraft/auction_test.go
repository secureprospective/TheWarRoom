package rookiedraft

import (
	"strings"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/domain"
)

const million = domain.Money(100000000)

func t0() time.Time { return time.Date(2026, 12, 1, 19, 0, 0, 0, time.UTC) }

func sec(n int) time.Time { return t0().Add(time.Duration(n) * time.Second) }

// Three teams, two auction players each out of three spots, $10M room, $1M minimum, $1M raise.
func auctionSetup() AuctionSetup {
	return AuctionSetup{Order: []string{"A", "B", "C"}, Quota: 2, Spots: 3, MinimumSalary: million,
		MinimumRaise: million, BidClock: 30 * time.Second, NominateClock: time.Minute,
		Room: map[string]domain.Money{"A": 10 * million, "B": 10 * million, "C": 10 * million}}
}

func replay(t *testing.T, at time.Time, acts ...AuctionAct) Auction {
	t.Helper()
	a, err := ReplayAuction(auctionSetup(), t0(), at, acts)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func refused(t *testing.T, want string, acts ...AuctionAct) {
	t.Helper()
	_, err := ReplayAuction(auctionSetup(), t0(), sec(10000), acts)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("want refusal %q, got %v", want, err)
	}
}

func nom(at int, team, player string, amount domain.Money) AuctionAct {
	return AuctionAct{Kind: Nominate, At: sec(at), Franchise: team, Player: player, Amount: amount}
}

func bid(at int, team string, amount domain.Money) AuctionAct {
	return AuctionAct{Kind: Bid, At: sec(at), Franchise: team, Amount: amount}
}

func TestAuctionSellsToTheHighBidderWhenTheClockRunsOut(t *testing.T) {
	acts := []AuctionAct{nom(5, "A", "p1", million), bid(10, "B", 3*million), bid(20, "C", 4*million)}
	// Every bid restarts the 30-second clock: C's bid at 20 runs to 50, so at 49 nothing is sold.
	a := replay(t, sec(49), acts...)
	if a.Block == nil || a.Block.Holder != "C" || a.Block.High != 4*million || !a.Block.Deadline.Equal(sec(50)) {
		t.Fatalf("block at 49: %+v", a.Block)
	}
	a = replay(t, sec(50), acts...)
	if len(a.Sales) != 1 || a.Sales[0] != (Sale{Player: "p1", Franchise: "C", Salary: 4 * million, SoldAt: sec(50),
		NominatedBy: "A"}) || a.Block != nil {
		t.Fatalf("sale: %+v", a.Sales)
	}
	// The turn passes from A to B, with a fresh nomination clock from the sale.
	if a.Nominator != "B" || !a.NominateBy.Equal(sec(110)) {
		t.Fatalf("next nominator %s by %v", a.Nominator, a.NominateBy)
	}
}

func TestAuctionRefusesABidBelowTheMinimumRaise(t *testing.T) {
	refused(t, "at least $3", nom(5, "A", "p1", 2*million), bid(10, "B", 2*million+million/2))
}

func TestAuctionRefusesANominationOutOfTurn(t *testing.T) {
	refused(t, "not your turn", nom(5, "B", "p1", million))
}

func TestAuctionRefusesABidAboveTheMostATeamMayBid(t *testing.T) {
	// $10M room, three spots: after this one two remain at $1M each, so the most is $8M.
	if most := auctionSetup().MaxBid(Auction{}, "B"); most != 8*million {
		t.Fatalf("max bid %v", most)
	}
	refused(t, "the most this team can bid is $8", nom(5, "A", "p1", million), bid(10, "B", 9*million))
}

func TestAuctionMaxBidFallsWithSpending(t *testing.T) {
	a := replay(t, sec(100), nom(5, "A", "p1", 5*million))
	// A spent $5M of $10M with two spots left: $5M less $1M held for the last spot is $4M.
	if most := auctionSetup().MaxBid(a, "A"); most != 4*million {
		t.Fatalf("max bid after a $5M buy: %v", most)
	}
}

func TestAuctionSkipsATeamThatHasBoughtItsQuota(t *testing.T) {
	a := replay(t, sec(1000),
		nom(0, "A", "p1", million),                           // A buys p1 at 30
		nom(40, "B", "p2", million), bid(41, "A", 2*million), // A buys p2 at 71: quota reached
		nom(80, "C", "p3", million), // C buys p3 at 110; next would be A, who is full
	)
	if a.Bought("A") != 2 || a.Nominator != "B" {
		t.Fatalf("A bought %d, nominator %s", a.Bought("A"), a.Nominator)
	}
	refused(t, "bought all its auction players",
		nom(0, "A", "p1", million), nom(40, "B", "p2", million), bid(41, "A", 2*million),
		nom(80, "C", "p3", million), bid(81, "A", 2*million))
}

func TestAuctionIsDoneWhenEveryTeamHasItsQuota(t *testing.T) {
	var acts []AuctionAct
	at := 0
	for _, team := range []string{"A", "B", "C", "A", "B", "C"} {
		acts = append(acts, nom(at, team, "p"+team+string(rune('0'+at)), million))
		at += 40
	}
	a := replay(t, sec(at+100), acts...)
	if !a.Done || len(a.Sales) != 6 || a.Nominator != "" {
		t.Fatalf("done %v with %d sales", a.Done, len(a.Sales))
	}
}

func TestAuctionUndoPutsThePlayerBackAndTheTurnWithHisNominator(t *testing.T) {
	a := replay(t, sec(200), nom(5, "A", "p1", million), bid(10, "B", 2*million),
		AuctionAct{Kind: UndoSale, At: sec(100)})
	if len(a.Sales) != 0 || a.Nominator != "A" {
		t.Fatalf("after undo: sales %d, nominator %s", len(a.Sales), a.Nominator)
	}
	// p1 is available again.
	if _, err := ReplayAuction(auctionSetup(), t0(), sec(300), []AuctionAct{nom(5, "A", "p1", million),
		{Kind: UndoSale, At: sec(100)}, nom(110, "A", "p1", million)}); err != nil {
		t.Fatal(err)
	}
}

func TestAuctionPauseStopsTheBidClock(t *testing.T) {
	a := replay(t, sec(500), nom(0, "A", "p1", million), AuctionAct{Kind: AuctionStop, At: sec(10)},
		AuctionAct{Kind: AuctionGo, At: sec(400)})
	// 20 seconds were left at the pause, so the clock now runs to 420: unsold at 400, sold by 500.
	if len(a.Sales) != 1 || !a.Sales[0].SoldAt.Equal(sec(420)) {
		t.Fatalf("paused sale: %+v", a.Sales)
	}
	refused(t, "paused", nom(0, "A", "p1", million), AuctionAct{Kind: AuctionStop, At: sec(10)}, bid(20, "B", 2*million))
}

func TestAuctionRefusesASoldPlayer(t *testing.T) {
	refused(t, "not available", nom(0, "A", "p1", million), nom(40, "B", "p1", million))
}

// A refused new step is said in the engine's plain words, without replay bookkeeping.
func TestCheckAuctionActRefusesInPlainWords(t *testing.T) {
	err := CheckAuctionAct(auctionSetup(), t0(), []AuctionAct{nom(5, "A", "p1", 2*million)}, bid(10, "B", 2*million))
	if err == nil || err.Error() != "a bid must be at least $3,000,000.00" {
		t.Fatalf("refusal: %v", err)
	}
	if err := CheckAuctionAct(auctionSetup(), t0(), []AuctionAct{nom(5, "A", "p1", 2*million)},
		bid(10, "B", 3*million)); err != nil {
		t.Fatal(err)
	}
}

// After an auction then picks has finished its auction, the commissioner's pause and resume work the picks'
// clock: the auction's replay passes over them instead of refusing "the auction is over".
func TestAuctionPassesOverAPauseAfterItIsDone(t *testing.T) {
	var acts []AuctionAct
	at := 0
	for _, team := range []string{"A", "B", "C", "A", "B", "C"} {
		acts = append(acts, nom(at, team, "p"+team+string(rune('0'+at)), million))
		at += 40
	}
	acts = append(acts, AuctionAct{Kind: AuctionStop, At: sec(at + 100)}, AuctionAct{Kind: AuctionGo, At: sec(at + 200)})
	if a := replay(t, sec(at+300), acts...); !a.Done || a.Paused || len(a.Sales) != 6 {
		t.Fatalf("done %v paused %v with %d sales", a.Done, a.Paused, len(a.Sales))
	}
}
