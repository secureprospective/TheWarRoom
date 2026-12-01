package history

import (
	"fmt"
	"slices"
	"strings"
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
	room := f.draftReading(first)
	if room.Draft.OnClock != nil {
		t.Fatalf("a pick went on the clock during the auction: %+v", room.Draft.OnClock)
	}
	if a := room.Auction; a == nil || a.Phase != "bidding" || a.Block == nil || a.Block.Holder != other ||
		a.Block.High != 2*minimum || len(a.Teams) != 2 {
		t.Fatalf("room auction: %+v", room.Auction)
	}
	for _, p := range room.Available {
		if p.ID == "1001" {
			t.Fatal("the player on the block is still on the board")
		}
	}
	if p := room.Players["1001"]; p.Name != "Player 001" {
		t.Fatalf("the room cannot name the player on the block: %+v", p)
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
	if err := f.s.ProcessDueAuction(t.Context(), f.league, facts, fixedDraftRanking{}); err != nil {
		t.Fatalf("the worker's sale was refused: %v", err)
	}
	if err := f.s.ProcessDueAuction(t.Context(), f.league, facts, fixedDraftRanking{}); err != nil {
		t.Fatalf("a second pass with nothing due failed: %v", err)
	}
	assets, err := f.s.NativeAssets(t.Context(), f.league)
	if err != nil {
		t.Fatal(err)
	}
	f.c.now = f.c.now.Add(time.Second)
	next := read().Auction.Nominator
	if err := f.try(owner[next], commissioner.DraftNominate, auctionArgs(next, "1001", minimum)); err == nil {
		t.Fatal("a sold player was nominated again")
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

// The computer in the auction, through the real ledger: an empty seat nominates the best player left on its
// turn and outbids an owner up to its price; an owner whose nomination clock runs out gets the computer's
// nomination; the app may never bid for a seated owner, and nobody may nominate a player outside the pool.
func TestStartupAuctionComputerTeamsNominateAndBid(t *testing.T) {
	facts := testFacts(13) // 1001 and 1010 are QBs, 1004 a TE
	f := newAutoPickFixture(t, "native.auction-computer", commissioner.PresetDefault32, 2, 2, "",
		[]string{"franchise.02", "franchise.01"}, facts)
	f.seat("franchise.01", "owner.one")
	f.setRule("draft.startupMethod", `"auction"`)
	f.openStartup()
	key := commissioner.DraftKey{Season: 2026, Startup: true}
	ranking := fixedDraftRanking{order: []string{"1001", "1002", "1004", "1003", "1005", "1006"}}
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
	process := func() {
		t.Helper()
		if err := f.s.ProcessDueAuction(t.Context(), f.league, facts, ranking); err != nil {
			t.Fatalf("auction worker: %v", err)
		}
	}
	setup := read().Setup
	minimum, raise := setup.MinimumSalary, setup.MinimumRaise

	// The empty seat nominates the best player left, at the minimum salary.
	process()
	if b := read().Auction.Block; b == nil || b.Player != "1001" || b.Holder != "franchise.02" || b.High != minimum {
		t.Fatalf("computer nomination: %+v", b)
	}
	// The owner bids; the computer answers with one raise, since it values the best player above that.
	f.c.now = f.c.now.Add(5 * time.Second)
	f.exec("owner.one", commissioner.DraftBid, auctionArgs("franchise.01", "1001", 2*minimum))
	// A computer bid is due now, but the app may not bid for the owner's team.
	if err := f.try(commissioner.DraftAutoPickPrincipal, commissioner.DraftBid,
		auctionArgs("franchise.01", "1001", 4*minimum)); err == nil ||
		!strings.Contains(err.Error(), "the app bids only for teams with no owner or with autodraft on") {
		t.Fatalf("the app bid for a seated owner, or was refused for another reason: %v", err)
	}
	process()
	if b := read().Auction.Block; b.Holder != "franchise.02" || b.High != 2*minimum+raise {
		t.Fatalf("computer bid: %+v", b)
	}
	// The clock runs out: the computer team buys him, and it is the owner's turn to nominate.
	f.c.now = f.c.now.Add(31 * time.Second)
	process()
	a := read()
	if len(a.Auction.Sales) != 1 || a.Recorded != 1 || a.Auction.Nominator != "franchise.01" || a.Auction.Block != nil {
		t.Fatalf("after the sale: %+v recorded %d", a.Auction, a.Recorded)
	}
	// The computer team now has its quarterback: another one is depth to it, a tight end is not.
	recs, err := f.s.nativeRecords(t.Context(), f.league)
	if err != nil {
		t.Fatal(err)
	}
	for player, wantWant := range map[string]float64{"1010": 0.5, "1004": 1} {
		want, err := commissioner.AuctionWants(recs, key, f.c.now, facts, a, []string{"franchise.02"}, player)
		if err != nil || want["franchise.02"] != wantWant {
			t.Fatalf("want for %s: %v %v, expected %v", player, want, err, wantWant)
		}
	}
	// Nobody may nominate a player outside the pool, or one already sold.
	if err := f.try("owner.one", commissioner.DraftNominate, auctionArgs("franchise.01", "9999", minimum)); err == nil {
		t.Fatal("a player outside the pool was nominated")
	}
	// Before the owner's clock runs out the app waits; after, it nominates for them.
	process()
	if read().Auction.Block != nil {
		t.Fatal("the app nominated for an owner whose clock was still running")
	}
	f.c.now = a.Auction.NominateBy.Add(time.Second)
	process()
	// The computer team then bids on him too, one raise over the opening bid.
	if b := read().Auction.Block; b == nil || b.Player != "1002" || b.NominatedBy != "franchise.01" ||
		b.Holder != "franchise.02" || b.High != minimum+raise {
		t.Fatalf("timeout nomination: %+v", b)
	}
}

// A pure auction that has sold every team its players is finished: the app closes it like a draft after its
// last pick, and not a moment before.
func TestPureAuctionClosesWhenEveryTeamHasItsPlayers(t *testing.T) {
	f := newAutoPickFixture(t, "native.auction-close", commissioner.PresetDefault32, 2, 2, "",
		[]string{"franchise.02", "franchise.01"}, testFacts(13))
	f.setRule("draft.startupMethod", `"auction"`)
	f.openStartup()
	a := f.runComputerAuction(func() {
		if f.draftClosed() {
			t.Fatal("the auction closed before every sale was recorded")
		}
	})
	if len(a.Auction.Sales) != 4 {
		t.Fatalf("the auction did not sell every team its 2 players: %d sales", len(a.Auction.Sales))
	}
	if !f.draftClosed() {
		t.Fatal("a finished pure auction was not closed")
	}
}

// Auction then picks: the picks wait for the auction, then run the rounds it left in the startup order, on
// the clock from when it finished, from the players nobody bought; the draft closes after the last pick.
func TestHybridAuctionThenPicks(t *testing.T) {
	f := newAutoPickFixture(t, "native.auction-hybrid", commissioner.PresetDefault32, 2, 3, "",
		[]string{"franchise.02", "franchise.01"}, testFacts(13))
	f.setRule("draft.startupMethod", `"auction_then_picks"`)
	f.setRule("draft.auctionPlayers", "1")
	f.openStartup()
	ranking := fixedDraftRanking{order: []string{"1001", "1002", "1004", "1003", "1005", "1006"}}
	picks := func() int {
		t.Helper()
		if err := f.s.ProcessDueAutoPicks(t.Context(), f.league, f.c.now, f.facts, ranking); err != nil {
			t.Fatalf("auto picks: %v", err)
		}
		return len(f.draftReading("franchise.01").Draft.Picks)
	}
	a := f.runComputerAuction(func() {
		if n := picks(); n != 0 || f.draftClosed() {
			t.Fatalf("the picks began during the auction: %d", n)
		}
	})
	if len(a.Auction.Sales) != 2 {
		t.Fatalf("the auction did not sell each team its 1 player: %d sales", len(a.Auction.Sales))
	}
	sold := map[string]bool{}
	for _, s := range a.Auction.Sales {
		sold[s.Player] = true
	}
	if f.draftClosed() {
		t.Fatal("the draft closed before its picks")
	}
	picks()
	d := f.draftReading("franchise.01")
	if len(d.Draft.Picks) != 4 {
		t.Fatalf("want the 2 rounds the auction left for 2 teams, got %d picks: %+v", len(d.Draft.Picks), d.Draft.Picks)
	}
	for _, p := range d.Draft.Picks {
		if sold[p.Player] || p.Player == "" {
			t.Fatalf("pick %+v took a player bought at auction or none", p)
		}
	}
	if d.Draft.Picks[0].Owner != "franchise.02" {
		t.Fatalf("picks are not in the startup order: %+v", d.Draft.Picks[0])
	}
	if !f.draftClosed() {
		t.Fatal("the draft did not close after its last pick")
	}
	// The room names no draft: with no rookie draft to run it shows the closed startup draft.
	shown, err := f.s.NativeDraft(t.Context(), commissioner.RawNativeDraftScope{League: f.league,
		Franchise: "franchise.01", At: f.c.now}, time.UTC, f.facts)
	if err != nil || shown.Closed == nil {
		t.Fatalf("the room could not show the closed startup draft: %v", err)
	}
}

// After the auction a seated owner makes a snake pick by hand, and the computer teams after him still pick.
// Lab 11-30 (v145): the snake stopped at the computer turn straight after the owner's pick.
func TestHybridComputerPicksAfterAnOwnersPick(t *testing.T) {
	f := newAutoPickFixture(t, "native.auction-hybrid-owner", commissioner.PresetDefault32, 3, 3, "",
		[]string{"franchise.01", "franchise.02", "franchise.03"}, testFacts(13))
	f.setRule("draft.startupMethod", `"auction_then_picks"`)
	f.setRule("draft.auctionPlayers", "1")
	f.openStartup()
	ranking := fixedDraftRanking{order: []string{"1001", "1002", "1003", "1004", "1005", "1006", "1007",
		"1008", "1009", "1010"}}
	f.runComputerAuction(func() {})
	f.seat("franchise.01", "owner.one")
	f.c.now = f.c.now.Add(time.Second)
	for pass := range 12 {
		if err := f.s.ProcessDueAutoPicks(t.Context(), f.league, f.c.now, f.facts, ranking); err != nil {
			t.Fatalf("auto picks: %v", err)
		}
		d := f.draftReading("franchise.01")
		if d.Draft.Exhausted || f.draftClosed() {
			return
		}
		clock := d.Draft.OnClock
		if clock == nil || clock.Owner != "franchise.01" {
			t.Fatalf("pass %d: the computer did not pick; on the clock %+v", pass, clock)
		}
		f.ownerPicks("franchise.01", "owner.one", f.firstUntaken(d))
		f.c.now = f.c.now.Add(time.Second)
	}
	t.Fatal("the draft never finished")
}

// The commissioner pauses a running auction with the draft clock control: a bid clock that runs out while
// paused sells nobody, and resuming gives back the time that was left. Setting a time is refused: the
// auction's clocks are league settings.
func TestCommissionerPausesAndResumesTheAuction(t *testing.T) {
	f := newAutoPickFixture(t, "native.auction-pause", commissioner.PresetDefault32, 2, 2, "",
		[]string{"franchise.02", "franchise.01"}, testFacts(13))
	f.setRule("draft.startupMethod", `"auction"`)
	f.openStartup()
	key := commissioner.DraftKey{Season: 2026, Startup: true}
	ranking := fixedDraftRanking{order: []string{"1001", "1002", "1004", "1003", "1005", "1006"}}
	timer := func(what string, seconds int) commissioner.RawArgs {
		return commissioner.RawArgs{Draft: &commissioner.RawDraftArgs{Season: 2026, Startup: true,
			Act: &commissioner.RawDraftAct{Timer: what, Seconds: seconds}}}
	}
	peek := func() commissioner.AuctionReading {
		t.Helper()
		recs, err := f.s.nativeRecords(t.Context(), f.league)
		if err != nil {
			t.Fatal(err)
		}
		a, _, err := commissioner.ReadAuction(recs, key, f.c.now)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	read := func() commissioner.AuctionReading {
		t.Helper()
		if err := f.s.ProcessDueAuction(t.Context(), f.league, f.facts, ranking); err != nil {
			t.Fatalf("auction worker: %v", err)
		}
		return peek()
	}
	if b := read().Auction.Block; b == nil {
		t.Fatal("no player on the block")
	}
	f.c.now = f.c.now.Add(10 * time.Second)
	if err := f.try("creator", commissioner.DraftTimer, timer(commissioner.TimerSet, 60)); err == nil ||
		!strings.Contains(err.Error(), "league settings") {
		t.Fatalf("setting the auction clock: %v", err)
	}
	f.exec("creator", commissioner.DraftTimer, timer(commissioner.TimerPause, 0))
	f.c.now = f.c.now.Add(5 * time.Minute)
	if a := read(); len(a.Auction.Sales) != 0 || !a.Auction.Paused || a.Auction.Block == nil {
		t.Fatalf("paused auction moved: sales %d paused %v", len(a.Auction.Sales), a.Auction.Paused)
	}
	f.exec("creator", commissioner.DraftTimer, timer(commissioner.TimerResume, 0))
	if b := peek().Auction.Block; b == nil || !b.Deadline.Equal(f.c.now.Add(20*time.Second)) {
		t.Fatalf("resuming did not give back the 20 seconds that were left: %+v (now %v)", b, f.c.now)
	}
	for range 10 {
		if a := read(); len(a.Auction.Sales) > 0 {
			return
		}
		f.c.now = f.c.now.Add(31 * time.Second)
	}
	t.Fatal("no sale after the auction resumed")
}

// runComputerAuction runs an auction of computer teams to its end through the worker, calling between after
// every pass before the end, and returns the finished auction.
func (f *autoPickFixture) runComputerAuction(between func()) commissioner.AuctionReading {
	f.t.Helper()
	key := commissioner.DraftKey{Season: 2026, Startup: true}
	ranking := fixedDraftRanking{order: []string{"1001", "1002", "1004", "1003", "1005", "1006"}}
	for range 40 {
		between()
		if err := f.s.ProcessDueAuction(f.t.Context(), f.league, f.facts, ranking); err != nil {
			f.t.Fatalf("auction worker: %v", err)
		}
		recs, err := f.s.nativeRecords(f.t.Context(), f.league)
		if err != nil {
			f.t.Fatal(err)
		}
		a, _, err := commissioner.ReadAuction(recs, key, f.c.now)
		if err != nil {
			f.t.Fatal(err)
		}
		if a.Auction.Done && a.Recorded == len(a.Auction.Sales) {
			return a
		}
		f.c.now = f.c.now.Add(31 * time.Second)
	}
	f.t.Fatal("the auction did not finish in 40 passes")
	return commissioner.AuctionReading{}
}

// draftClosed closes every finished draft as the worker does and reports whether the startup draft closed.
func (f *autoPickFixture) draftClosed() bool {
	f.t.Helper()
	if err := f.s.CloseFinishedDrafts(f.t.Context(), f.league, f.facts); err != nil {
		f.t.Fatalf("CloseFinishedDrafts: %v", err)
	}
	recs, err := f.s.nativeRecords(f.t.Context(), f.league)
	if err != nil {
		f.t.Fatal(err)
	}
	return slices.ContainsFunc(recs, func(r commissioner.Record) bool {
		return r.Command.Command == commissioner.DraftArchive
	})
}

// try sends one command and returns its refusal.
func (f *autoPickFixture) try(principal, cmd string, args commissioner.RawArgs) error {
	f.t.Helper()
	recs, err := f.s.nativeRecords(f.t.Context(), f.league)
	if err != nil {
		f.t.Fatal(err)
	}
	raw := commissioner.RawCommand{League: f.league, Command: cmd, Args: args, Expected: int64(len(recs)),
		Request: fmt.Sprintf("try.%d.%s", len(recs), cmd), Reason: "Test", Effective: "now", Visibility: "league"}
	_, err = f.s.ExecuteCommissionerWithFacts(f.t.Context(), raw, principal, nil, f.facts, time.UTC)
	return err
}

// A computer team on the clock is due now, so the worker's next wake is within seconds, not the pick clock's
// deadline hours away: on the Lab (11-30) the snake stopped at a computer team's pick until a restart.
func TestNextDraftDeadlineWakesForAComputerTurn(t *testing.T) {
	f := newAutoPickFixture(t, "native.wake-computer", commissioner.PresetDefault32, 2, 2, "",
		[]string{"franchise.02", "franchise.01"}, testFacts(13))
	f.openStartup()
	next, err := f.s.NextDraftDeadline(t.Context(), f.league, f.c.now)
	if err != nil {
		t.Fatal(err)
	}
	if next.IsZero() || next.After(f.c.now.Add(10*time.Second)) {
		t.Fatalf("next wake %v, want within 10 seconds of %v", next, f.c.now)
	}
	f.seat("franchise.02", "owner.two")
	if next, err = f.s.NextDraftDeadline(t.Context(), f.league, f.c.now); err != nil ||
		!next.After(f.c.now.Add(time.Minute)) {
		t.Fatalf("an owner's turn wakes at %v (%v), want its pick clock", next, err)
	}
}

// The commissioner undoes the last sale by restoring the draft to how it stood after the sale before it:
// the later nomination, bids and sale are set aside, the player leaves the roster and goes back on the
// board, and the nomination clock starts fresh from the restore instead of running out at once.
func TestCommissionerRestoresTheAuctionToAnEarlierSale(t *testing.T) {
	f := newAutoPickFixture(t, "native.auction-undo", commissioner.PresetDefault32, 2, 2, "",
		[]string{"franchise.02", "franchise.01"}, testFacts(13))
	f.setRule("draft.startupMethod", `"auction"`)
	f.openStartup()
	key := commissioner.DraftKey{Season: 2026, Startup: true}
	a := f.runComputerAuction(func() {})
	if len(a.Auction.Sales) != 4 {
		t.Fatalf("want 4 sales before the undo, got %d", len(a.Auction.Sales))
	}
	recs, err := f.s.nativeRecords(t.Context(), f.league)
	if err != nil {
		t.Fatal(err)
	}
	var sales []string
	for _, r := range recs {
		if r.Command.Command == commissioner.DraftSale {
			sales = append(sales, r.Receipt.Entry)
		}
	}
	undone := a.Auction.Sales[3]
	f.c.now = f.c.now.Add(10 * time.Minute)
	if err := f.try("creator", commissioner.DraftRevert, commissioner.RawArgs{Draft: &commissioner.RawDraftArgs{
		Season: 2026, Startup: true, Act: &commissioner.RawDraftAct{To: sales[2]}}}); err != nil {
		t.Fatalf("restore to the third sale: %v", err)
	}
	recs, err = f.s.nativeRecords(t.Context(), f.league)
	if err != nil {
		t.Fatal(err)
	}
	after, _, err := commissioner.ReadAuction(recs, key, f.c.now)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Auction.Sales) != 3 || after.Recorded != 3 || after.Auction.Done {
		t.Fatalf("after the restore: %d sales, %d recorded, done %v", len(after.Auction.Sales), after.Recorded,
			after.Auction.Done)
	}
	if after.Auction.Block != nil || !after.Auction.NominateBy.After(f.c.now) {
		t.Fatalf("the nomination clock did not start fresh: block %+v, nominate by %v (now %v)",
			after.Auction.Block, after.Auction.NominateBy, f.c.now)
	}
	assets, err := f.s.NativeAssets(t.Context(), f.league)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range assets.Snapshot.Players {
		if p.ID == undone.Player {
			t.Fatalf("the undone sale's player %s is still on a roster", p.ID)
		}
	}
	if again := f.runComputerAuction(func() {}); len(again.Auction.Sales) != 4 {
		t.Fatalf("the auction did not finish again after the undo: %d sales", len(again.Auction.Sales))
	}
}

// The commissioner ends an auction early: no more nominations, the player up for bids goes back unsold, and
// the draft moves on as if the auction had run out: a pure auction closes; auction then snake starts picks.
func TestCommissionerEndsTheAuctionEarly(t *testing.T) {
	for _, method := range []string{`"auction"`, `"auction_then_picks"`} {
		f := newAutoPickFixture(t, "native.auction-end", commissioner.PresetDefault32, 2, 3, "",
			[]string{"franchise.02", "franchise.01"}, testFacts(13))
		f.setRule("draft.startupMethod", method)
		f.setRule("draft.auctionPlayers", "2")
		f.openStartup()
		key := commissioner.DraftKey{Season: 2026, Startup: true}
		ranking := fixedDraftRanking{order: []string{"1001", "1002", "1004", "1003", "1005", "1006"}}
		for pass := 0; ; pass++ { // run until one sale is recorded and the next player is up
			if err := f.s.ProcessDueAuction(t.Context(), f.league, f.facts, ranking); err != nil {
				t.Fatal(err)
			}
			recs, err := f.s.nativeRecords(t.Context(), f.league)
			if err != nil {
				t.Fatal(err)
			}
			if a, _, _ := commissioner.ReadAuction(recs, key, f.c.now); a.Recorded >= 1 && a.Auction.Block != nil {
				break
			}
			if pass > 20 {
				t.Fatalf("%s: no sale with a player up", method)
			}
			f.c.now = f.c.now.Add(31 * time.Second)
		}
		end := commissioner.RawArgs{Draft: &commissioner.RawDraftArgs{Season: 2026, Startup: true,
			Act: &commissioner.RawDraftAct{Timer: commissioner.TimerEnd}}}
		if err := f.try("creator", commissioner.DraftTimer, end); err != nil {
			t.Fatalf("%s: end the auction: %v", method, err)
		}
		recs, err := f.s.nativeRecords(t.Context(), f.league)
		if err != nil {
			t.Fatal(err)
		}
		a, _, err := commissioner.ReadAuction(recs, key, f.c.now)
		if err != nil || !a.Auction.Done || a.Auction.Block != nil {
			t.Fatalf("%s: the auction did not end: %v %+v", method, err, a.Auction)
		}
		if err := f.try("creator", commissioner.DraftTimer, end); err == nil {
			t.Fatalf("%s: an ended auction was ended again", method)
		}
		// A lot whose clock ran out before the end is sold: the worker records it, then the draft moves on.
		if err := f.s.ProcessDueAuction(t.Context(), f.league, f.facts, ranking); err != nil {
			t.Fatal(err)
		}
		if method == `"auction"` {
			if !f.draftClosed() {
				t.Fatal("the pure auction did not close after it ended")
			}
			continue
		}
		if f.draftClosed() {
			t.Fatal("auction then snake closed instead of starting its picks")
		}
		if d := f.draftReading("franchise.01"); len(d.Draft.Picks) != 2 || d.Draft.OnClock == nil {
			t.Fatalf("want the 1 round the auction left for 2 teams, got %d picks, clock %+v",
				len(d.Draft.Picks), d.Draft.OnClock)
		}
	}
}

// Undo while the auction is still running: the common case on draft night (Lab 11-30: refused with "the
// draft is not ready: the startup draft is an auction").
func TestCommissionerUndoesASaleMidAuction(t *testing.T) {
	f := newAutoPickFixture(t, "native.auction-undo-live", commissioner.PresetDefault32, 2, 3, "",
		[]string{"franchise.02", "franchise.01"}, testFacts(13))
	f.setRule("draft.startupMethod", `"auction"`)
	f.openStartup()
	key := commissioner.DraftKey{Season: 2026, Startup: true}
	ranking := fixedDraftRanking{order: []string{"1001", "1002", "1004", "1003", "1005", "1006"}}
	var sales []string
	for pass := 0; len(sales) < 2; pass++ {
		if pass > 30 {
			t.Fatal("no two sales")
		}
		if err := f.s.ProcessDueAuction(t.Context(), f.league, f.facts, ranking); err != nil {
			t.Fatal(err)
		}
		f.c.now = f.c.now.Add(31 * time.Second)
		recs, err := f.s.nativeRecords(t.Context(), f.league)
		if err != nil {
			t.Fatal(err)
		}
		sales = sales[:0]
		for _, r := range recs {
			if r.Command.Command == commissioner.DraftSale {
				sales = append(sales, r.Receipt.Entry)
			}
		}
	}
	// Paused first, as the room asks: the pause is no restore point, so the second point is the sale before
	// the latest (Lab 11-30: the pause took that place and "undo the last sale" undid nothing).
	f.exec("creator", commissioner.DraftTimer, commissioner.RawArgs{Draft: &commissioner.RawDraftArgs{
		Season: 2026, Startup: true, Act: &commissioner.RawDraftAct{Timer: commissioner.TimerPause}}})
	points := f.draftReading("franchise.01").Checkpoints
	if len(points) != 3 || points[0].Entry != sales[1] || points[1].Entry != sales[0] {
		t.Fatalf("restore points should be the two sales then the opening: %+v", points)
	}
	undo := commissioner.RawArgs{Draft: &commissioner.RawDraftArgs{
		Season: 2026, Startup: true, Act: &commissioner.RawDraftAct{To: points[1].Entry}}}
	recs, err := f.s.nativeRecords(t.Context(), f.league)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := f.s.PreviewCommissionerWithFacts(t.Context(), commissioner.RawCommand{League: f.league,
		Command: commissioner.DraftRevert, Args: undo, Expected: int64(len(recs)), Request: "preview.undo",
		Reason: "Test", Effective: "now", Visibility: "league"}, "creator", nil, commissioner.PreviewCatalogue{},
		f.facts, time.UTC)
	if words := fmt.Sprint(preview.Fields); err != nil || !strings.Contains(words, "The auction") ||
		!strings.Contains(words, "1 later sale") {
		t.Fatalf("the undo preview should speak of the auction's sales: %v %s", err, words)
	}
	if err := f.try("creator", commissioner.DraftRevert, undo); err != nil {
		t.Fatalf("undo the second sale mid-auction: %v", err)
	}
	recs, err = f.s.nativeRecords(t.Context(), f.league)
	if err != nil {
		t.Fatal(err)
	}
	a, _, err := commissioner.ReadAuction(recs, key, f.c.now)
	if err != nil || a.Recorded != 1 || len(a.Auction.Sales) != 1 || a.Auction.Done || !a.Auction.Paused {
		// An undo made while paused stays paused (Lab 11-30: it started the clocks again).
		t.Fatalf("after the undo: %v, %d recorded, %d sales, paused %v", err, a.Recorded,
			len(a.Auction.Sales), a.Auction.Paused)
	}
}

// During a running auction the commissioner's pause is not refused as stale: the computer's bids move the
// league every few seconds between the preview and the confirm (Lab 11-30, v153).
func TestCommissionerPausesARunningAuctionFromAnOlderView(t *testing.T) {
	f := newAutoPickFixture(t, "native.auction-pause-stale", commissioner.PresetDefault32, 2, 3, "",
		[]string{"franchise.02", "franchise.01"}, testFacts(13))
	f.setRule("draft.startupMethod", `"auction"`)
	f.openStartup()
	ranking := fixedDraftRanking{order: []string{"1001", "1002", "1004", "1003", "1005", "1006"}}
	recs, err := f.s.nativeRecords(t.Context(), f.league)
	if err != nil {
		t.Fatal(err)
	}
	seen := int64(len(recs))
	for range 3 {
		if err := f.s.ProcessDueAuction(t.Context(), f.league, f.facts, ranking); err != nil {
			t.Fatal(err)
		}
		f.c.now = f.c.now.Add(5 * time.Second)
	}
	pause := commissioner.RawCommand{League: f.league, Command: commissioner.DraftTimer, Expected: seen,
		Request: "pause.old-view", Reason: "Test", Effective: "now", Visibility: "league",
		Args: commissioner.RawArgs{Draft: &commissioner.RawDraftArgs{Season: 2026, Startup: true,
			Act: &commissioner.RawDraftAct{Timer: commissioner.TimerPause}}}}
	if _, err := f.s.ExecuteCommissionerWithFacts(t.Context(), pause, "creator", nil, f.facts, time.UTC); err != nil {
		t.Fatalf("pause from the view before the bids: %v", err)
	}
}
