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
	// 27M to spend over six players: the best is worth a little over a sixth of it.
	if first < 4*million || first > 5*million {
		t.Fatalf("best player's price %v, want between $4,000,000 and $5,000,000 in this tiny league", first)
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
	if got, most := s.ComputerLimit(a, "C", 0), s.MaxBid(a, "C"); got != most || most != million {
		t.Fatalf("limit %v, most %v: want both $1,000,000", got, most)
	}
}

// Proxy bidding: the computer team willing to pay most bids just past the others, once, and then no
// computer bids against it; a team holding the high bid never bids against itself.
func TestComputerBidsProxyStyleAndStops(t *testing.T) {
	s := auctionSetup()
	s.Room["C"] = 4 * million            // C may bid at most $2,000,000, well below B
	s.MinimumRaise = domain.Money(10000) // a $100 raise, so the proxy step is visible
	a, err := ReplayAuction(s, t0(), sec(6), []AuctionAct{nom(5, "A", "p1", million)})
	if err != nil {
		t.Fatal(err)
	}
	b, c := s.ComputerLimit(a, "B", 0), s.ComputerLimit(a, "C", 0)
	if c != 2*million || b < c+million {
		t.Fatalf("set-up: B's limit %v should clear C's %v by a lot", b, c)
	}
	// B bids one raise past C, not its whole limit, and not just one raise past the high bid.
	who, amount, ok := s.ComputerBid(a, 0, []string{"B", "C"})
	if !ok || who != "B" || amount != c+s.MinimumRaise {
		t.Fatalf("computer bid: %s %v %v; want B at %v", who, amount, ok, c+s.MinimumRaise)
	}
	// The same when the cheaper team comes first in the order.
	s.Room["B"], s.Room["C"] = 4*million, 10*million
	if who, amount, ok := s.ComputerBid(a, 0, []string{"B", "C"}); !ok || who != "C" ||
		amount != s.ComputerLimit(a, "B", 0)+s.MinimumRaise {
		t.Fatalf("computer bid with the order swapped: %s %v %v", who, amount, ok)
	}
	s.Room["B"], s.Room["C"] = 10*million, 4*million
	a.Block.High, a.Block.Holder = amount, "B"
	if who, amount, ok := s.ComputerBid(a, 0, []string{"B", "C"}); ok {
		t.Fatalf("C bid %v (%s) past its limit %v", amount, who, c)
	}
	if _, _, ok := s.ComputerBid(a, 0, nil); ok {
		t.Fatal("a bid was made with no computer teams")
	}
	a.Block.High = million // low enough that B would raise if it bid against itself
	if _, _, ok := s.ComputerBid(a, 0, []string{"B"}); ok {
		t.Fatal("the high bidder bid against itself")
	}
}
