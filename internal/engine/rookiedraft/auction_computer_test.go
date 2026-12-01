package rookiedraft

import (
	"testing"

	"github.com/secureprospective/TheWarRoom/internal/domain"
)

// The best player left is worth most, prices fall with ranking, sit on the raise step, and never drop below
// the minimum salary.
func TestFairPriceFallsWithRankingAndKeepsToTheMinimum(t *testing.T) {
	s := auctionSetup()
	s.MinimumRaise = domain.Money(10000)
	a := Auction{}
	first, sixth := s.FairPrice(a, 0), s.FairPrice(a, 5)
	if first <= sixth || first%s.MinimumRaise != 0 {
		t.Fatalf("prices: best %v, sixth %v", first, sixth)
	}
	// 27M to spend over nine startup spots (two bought and one picked per team): the best is worth a little
	// over a ninth of it.
	if first < 3*million || first > 4*million {
		t.Fatalf("best player's price %v, want between $3,000,000 and $4,000,000 in this tiny league", first)
	}
	if got := s.FairPrice(a, 6); got != s.MinimumSalary {
		t.Fatalf("a player past the last one bought is worth the minimum, got %v", got)
	}
}

// A computer team never offers more than it may bid, so it can always fill its roster.
func TestComputerLimitNeverPassesTheMostItMayBid(t *testing.T) {
	s := auctionSetup()
	s.Room["C"] = 3 * million
	a := Auction{}
	if got, most := s.ComputerLimit(a, "C", 0, 1), s.MaxBid(a, "C"); got != most || most != million {
		t.Fatalf("limit %v, most %v: want both $1,000,000", got, most)
	}
}

// Proxy bidding: the computer team willing to pay most bids just past the others, once, and then no
// computer bids against it; a team holding the high bid never bids against itself.
func TestComputerBidsProxyStyleAndStops(t *testing.T) {
	s := auctionSetup()
	s.Room["C"] = 4 * million            // C has far less to spend than B
	s.MinimumRaise = domain.Money(10000) // a $100 raise, so the proxy step is visible
	a, err := ReplayAuction(s, t0(), sec(6), []AuctionAct{nom(5, "A", "p1", million)})
	if err != nil {
		t.Fatal(err)
	}
	b, c := s.ComputerLimit(a, "B", 0, 1), s.ComputerLimit(a, "C", 0, 1)
	if b < c+million {
		t.Fatalf("set-up: B's limit %v should clear C's %v by a lot", b, c)
	}
	// B bids one raise past C, not its whole limit, and not just one raise past the high bid.
	who, amount, ok := s.ComputerBid(a, 0, map[string]float64{"B": 1, "C": 1})
	if !ok || who != "B" || amount != c+s.MinimumRaise {
		t.Fatalf("computer bid: %s %v %v; want B at %v", who, amount, ok, c+s.MinimumRaise)
	}
	// The same when the cheaper team comes first in the order.
	s.Room["B"], s.Room["C"] = 4*million, 10*million
	if who, amount, ok := s.ComputerBid(a, 0, map[string]float64{"B": 1, "C": 1}); !ok || who != "C" ||
		amount != s.ComputerLimit(a, "B", 0, 1)+s.MinimumRaise {
		t.Fatalf("computer bid with the order swapped: %s %v %v", who, amount, ok)
	}
	s.Room["B"], s.Room["C"] = 10*million, 4*million
	a.Block.High, a.Block.Holder = amount, "B"
	if who, amount, ok := s.ComputerBid(a, 0, map[string]float64{"B": 1, "C": 1}); ok {
		t.Fatalf("C bid %v (%s) past its limit %v", amount, who, c)
	}
	if _, _, ok := s.ComputerBid(a, 0, map[string]float64{}); ok {
		t.Fatal("a bid was made with no computer teams")
	}
	a.Block.High = million // low enough that B would raise if it bid against itself
	if _, _, ok := s.ComputerBid(a, 0, map[string]float64{"B": 1}); ok {
		t.Fatal("the high bidder bid against itself")
	}
}

// A team that has spent big values the next player less than a team that has not; a team whose lineup
// already has the position values him less again.
func TestComputerLimitFollowsMoneyLeftAndNeed(t *testing.T) {
	s := auctionSetup()
	s.MinimumRaise = domain.Money(10000)
	a := replay(t, sec(100), nom(5, "A", "p1", 3*million)) // A can still bid more than its price
	if len(a.Sales) != 1 || a.Sales[0].Franchise != "A" {
		t.Fatalf("set-up: %+v", a.Sales)
	}
	spent, fresh := s.ComputerLimit(a, "A", 0, 1), s.ComputerLimit(a, "B", 0, 1)
	if spent >= fresh {
		t.Fatalf("a team that spent $3,000,000 values the next player at %v, a fresh team at %v", spent, fresh)
	}
	if depth := s.ComputerLimit(a, "B", 0, 0.5); depth >= fresh || depth < fresh/2-s.MinimumRaise {
		t.Fatalf("a team that does not need the position: %v, one that does: %v", depth, fresh)
	}
}

// Prices fall as the best players go: after a sale at his price, the best player left is worth less than
// the one just sold (by more than 2%, so a flat price cannot pass).
func TestFairPriceFallsAsTheBestPlayersSell(t *testing.T) {
	// A big auction, as on draft day: three teams buy 40 players each from $100,000,000 of room.
	s := auctionSetup()
	s.Quota, s.Spots, s.MinimumSalary, s.MinimumRaise = 40, 40, million/10, domain.Money(10000)
	s.Room = map[string]domain.Money{"A": 100 * million, "B": 100 * million, "C": 100 * million}
	first := s.FairPrice(Auction{}, 0)
	a, err := ReplayAuction(s, t0(), sec(100), []AuctionAct{nom(5, "A", "p1", first)})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Sales) != 1 {
		t.Fatalf("set-up: %+v", a.Sales)
	}
	if next := s.FairPrice(a, 0); next >= first-first/50 {
		t.Fatalf("the best player left after a sale is priced %v, the first sold at %v", next, first)
	}
}

// Auction then picks: the best player is priced as the best of the whole startup draft, not as the best of
// a few auction players sharing every team's cap. Lab 11-30: with one player each at auction, every computer
// team paid its whole cap ($124,010,000) for its one player.
func TestFairPriceInAHybridLeavesMoneyForThePicks(t *testing.T) {
	s := auctionSetup()
	s.Quota, s.Spots, s.MinimumSalary, s.MinimumRaise = 1, 40, million/10, domain.Money(10000)
	s.Room = map[string]domain.Money{"A": 100 * million, "B": 100 * million, "C": 100 * million}
	hybrid := s.FairPrice(Auction{}, 0)
	s.Quota = 40
	pure := s.FairPrice(Auction{}, 0)
	if hybrid > 40*million || hybrid > pure+pure/5 {
		t.Fatalf("best player in a 1-of-40 hybrid priced %v; in a pure auction %v", hybrid, pure)
	}
}

// Two computer teams with near-equal limits settle a player in two bids, not a raise at a time: the
// challenger counts the high bidder's own limit. Lab 11-30 (v141): two computer teams traded single raises on
// one player for over ten minutes, each bid restarting the clock, so he never sold.
func TestComputerTeamsDoNotTradeRaisesForever(t *testing.T) {
	s := auctionSetup()
	s.MinimumRaise = domain.Money(10000)
	// A, a computer team, nominates and holds; B is a little poorer, C far poorer: B's first jump only clears C.
	s.Room["B"] = 10*million - 50*s.MinimumRaise
	s.Room["C"] = 4 * million
	steps := []AuctionAct{nom(5, "A", "p1", million)}
	a, err := ReplayAuction(s, t0(), sec(6), steps)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]float64{"A": 1, "B": 1, "C": 1}
	bids := 0
	for at := 10; bids < 20; at += 5 {
		who, amount, ok := s.ComputerBid(a, 0, want)
		if !ok {
			break
		}
		steps = append(steps, bid(at, who, amount))
		if a, err = ReplayAuction(s, t0(), sec(at), steps); err != nil {
			t.Fatal(err)
		}
		bids++
	}
	if bids > 2 || a.Block.Holder != "A" {
		t.Fatalf("%d computer bids, high bidder %s: want A to win in at most 2", bids, a.Block.Holder)
	}
}
