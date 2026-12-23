package commissioner

import (
	"time"

	"github.com/secureprospective/TheWarRoom/internal/domain"
	"github.com/secureprospective/TheWarRoom/internal/engine/rookiedraft"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

// DraftAuction is the live auction as the draft room shows it.
type DraftAuction struct {
	// Phase is "nominating", "bidding", "paused" or "done".
	Phase      string             `json:"phase"`
	Nominator  string             `json:"nominator,omitempty"`
	NominateBy *time.Time         `json:"nominateBy,omitempty"`
	Block      *DraftAuctionLot   `json:"block,omitempty"`
	Teams      []DraftAuctionTeam `json:"teams"`
	Sales      []DraftAuctionSale `json:"sales"`
	Quota      int                `json:"quota"`
	// MinimumRaise and MinimumSalary are in cents: the smallest step over the high bid and the least bid.
	MinimumRaise  domain.Money `json:"minimumRaise"`
	MinimumSalary domain.Money `json:"minimumSalary"`
	BidSeconds    int          `json:"bidSeconds"`
}

// DraftAuctionLot is the player up for bids.
type DraftAuctionLot struct {
	Player   string       `json:"player"`
	High     domain.Money `json:"high"`
	Holder   string       `json:"holder"`
	Deadline time.Time    `json:"deadline"`
}

// DraftAuctionTeam is one team's money: its room when the auction opened, what it has spent, and the most it
// may bid now (room less spending less the minimum salary held for each spot it must still fill).
type DraftAuctionTeam struct {
	Franchise string       `json:"franchise"`
	Room      domain.Money `json:"room"`
	Spent     domain.Money `json:"spent"`
	MaxBid    domain.Money `json:"maxBid"`
	Bought    int          `json:"bought"`
}

// DraftAuctionSale is a player sold.
type DraftAuctionSale struct {
	Player    string       `json:"player"`
	Franchise string       `json:"franchise"`
	Salary    domain.Money `json:"salary"`
	SoldAt    time.Time    `json:"soldAt"`
}

// auctionRoom is the startup auction for the room; ok is false when this draft has none.
func auctionRoom(records []Record, key DraftKey, at time.Time) (*DraftAuction, bool, error) {
	if !key.Startup {
		return nil, false, nil
	}
	r, ok, err := ReadAuction(records, key, at)
	if err != nil || !ok {
		return nil, ok, err
	}
	a, s := r.Auction, r.Setup
	out := &DraftAuction{Phase: "nominating", Nominator: a.Nominator, Teams: []DraftAuctionTeam{},
		Sales: []DraftAuctionSale{}, Quota: s.Quota, MinimumRaise: s.MinimumRaise, MinimumSalary: s.MinimumSalary,
		BidSeconds: int(s.BidClock / time.Second)}
	if !a.NominateBy.IsZero() {
		by := a.NominateBy
		out.NominateBy = &by
	}
	if b := a.Block; b != nil {
		out.Phase = "bidding"
		out.Block = &DraftAuctionLot{Player: b.Player, High: b.High, Holder: b.Holder, Deadline: b.Deadline}
	}
	switch {
	case a.Done:
		out.Phase = "done"
	case a.Paused:
		out.Phase = "paused"
	}
	spentByTeam := make(map[string]domain.Money, len(s.Order))
	boughtByTeam := make(map[string]int, len(s.Order))
	out.Sales = make([]DraftAuctionSale, 0, len(a.Sales))
	for _, sale := range a.Sales {
		spentByTeam[sale.Franchise] += sale.Salary
		boughtByTeam[sale.Franchise]++
		out.Sales = append(out.Sales, DraftAuctionSale{Player: sale.Player, Franchise: sale.Franchise,
			Salary: sale.Salary, SoldAt: sale.SoldAt})
	}
	out.Teams = make([]DraftAuctionTeam, 0, len(s.Order))
	for _, f := range s.Order {
		bought := boughtByTeam[f]
		spent := spentByTeam[f]
		out.Teams = append(out.Teams, DraftAuctionTeam{Franchise: f, Room: s.Room[f], Spent: spent,
			MaxBid: auctionMaxBid(s, f, bought, spent), Bought: bought})
	}
	return out, true, nil
}

// auctionMaxBid mirrors rookiedraft.AuctionSetup.MaxBid using pre-aggregated team totals.
func auctionMaxBid(s rookiedraft.AuctionSetup, franchise string, bought int, spent domain.Money) domain.Money {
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

// auctionTaken is every player sold or on the block, so the board drops them.
func auctionTaken(a *DraftAuction) []string {
	var out []string
	for _, s := range a.Sales {
		out = append(out, s.Player)
	}
	if a.Block != nil {
		out = append(out, a.Block.Player)
	}
	return out
}

func withoutPlayers(players []DraftPlayer, gone []string) []DraftPlayer {
	drop := make(map[string]bool, len(gone))
	for _, id := range gone {
		drop[id] = true
	}
	out := make([]DraftPlayer, 0, len(players))
	for _, p := range players {
		if !drop[p.ID] {
			out = append(out, p)
		}
	}
	return out
}

// addAuction fills the room for a startup auction: the auction, and the board less players sold or on the
// block. It reports false, changing nothing, when the draft has no auction.
func (d *NativeDraft) addAuction(basis draftBasis, records, through []Record, at time.Time,
	facts nativecheck.Facts) (bool, error) {
	auction, auctioned, err := auctionRoom(records, basis.key, at)
	if err != nil || !auctioned {
		return false, err
	}
	d.Auction = auction
	// The block and the sales name players no longer on the board: carry their names with the reading.
	if d.Players == nil {
		d.Players = map[string]DraftPlayer{}
	}
	taken := auctionTaken(auction)
	for _, id := range taken {
		d.Players[id] = playerNamed(id, facts)
	}
	// After a hybrid's auction the room is the picks phase: the bought players are on their rosters, so the
	// board the picks read already leaves them out.
	if auction.Phase == "done" && len(basis.draft.Picks) > 0 {
		return false, nil
	}
	d.Draft.Picks = []rookiedraft.Result{}
	if err := d.addRoom(basis, through, facts); err != nil {
		return true, err
	}
	d.Available = withoutPlayers(d.Available, taken)
	return true, nil
}
