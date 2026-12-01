package commissioner

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/engine/rookiedraft"
	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

// The computer's turns in the startup auction (docs/specs/auction-draft.md, item 7). The app nominates for
// a team with no owner or with autodraft on as soon as it is that team's turn, and for any team whose
// nomination clock runs out; it bids for the computer teams on every player up. The worker supplies the
// ranking; these functions say when the app must act and check, inside the write, that it still may.

// AuctionComputer reports whether the app bids and nominates for the franchise: it has no seated owner, or
// its owner turned autodraft on for this draft.
func AuctionComputer(records []Record, key DraftKey, franchise string, at time.Time) (bool, error) {
	through := RecordsThrough(records, at)
	vacant, err := AutomaticFranchise(through, franchise)
	if err != nil || vacant {
		return vacant, err
	}
	return Autodrafting(through, key, franchise), nil
}

// AuctionComputers lists the auction's computer teams at the instant, in nomination order.
func AuctionComputers(records []Record, key DraftKey, setup rookiedraft.AuctionSetup, at time.Time) ([]string, error) {
	var out []string
	for _, f := range setup.Order {
		auto, err := AuctionComputer(records, key, f, at)
		if err != nil {
			return nil, err
		}
		if auto {
			out = append(out, f)
		}
	}
	return out, nil
}

// AuctionPool is every player the startup auction may still sell: the startup pool less anyone on a team
// or already sold. The player up for bids stays in it.
func AuctionPool(records []Record, key DraftKey, at time.Time, facts nativecheck.Facts) ([]string, error) {
	open, ok := startupOpened(records, key)
	if !ok {
		return nil, errors.New("the startup draft has not opened")
	}
	basis, ready, err := startupBasis(records, key, open.Receipt.RecordedAt)
	if err != nil {
		return nil, err
	}
	if !ready {
		return nil, errors.New(basis.words)
	}
	assets, err := NativeAssetsReading(records[0].Command.League, RecordsThrough(records, at))
	if err != nil {
		return nil, fmt.Errorf("read rosters: %w", err)
	}
	taken := draftTakenSet(basis, assets)
	reading, ok, err := ReadAuction(records, key, at)
	if err != nil {
		return nil, err
	}
	if ok {
		for _, s := range reading.Auction.Sales {
			taken[s.Player] = true
		}
	}
	players := startupPool(facts, taken, basis.pool, key.Season)
	ids := make([]string, len(players))
	for i, p := range players {
		ids[i] = p.ID
	}
	return ids, nil
}

// AuctionTurn is a step the app owes the auction now: a nomination for Franchise, or bids on the player up.
type AuctionTurn struct {
	Key       DraftKey
	Kind      rookiedraft.AuctionActKind
	Franchise string
	Reading   AuctionReading
	Computers []string
}

// DueAuctionTurn says what the app owes the auction at the instant, if anything: a nomination when the
// nominator is a computer team or let the clock run out, or a look at computer bids when a player is up
// and a computer team other than the high bidder could bid. A sale the clock has made comes first.
func DueAuctionTurn(records []Record, key DraftKey, at time.Time) (AuctionTurn, bool, error) {
	reading, ok, err := ReadAuction(records, key, at)
	if err != nil || !ok {
		return AuctionTurn{}, false, err
	}
	if _, closed := closeRecord(records, key); closed {
		return AuctionTurn{}, false, nil
	}
	a := reading.Auction
	if a.Done || a.Paused || reading.Recorded < len(a.Sales) {
		return AuctionTurn{}, false, nil
	}
	computers, err := AuctionComputers(records, key, reading.Setup, at)
	if err != nil {
		return AuctionTurn{}, false, err
	}
	turn := AuctionTurn{Key: key, Reading: reading, Computers: computers}
	if a.Block == nil {
		if a.Nominator == "" || !slices.Contains(computers, a.Nominator) && at.Before(a.NominateBy) {
			return AuctionTurn{}, false, nil
		}
		turn.Kind, turn.Franchise = rookiedraft.Nominate, a.Nominator
		return turn, true, nil
	}
	for _, f := range computers {
		if f != a.Block.Holder && reading.Setup.MaxBid(a, f) > a.Block.High {
			turn.Kind = rookiedraft.Bid
			return turn, true, nil
		}
	}
	return AuctionTurn{}, false, nil
}

// CheckAutoAuctionAppend checks a nomination or bid the app records: a nomination only for the team whose
// turn it is when that team is a computer team or its clock ran out, a bid only for a computer team, a
// nominated player only from the auction's pool, and then every rule an owner's step must pass.
func CheckAutoAuctionAppend(raw RawCommand, records []Record, at time.Time, facts nativecheck.Facts) error {
	d := raw.Args.Draft
	if (raw.Command != DraftNominate && raw.Command != DraftBid) || d == nil || d.Act == nil {
		return Refused(errors.New("the app records only auction nominations and bids here"))
	}
	key := d.key()
	turn, due, err := DueAuctionTurn(records, key, at)
	if err != nil {
		return err
	}
	switch {
	case !due:
		return Refused(errors.New("the app owes the auction nothing now"))
	case raw.Command == DraftNominate && (turn.Kind != rookiedraft.Nominate || turn.Franchise != d.Act.Franchise):
		return Refused(errors.New("it is not this team's turn for the app to nominate"))
	case raw.Command == DraftBid && (turn.Kind != rookiedraft.Bid || !slices.Contains(turn.Computers, d.Act.Franchise)):
		return Refused(errors.New("the app bids only for teams with no owner or with autodraft on"))
	}
	if err := CheckAuctionPoolAppend(raw, records, at, facts); err != nil {
		return err
	}
	return Refused(checkAuctionAppend(raw, records, at))
}

// CheckAuctionPoolAppend refuses a nomination of a player outside the startup auction's pool.
func CheckAuctionPoolAppend(raw RawCommand, records []Record, at time.Time, facts nativecheck.Facts) error {
	d := raw.Args.Draft
	if raw.Command != DraftNominate || d == nil || d.Act == nil || len(facts) == 0 {
		return nil
	}
	pool, err := AuctionPool(records, d.key(), at, facts)
	if err != nil {
		return Refused(err)
	}
	if !slices.Contains(pool, d.Act.Player) {
		return Refused(errors.New("choose a player from this draft's pool who is still available"))
	}
	return nil
}

// depthWant is how much a computer team wants a player at a position its lineup already fills.
const depthWant = 0.5

// AuctionWants is how much each computer team wants the player up: fully when its starting lineup still
// needs his position, half for depth. Players on its roster and sales not yet recorded both count.
func AuctionWants(records []Record, key DraftKey, at time.Time, facts nativecheck.Facts, reading AuctionReading,
	computers []string, player string) (map[string]float64, error) {
	want := make(map[string]float64, len(computers))
	for _, f := range computers {
		want[f] = 1
	}
	pf, ok := facts.Of(player)
	if !ok || pf.Position == "" {
		return want, nil
	}
	rules, err := RulesNow(records, at)
	if err != nil {
		return nil, err
	}
	assets, err := NativeAssetsReading(records[0].Command.League, RecordsThrough(records, at))
	if err != nil {
		return nil, fmt.Errorf("read rosters: %w", err)
	}
	held := map[string]map[leaguerules.Position]int{}
	count := func(franchise, id string) {
		if p, ok := facts.Of(id); ok && p.Position != "" {
			if held[franchise] == nil {
				held[franchise] = map[leaguerules.Position]int{}
			}
			held[franchise][p.Position]++
		}
	}
	if assets.Seeded {
		for _, p := range assets.Snapshot.Players {
			if assets.Snapshot.SideOf(p.Franchise) == key.Side {
				count(p.Franchise, p.ID)
			}
		}
	}
	for _, s := range reading.Auction.Sales[min(reading.Recorded, len(reading.Auction.Sales)):] {
		count(s.Franchise, s.Player)
	}
	for _, f := range computers {
		if !nativecheck.LineupNeedsPosition(rules.Lineup, held[f], pf.Position) {
			want[f] = depthWant
		}
	}
	return want, nil
}

// NextAuctionDeadline is the soonest instant after at when an open startup auction owes the app a step: the
// bid clock of the player up running out, or the nomination clock of the team whose turn it is. Zero when no
// auction is waiting on a clock. The worker wakes then, so a sale or a timed-out nomination is not left to
// its routine check.
func NextAuctionDeadline(records []Record, at time.Time) (time.Time, error) {
	var next time.Time
	for _, key := range startupKeys(records) {
		reading, ok, err := ReadAuction(records, key, at)
		if err != nil || !ok {
			continue
		}
		if _, closed := closeRecord(records, key); closed {
			continue
		}
		a := reading.Auction
		var due time.Time
		switch {
		case a.Done || a.Paused:
			continue
		case a.Block != nil:
			due = a.Block.Deadline
		default:
			due = a.NominateBy
		}
		if !due.IsZero() && (next.IsZero() || due.Before(next)) {
			next = due
		}
	}
	return next, nil
}
