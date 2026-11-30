package rookiedraft

import (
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
// auction, rounded down to the minimum raise and never below the minimum salary. Players already sold keep
// their places on the curve: the best player left after five sales is priced as the sixth best of the
// auction, so prices fall as the best players go. The curve runs over every startup spot still to fill,
// bought or picked: in auction then picks the picks' players take their share, so the auction does not
// pour a team's whole cap into its few auction players (Lab 11-30: one each, every one sold at the cap).
func (s AuctionSetup) FairPrice(a Auction, rank int) domain.Money {
	left, money, _ := s.stillToSpend(a)
	if left <= 0 || rank < 0 || rank >= left {
		return s.MinimumSalary
	}
	sold := len(a.Sales)
	total := 0.0
	for j := range s.spotsToFill(a) {
		total += 1 / float64(sold+j+valueCurve)
	}
	return s.onStep(float64(money) / float64(sold+rank+valueCurve) / total)
}

// stillToSpend is how many players the teams still buying must buy, the money they have for them (cap room
// less the minimum salary held for spots filled after the auction), and how many teams are still buying.
func (s AuctionSetup) stillToSpend(a Auction) (left int, money domain.Money, teams int) {
	for _, f := range s.Order {
		if s.MaxBid(a, f) == 0 {
			continue
		}
		left += s.Quota - a.Bought(f)
		money += s.spendable(a, f)
		teams++
	}
	return left, money, teams
}

// spotsToFill is how many startup spots the teams still buying have left, at auction and after it.
func (s AuctionSetup) spotsToFill(a Auction) int {
	n := 0
	for _, f := range s.Order {
		if s.MaxBid(a, f) > 0 {
			n += max(s.Spots, s.Quota) - a.Bought(f)
		}
	}
	return n
}

func (s AuctionSetup) spendable(a Auction, franchise string) domain.Money {
	reserve := domain.Money(max(s.Spots-s.Quota, 0)) * s.MinimumSalary
	return max(s.Room[franchise]-a.Spent(franchise)-reserve, 0)
}

// onStep rounds a price down to the minimum raise, never below the minimum salary.
func (s AuctionSetup) onStep(price float64) domain.Money {
	p := domain.Money(price)
	if q := s.MinimumRaise; q > 0 {
		p = p / q * q
	}
	return max(p, s.MinimumSalary)
}

// ComputerLimit is the most a computer team pays for the player ranked rank: his fair price, scaled by the
// team's money left against the average team still buying (a team that has spent big values the next
// player less), times want (1 for a position the team's lineup still needs, less for depth), capped by
// the most the team may bid. Zero when the team cannot buy.
func (s AuctionSetup) ComputerLimit(a Auction, franchise string, rank int, want float64) domain.Money {
	most := s.MaxBid(a, franchise)
	if most == 0 {
		return 0
	}
	_, money, teams := s.stillToSpend(a)
	scale := 1.0
	if money > 0 && teams > 0 {
		scale = float64(s.spendable(a, franchise)) * float64(teams) / float64(money)
	}
	return min(s.onStep(float64(s.FairPrice(a, rank))*scale*want), most)
}

// ComputerBid is the computer's next bid on the player up, proxy style: of the computer teams (the keys of
// want, each with how much it wants this player) that do not hold the high bid, the one willing to pay
// most bids just enough to beat the high bid and every other computer team, never above its own limit.
// ok is false when no computer team will bid. Ties go to the team earlier in the nomination order.
func (s AuctionSetup) ComputerBid(a Auction, rank int, want map[string]float64) (string, domain.Money, bool) {
	b := a.Block
	if b == nil || a.Paused || a.Done {
		return "", 0, false
	}
	raise := max(s.MinimumRaise, 1)
	best, top, second := "", domain.Money(0), domain.Money(0)
	for _, f := range s.Order {
		w, computer := want[f]
		if f == b.Holder || !computer {
			continue
		}
		limit := s.ComputerLimit(a, f, rank, w)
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
	// A computer team holding the high bid has a limit too. A challenger that cannot pass it bids its whole
	// limit once, so the holder answers once and the player sells; one that can passes it in one bid.
	// Without this two computer teams traded single raises above every other team (Lab 11-30).
	if w, computer := want[b.Holder]; computer {
		held := s.ComputerLimit(a, b.Holder, rank, w)
		if top <= held {
			return best, top, true
		}
		second = max(second, held)
	}
	return best, min(top, max(least, second+raise)), true
}
