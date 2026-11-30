package rookiedraft

import (
	"fmt"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/domain"
	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

// Auctioned reports whether the startup draft opens with an auction (pure auction or auction then picks).
func Auctioned(r leaguerules.DraftRules) bool {
	m := r.StartupMethod
	return m.State == leaguerules.IsKnown &&
		(m.Value == leaguerules.AuctionMethod || m.Value == leaguerules.AuctionThenPicks)
}

// NewAuctionSetup reads an auction from the league's settings as they stood when the startup draft opened:
// order is the nomination order (the startup draft's first round); charges are each team's cap charges.
// A pure auction fills every startup spot; a hybrid auctions draft.auctionPlayers per team and leaves the rest to picks. Every bid is salary-cap
// room, so each team's room is the same cap check a pick uses; the smallest raise is the league's money
// rounding step.
func NewAuctionSetup(r leaguerules.RuleSet, order []string, basis SelectionBasis,
	charges map[string][]domain.Money) (AuctionSetup, error) {
	if !Auctioned(r.Draft) {
		return AuctionSetup{}, fmt.Errorf("this startup draft has no auction")
	}
	spots := r.Draft.StartupRounds
	if spots.State != leaguerules.IsKnown || spots.Value < 1 {
		return AuctionSetup{}, fmt.Errorf("needs a ruling: startup draft rounds")
	}
	quota := spots.Value
	if r.Draft.StartupMethod.Value == leaguerules.AuctionThenPicks {
		q := r.Draft.AuctionPlayers
		if q.State != leaguerules.IsKnown || q.Value < 1 {
			return AuctionSetup{}, fmt.Errorf("needs a ruling: players each team buys at auction")
		}
		quota = min(q.Value, spots.Value)
	}
	minimum, err := startupSalary(r)
	if err != nil {
		return AuctionSetup{}, err
	}
	raise := domain.Money(0)
	if q := r.Cap.Quantum; q.State == leaguerules.IsKnown {
		raise = domain.Money(q.Value)
	}
	bid, nominate, err := auctionClocks(r.Draft)
	if err != nil {
		return AuctionSetup{}, err
	}
	room := make(map[string]domain.Money, len(order))
	for _, franchise := range order {
		_, players := ownerPlayers(franchise, basis.Players)
		state, err := nativecheck.CheckCap(r.Cap, players, charges[franchise], basis.Local, basis.Exceptions...)
		if err != nil {
			return AuctionSetup{}, fmt.Errorf("read %s's salary-cap room: %w", franchise, err)
		}
		if state.RoomCents == nil {
			return AuctionSetup{}, fmt.Errorf("needs a ruling: the salary cap, which auction bids spend")
		}
		room[franchise] = *state.RoomCents
	}
	return AuctionSetup{Order: order, Quota: quota, Spots: spots.Value, MinimumSalary: minimum,
		MinimumRaise: raise, BidClock: bid, NominateClock: nominate, Room: room}, nil
}

func auctionClocks(r leaguerules.DraftRules) (time.Duration, time.Duration, error) {
	if r.BidClock.State != leaguerules.IsKnown || r.BidClock.Value <= 0 {
		return 0, 0, fmt.Errorf("needs a ruling: the auction bid clock")
	}
	if r.NominationClock.State != leaguerules.IsKnown || r.NominationClock.Value <= 0 {
		return 0, 0, fmt.Errorf("needs a ruling: the auction nomination clock")
	}
	return r.BidClock.Value, r.NominationClock.Value, nil
}
