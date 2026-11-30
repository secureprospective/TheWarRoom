package rookiedraft

import (
	"slices"

	"github.com/secureprospective/TheWarRoom/internal/domain"
)

// The computer bidder (docs/specs/auction-draft.md, item 7): a plain rule, not AI. A player's fair price is
// his share of the money the league still has to spend at auction, by his place in the league's ranking of
// the players left: the best gets the largest share and each later player a little less, on a smooth curve.
// A computer team never pays more than that or more than it may bid, so it can always fill its roster.

// valueCurve sets how steeply price falls with ranking: the best player left is worth 1/valueCurve of the
// ranking's weight, the next 1/(valueCurve+1), and so on. 30 puts the best player of a 32-team, 43-player
// auction near a quarter of one team's cap and the 200th near an eighth of that.
const valueCurve = 30

// FairPrice is what the player ranked rank among those left (0 = best) is worth at this point of the
// auction, rounded down to the minimum raise and never below the minimum salary.
func (s AuctionSetup) FairPrice(a Auction, rank int) domain.Money {
	left := 0
	var money domain.Money
	reserve := domain.Money(max(s.Spots-s.Quota, 0)) * s.MinimumSalary
	for _, f := range s.Order {
		if s.MaxBid(a, f) == 0 {
			continue
		}
		left += s.Quota - a.Bought(f)
		money += max(s.Room[f]-a.Spent(f)-reserve, 0)
	}
	if left <= 0 || rank < 0 || rank >= left {
		return s.MinimumSalary
	}
	total := 0.0
	for j := range left {
		total += 1 / float64(j+valueCurve)
	}
	price := domain.Money(float64(money) / float64(rank+valueCurve) / total)
	if q := s.MinimumRaise; q > 0 {
		price = price / q * q
	}
	return max(price, s.MinimumSalary)
}

// ComputerLimit is the most a computer team pays for the player ranked rank: his fair price, capped by the
// most the team may bid. Zero when the team cannot buy.
func (s AuctionSetup) ComputerLimit(a Auction, franchise string, rank int) domain.Money {
	most := s.MaxBid(a, franchise)
	if most == 0 {
		return 0
	}
	return min(s.FairPrice(a, rank), most)
}

// ComputerBid is the computer's next bid on the player up, proxy style: of the computer teams that do not
// hold the high bid, the one willing to pay most bids just enough to beat the high bid and every other
// computer team, never above its own limit. ok is false when no computer team will bid. Ties go to the
// team earlier in the nomination order.
func (s AuctionSetup) ComputerBid(a Auction, rank int, computers []string) (string, domain.Money, bool) {
	b := a.Block
	if b == nil || a.Paused || a.Done {
		return "", 0, false
	}
	raise := max(s.MinimumRaise, 1)
	best, top, second := "", domain.Money(0), domain.Money(0)
	for _, f := range s.Order {
		if f == b.Holder || !slices.Contains(computers, f) {
			continue
		}
		limit := s.ComputerLimit(a, f, rank)
		switch {
		case limit > top:
			best, top, second = f, limit, top
		case limit > second:
			second = limit
		}
	}
	least := b.High + raise
	if best == "" || top < least {
		return "", 0, false
	}
	return best, min(top, max(least, second+raise)), true
}
