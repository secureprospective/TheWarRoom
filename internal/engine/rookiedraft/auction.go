package rookiedraft

import (
	"fmt"
	"slices"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/domain"
)

// The live auction phase of a startup draft (ruling 2026-11-29, rehearsal ruling 12): teams take turns
// nominating a player with an opening bid; anyone may raise by at least the minimum raise, and every bid
// restarts the bid clock; when it runs out the high bidder buys the player at that salary. Bids spend
// salary-cap room. It is pure: the caller supplies each team's cap room and the acts as recorded, and
// replays them to a moment, exactly like the pick timeline.

// AuctionSetup is one auction, read from the league's settings and facts when it opens.
type AuctionSetup struct {
	// Order is the nomination order; turns go round it, skipping a team that has bought its quota.
	Order []string
	// Quota is how many players each team buys at auction (draft.auctionPlayers).
	Quota int
	// Spots is how many roster spots each team must still fill in the whole startup draft, auction and
	// any later picks; MinimumSalary is held back for each spot left after a purchase.
	Spots         int
	MinimumSalary domain.Money
	MinimumRaise  domain.Money
	BidClock      time.Duration
	NominateClock time.Duration
	// Room is each team's salary-cap room when the auction opens.
	Room map[string]domain.Money
}

// AuctionActKind is one recorded auction step.
type AuctionActKind string

const (
	Nominate AuctionActKind = "nominate"
	Bid      AuctionActKind = "bid"
	// UndoSale removes the latest sale and puts the player back on the board (commissioner).
	UndoSale    AuctionActKind = "undo_sale"
	AuctionStop AuctionActKind = "pause"
	AuctionGo   AuctionActKind = "resume"
	// EndAuction closes the auction early: no more nominations (commissioner).
	EndAuction AuctionActKind = "end"
	// AuctionRestart is a commissioner restore: the auction stands as it did at the restored point, and its
	// running clock starts fresh now rather than selling a lot whose clock ran out while it was set aside.
	AuctionRestart AuctionActKind = "restart"
)

// AuctionAct is a recorded step. Nominate carries the opening bid as Amount.
type AuctionAct struct {
	Kind      AuctionActKind
	At        time.Time
	Franchise string
	Player    string
	Amount    domain.Money
	// Since is a restart's restored point: the auction settles to it, not to the restore itself.
	Since time.Time
	// Hold is a restart made while the auction was paused: it stays paused, with a full clock waiting.
	Hold bool
}

// Sale is a player bought at auction: his contract salary is the winning bid.
type Sale struct {
	Player    string
	Franchise string
	Salary    domain.Money
	SoldAt    time.Time
	// NominatedBy is the team whose turn put him up; undoing the sale gives that team the turn back.
	NominatedBy string
}

// Block is the player up for bids.
type Block struct {
	Player      string
	NominatedBy string
	High        domain.Money
	Holder      string
	Deadline    time.Time
}

// Auction is the auction as replayed to a moment.
type Auction struct {
	Sales []Sale
	// Block is nil between players.
	Block *Block
	// Nominator is whose turn it is to nominate when no player is up; NominateBy is their deadline.
	Nominator  string
	NominateBy time.Time
	Paused     bool
	// Done is true when every team has its quota, no team can afford another player, or it was ended.
	Done bool
}

// Bought is how many players a team has bought.
func (a Auction) Bought(franchise string) int {
	n := 0
	for _, s := range a.Sales {
		if s.Franchise == franchise {
			n++
		}
	}
	return n
}

// Spent is a team's total winning bids.
func (a Auction) Spent(franchise string) domain.Money {
	var total domain.Money
	for _, s := range a.Sales {
		if s.Franchise == franchise {
			total += s.Salary
		}
	}
	return total
}

// MaxBid is the most a team may bid now: its room after purchases, less the minimum salary for every
// roster spot it must still fill after this one. Zero when it has bought its quota.
func (s AuctionSetup) MaxBid(a Auction, franchise string) domain.Money {
	return s.MaxBidAfter(franchise, a.Bought(franchise), a.Spent(franchise))
}

// MaxBidAfter is MaxBid for a caller that already holds the team's purchase count and spending.
func (s AuctionSetup) MaxBidAfter(franchise string, bought int, spent domain.Money) domain.Money {
	if bought >= s.Quota {
		return 0
	}
	left := max(s.Spots-bought-1, 0)
	most := s.Room[franchise] - spent - domain.Money(left)*s.MinimumSalary
	if most < s.MinimumSalary {
		return 0
	}
	return most
}

// ReplayAuction rebuilds the auction from its opening and acts at the moment at. A bid clock that ran out
// before at sells the player at its deadline; acts are refused in plain words when the rules forbid them.
func ReplayAuction(s AuctionSetup, opened, at time.Time, acts []AuctionAct) (Auction, error) {
	r, err := replayAuctionTo(s, opened, at, acts)
	if err != nil {
		return Auction{}, err
	}
	r.settle(at)
	return r.a, nil
}

// CheckAuctionAct says whether one new step may be recorded after the recorded ones, in plain words.
func CheckAuctionAct(s AuctionSetup, opened time.Time, acts []AuctionAct, next AuctionAct) error {
	r, err := replayAuctionTo(s, opened, next.At, acts)
	if err != nil {
		return err
	}
	r.settle(next.At)
	return r.apply(next)
}

func replayAuctionTo(s AuctionSetup, opened, at time.Time, acts []AuctionAct) (*auctionRun, error) {
	if len(s.Order) == 0 || s.Quota < 1 {
		return nil, fmt.Errorf("the auction needs teams and at least one player per team")
	}
	r := &auctionRun{setup: s, sold: map[string]bool{}}
	r.nextTurn(opened, -1)
	for i, act := range acts {
		if act.At.After(at) {
			break
		}
		if act.Kind == AuctionRestart {
			r.settle(act.Since)
		} else {
			r.settle(act.At)
		}
		// After the auction a pause or resume is the picks' clock (auction then picks), not the auction's.
		if r.a.Done && (act.Kind == AuctionStop || act.Kind == AuctionGo) {
			continue
		}
		if err := r.apply(act); err != nil {
			return nil, fmt.Errorf("auction step %d (%s): %w", i+1, act.Kind, err)
		}
	}
	return r, nil
}

type auctionRun struct {
	setup AuctionSetup
	a     Auction
	sold  map[string]bool
	turn  int // index in Order of the current nominator
	// pausedLeft is the time left on whichever clock was running when paused.
	pausedLeft time.Duration
}

// settle sells the player on the block if his bid clock ran out by t.
func (r *auctionRun) settle(t time.Time) {
	b := r.a.Block
	if r.a.Paused || b == nil || t.Before(b.Deadline) {
		return
	}
	r.a.Sales = append(r.a.Sales, Sale{Player: b.Player, Franchise: b.Holder, Salary: b.High, SoldAt: b.Deadline,
		NominatedBy: b.NominatedBy})
	r.sold[b.Player] = true
	r.a.Block = nil
	r.nextTurn(b.Deadline, r.turn)
}

// nextTurn passes the nomination to the next team after from that can still buy; none left ends the auction.
func (r *auctionRun) nextTurn(at time.Time, from int) {
	n := len(r.setup.Order)
	for step := 1; step <= n; step++ {
		i := ((from+step)%n + n) % n
		if r.setup.MaxBid(r.a, r.setup.Order[i]) > 0 {
			r.turn, r.a.Nominator, r.a.NominateBy = i, r.setup.Order[i], at.Add(r.setup.NominateClock)
			return
		}
	}
	r.a.Nominator, r.a.NominateBy, r.a.Done = "", time.Time{}, true
}

func (r *auctionRun) apply(act AuctionAct) error {
	switch act.Kind {
	case Nominate:
		return r.nominate(act)
	case Bid:
		return r.bid(act)
	case UndoSale:
		return r.undo(act.At)
	case AuctionStop:
		return r.pause(act.At)
	case AuctionGo:
		return r.resume(act.At)
	case AuctionRestart:
		r.restart(act.At)
		if act.Hold && !r.a.Paused && !r.a.Done {
			return r.pause(act.At)
		}
		return nil
	case EndAuction:
		if r.a.Done {
			return fmt.Errorf("the auction is over")
		}
		r.a.Block, r.a.Nominator, r.a.NominateBy, r.a.Done = nil, "", time.Time{}, true
		return nil
	}
	return fmt.Errorf("unknown auction step")
}

func (r *auctionRun) open() error {
	switch {
	case r.a.Done:
		return fmt.Errorf("the auction is over")
	case r.a.Paused:
		return fmt.Errorf("the auction is paused")
	}
	return nil
}

func (r *auctionRun) nominate(act AuctionAct) error {
	if err := r.open(); err != nil {
		return err
	}
	switch {
	case r.a.Block != nil:
		return fmt.Errorf("%s is still up for bids", r.a.Block.Player)
	case act.Franchise != r.a.Nominator:
		return fmt.Errorf("it is not your turn to nominate")
	case act.Player == "" || r.sold[act.Player]:
		return fmt.Errorf("that player is not available")
	}
	if err := r.affordable(act.Franchise, act.Amount); err != nil {
		return err
	}
	r.a.Block = &Block{Player: act.Player, NominatedBy: act.Franchise, High: act.Amount, Holder: act.Franchise, Deadline: act.At.Add(r.setup.BidClock)}
	return nil
}

func (r *auctionRun) bid(act AuctionAct) error {
	if err := r.open(); err != nil {
		return err
	}
	b := r.a.Block
	switch {
	case b == nil:
		return fmt.Errorf("no player is up for bids")
	case act.Player != "" && act.Player != b.Player:
		return fmt.Errorf("%s is no longer up for bids", act.Player)
	case act.Franchise == b.Holder:
		return fmt.Errorf("you already hold the high bid")
	case act.Amount < b.High+r.setup.MinimumRaise:
		return fmt.Errorf("a bid must be at least %s", money(b.High+r.setup.MinimumRaise))
	}
	if err := r.affordable(act.Franchise, act.Amount); err != nil {
		return err
	}
	b.High, b.Holder, b.Deadline = act.Amount, act.Franchise, act.At.Add(r.setup.BidClock)
	return nil
}

func (r *auctionRun) affordable(franchise string, amount domain.Money) error {
	if !slices.Contains(r.setup.Order, franchise) {
		return fmt.Errorf("that team is not in this auction")
	}
	if amount < r.setup.MinimumSalary {
		return fmt.Errorf("a bid must be at least the minimum salary, %s", money(r.setup.MinimumSalary))
	}
	most := r.setup.MaxBid(r.a, franchise)
	if most == 0 {
		return fmt.Errorf("this team has bought all its auction players or cannot afford another")
	}
	if amount > most {
		return fmt.Errorf("the most this team can bid is %s: cap room less the minimum salary for every spot "+
			"it still has to fill", money(most))
	}
	return nil
}

func (r *auctionRun) undo(at time.Time) error {
	if len(r.a.Sales) == 0 {
		return fmt.Errorf("there is no sale to undo")
	}
	last := r.a.Sales[len(r.a.Sales)-1]
	r.a.Sales = r.a.Sales[:len(r.a.Sales)-1]
	delete(r.sold, last.Player)
	r.a.Block, r.a.Done = nil, false
	// The team that nominated the undone player nominates again.
	r.nextTurn(at, slices.Index(r.setup.Order, last.NominatedBy)-1)
	return nil
}

// restart gives the lot up, or the team to nominate, a full clock from the restore. A paused auction keeps
// a full clock for when it resumes.
func (r *auctionRun) restart(at time.Time) {
	if r.a.Done {
		return
	}
	clock := r.setup.NominateClock
	if r.a.Block != nil {
		clock = r.setup.BidClock
	}
	if r.a.Paused {
		r.pausedLeft = clock
		return
	}
	if r.a.Block != nil {
		r.a.Block.Deadline = at.Add(clock)
	} else {
		r.a.NominateBy = at.Add(clock)
	}
}

func (r *auctionRun) pause(at time.Time) error {
	if err := r.open(); err != nil {
		return err
	}
	if b := r.a.Block; b != nil {
		r.pausedLeft = b.Deadline.Sub(at)
	} else {
		r.pausedLeft = r.a.NominateBy.Sub(at)
	}
	r.a.Paused = true
	return nil
}

func (r *auctionRun) resume(at time.Time) error {
	if !r.a.Paused {
		return fmt.Errorf("the auction is not paused")
	}
	r.a.Paused = false
	if b := r.a.Block; b != nil {
		b.Deadline = at.Add(r.pausedLeft)
	} else if !r.a.Done {
		r.a.NominateBy = at.Add(r.pausedLeft)
	}
	return nil
}

func money(m domain.Money) string { return m.String() }
