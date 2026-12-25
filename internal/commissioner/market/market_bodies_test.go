package market

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/domain"
	"github.com/secureprospective/TheWarRoom/internal/governance"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

func TestMain(m *testing.M) {
	update := flag.Bool("update", false, "rewrite market body goldens")
	flag.Parse()
	if *update {
		if err := os.Setenv("TWR_WRITE_MARKET_BODIES", "1"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	os.Exit(m.Run())
}

type marketFixture struct {
	b     *ledgerBuilder
	facts nativecheck.Facts
	now   time.Time
	setup bool
}

func newMarketFixture(t *testing.T) *marketFixture {
	t.Helper()
	b := rolloverLedger(t)
	now := seasonMoment(13)
	for i := 1; i <= 32; i++ {
		b.records[1].Command.Args.Native.StandingsOrder = append(b.records[1].Command.Args.Native.StandingsOrder, fmt.Sprintf("franchise.%02d", i))
	}
	for _, rule := range [][2]string{
		{"roster.limits", `{"min":0,"max":100}`},
		{"cap.amount", `100000000000`},
		{"calendar.windows", `{"native":{"start":{"month":1,"day":1},"opens":["cut","waiver_claim","ufa_bid","trade","ir"]}}`},
		{"calendar.tradeDeadline", `"2026-12-01T00:00:00Z"`},
		{"trades.dotSeats", `4`},
	} {
		b.set(rule[0], rule[1], "now", seasonMoment(5))
	}
	return &marketFixture{b: b, now: now, facts: nativecheck.Facts{"5001": {Name: "Free Agent"}}}
}

func (f *marketFixture) act(t *testing.T, command string, args commissioner.RawArgs, principal string) string {
	t.Helper()
	visibility := "league"
	if commissioner.OwnerBidAction(command) != "" || command == commissioner.WaiverClaim {
		visibility = "private"
	}
	input := commissioner.RawCommand{League: rolloverLeague, Command: command, Args: args, Request: fmt.Sprintf("request.%d", len(f.b.records)), Reason: "Recorded change", Effective: "now", Visibility: visibility}
	encoded, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := commissioner.Decode(string(encoded))
	if err != nil {
		t.Fatalf("%s decode: %v", command, err)
	}
	switch {
	case commissioner.BidCommand(command):
		err = PrepareBidAppend(&raw, f.b.records, f.now, f.facts, time.UTC, BidEnvironment{Season: nativecheck.BidSeason{Week: 5, WeekKnown: true}})
	case commissioner.WaiverCommand(command):
		err = PrepareWaiverAppend(&raw, principal, f.b.records, f.now, f.facts, time.UTC)
	case commissioner.TradeCommand(command):
		err = PrepareTradeAppend(&raw, principal, f.b.records, f.now, f.facts, time.UTC)
	}
	if err != nil {
		t.Fatalf("%s prepare: %v", command, err)
	}
	if f.setup {
		entry := f.b.add(raw, f.now)
		f.b.records[len(f.b.records)-1].Principal = principal
		return entry
	}
	got, err := json.MarshalIndent(raw.Args, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := "testdata/market-bodies/" + command + ".json"
	if os.Getenv("TWR_WRITE_MARKET_BODIES") == "1" {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s: appended body differs from golden", command)
	}
	entry := f.b.add(raw, f.now)
	f.b.records[len(f.b.records)-1].Principal = principal
	return entry
}

func TestNativeBidWinsAreNewestFirstAndExcludeUnrevealedBids(t *testing.T) {
	f := newMarketFixture(t)
	f.facts["5002"] = nativecheck.PlayerFacts{Name: "Second winner"}
	f.facts["5003"] = nativecheck.PlayerFacts{Name: "Still sealed"}
	f.b.set("bids.ufa", `"blind"`, "now", seasonMoment(5))
	f.setup = true
	f.act(t, commissioner.BidPlace, commissioner.RawArgs{Bid: &commissioner.RawBidArgs{Player: "5001",
		Franchise: "franchise.01", Salary: 600000000, Years: 2}}, "owner.one")
	f.act(t, commissioner.BidPlace, commissioner.RawArgs{Bid: &commissioner.RawBidArgs{Player: "5001",
		Franchise: "franchise.02", Salary: 400000000, Years: 2}}, "owner.two")
	f.now = f.now.Add(2 * time.Hour)
	f.act(t, commissioner.BidsProcess, commissioner.RawArgs{Bid: &commissioner.RawBidArgs{Player: "5001"}}, "creator")
	firstDecided := f.now

	f.now = f.now.Add(time.Hour)
	f.act(t, commissioner.BidPlace, commissioner.RawArgs{Bid: &commissioner.RawBidArgs{Player: "5002",
		Franchise: "franchise.03", Salary: 700000000, Years: 3}}, "owner.three")
	f.now = f.now.Add(2 * time.Hour)
	f.act(t, commissioner.BidsProcess, commissioner.RawArgs{Bid: &commissioner.RawBidArgs{Player: "5002"}}, "creator")
	secondDecided := f.now

	f.act(t, commissioner.BidPlace, commissioner.RawArgs{Bid: &commissioner.RawBidArgs{Player: "5003",
		Franchise: "franchise.04", Salary: 1111000000, Years: 1}}, "owner.four")
	f.act(t, commissioner.BidPlace, commissioner.RawArgs{Bid: &commissioner.RawBidArgs{Player: "5003",
		Franchise: "franchise.05", Salary: 1100000000, Years: 1}}, "owner.five")

	wins, err := NativeBidWinsReading(rolloverLeague, f.b.records, f.now, time.UTC, f.facts)
	if err != nil {
		t.Fatal(err)
	}
	if len(wins.Wins) != 2 || wins.Wins[0].Player != "5002" || wins.Wins[1].Player != "5001" {
		t.Fatalf("wins are not newest first: %+v", wins.Wins)
	}
	if got := wins.Wins[0]; got.Name != "Second winner" || got.Team != "Team 3" || got.Salary != 700000000 ||
		got.Years != 3 || !got.DecidedAt.Equal(secondDecided) {
		t.Fatalf("newest award facts: %+v", got)
	}
	if got := wins.Wins[1]; got.Name != "Free Agent" || got.Team != "Team 1" || got.Salary != 600000000 ||
		got.Years != 2 || !got.DecidedAt.Equal(firstDecided) {
		t.Fatalf("earlier award facts: %+v", got)
	}
	payload, err := json.Marshal(wins)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"400000000", "1111000000", "1100000000", "Still sealed", "bids", "points"} {
		if bytes.Contains(payload, []byte(secret)) {
			t.Fatalf("wins payload exposes sealed or losing bid detail %q: %s", secret, payload)
		}
	}
}

func TestMarketBodies(t *testing.T) { marketBodiesLedger(t) }

func TestBidWithdrawIsAlwaysRefused(t *testing.T) {
	f := newMarketFixture(t)
	f.setup = true
	bid := f.act(t, commissioner.BidPlace, commissioner.RawArgs{Bid: &commissioner.RawBidArgs{
		Player: "5001", Franchise: "franchise.01", Salary: 500000000, Years: 2,
	}}, "owner.one")
	records := len(f.b.records)
	raw := commissioner.RawCommand{League: rolloverLeague, Command: commissioner.BidWithdraw,
		Args:       commissioner.RawArgs{Bid: &commissioner.RawBidArgs{Bid: bid, Franchise: "franchise.01"}},
		Visibility: "private"}
	err := PrepareBidAppend(&raw, f.b.records, f.now, f.facts, time.UTC,
		BidEnvironment{Season: nativecheck.BidSeason{Week: 5, WeekKnown: true}})
	if err == nil || err.Error() != "a bid is binding: it ends only when it is outbid or wins" {
		t.Fatalf("bid withdrawal refusal = %v", err)
	}
	if len(f.b.records) != records {
		t.Fatalf("refused withdrawal changed ledger from %d records to %d", records, len(f.b.records))
	}
}

func TestClosedOLineCardBidTargetHidesOwnershipOracle(t *testing.T) {
	b := newLedger(t, commissioner.PresetDefault32)
	seedRaw, err := commissioner.NativeSeedCommand(b.records, rolloverLeague, "start", "Start", 1, seasonMoment(2))
	if err != nil {
		t.Fatal(err)
	}
	b.add(seedRaw, seasonMoment(2))
	b.set("calendar.boundary", `"start_of_day"`, "now", seasonMoment(3))
	b.set("calendar.windows", `{"native":{"start":{"month":1,"day":1},"opens":["cut","waiver_claim","ufa_bid","trade","ir"]}}`, "now", seasonMoment(4))

	now := seasonMoment(13)
	facts := nativecheck.Facts{balCard: {Name: "Baltimore O-Line", Position: "OL"}}
	placeRaw := commissioner.RawCommand{League: rolloverLeague, Command: commissioner.BidPlace,
		Args:    commissioner.RawArgs{Bid: &commissioner.RawBidArgs{Player: balCard, Franchise: "franchise.02", Salary: 100000000, Years: 1}},
		Request: "card.bid", Reason: "Card bid", Effective: "now", Visibility: "private"}
	if err := PrepareBidAppend(&placeRaw, b.records, now, facts, time.UTC, BidEnvironment{}); err != nil {
		t.Fatal(err)
	}
	cardBid := b.add(placeRaw, now)
	b.records[len(b.records)-1].Principal = "owner.two"

	now = now.Add(7 * 24 * time.Hour)
	processRaw := commissioner.RawCommand{League: rolloverLeague, Command: commissioner.BidsProcess,
		Args:    commissioner.RawArgs{Bid: &commissioner.RawBidArgs{Player: balCard}},
		Request: "card.process", Reason: "Process card bid", Effective: "now", Visibility: "league"}
	if err := PrepareBidAppend(&processRaw, b.records, now, facts, time.UTC, BidEnvironment{}); err != nil {
		t.Fatal(err)
	}
	b.add(processRaw, now)

	closeRaw := commissioner.RawCommand{League: rolloverLeague, Command: commissioner.OLineAuctionClose,
		Request: "oline.close", Reason: "Close O-Line auction", Effective: "now", Visibility: "league"}
	if err := commissioner.PrepareOLineClose(&closeRaw, b.records, now); err != nil {
		t.Fatal(err)
	}
	b.add(closeRaw, now)

	raiseWith := func(target string) error {
		raw := commissioner.RawCommand{League: rolloverLeague, Command: commissioner.BidRaise,
			Args:    commissioner.RawArgs{Bid: &commissioner.RawBidArgs{Bid: target, Franchise: "franchise.01", Salary: 200000000, Years: 1}},
			Request: "raise." + target, Reason: "Raise", Effective: "now", Visibility: "private"}
		return PrepareBidAppend(&raw, b.records, now, facts, time.UTC, BidEnvironment{})
	}
	raiseReal, raiseMissing := raiseWith(cardBid), raiseWith("act.does-not-exist")
	if raiseReal == nil || raiseMissing == nil || raiseReal.Error() != raiseMissing.Error() ||
		strings.Contains(raiseReal.Error(), "O-Line auction is closed") {
		t.Fatalf("bid.raise oracle leak: real=%v missing=%v", raiseReal, raiseMissing)
	}

	withdrawWith := func(target string) error {
		raw := commissioner.RawCommand{League: rolloverLeague, Command: commissioner.BidWithdraw,
			Args:    commissioner.RawArgs{Bid: &commissioner.RawBidArgs{Bid: target, Franchise: "franchise.01"}},
			Request: "withdraw." + target, Reason: "Withdraw", Effective: "now", Visibility: "private"}
		return PrepareBidAppend(&raw, b.records, now, facts, time.UTC, BidEnvironment{})
	}
	withdrawReal, withdrawMissing := withdrawWith(cardBid), withdrawWith("act.does-not-exist")
	if withdrawReal == nil || withdrawMissing == nil || withdrawReal.Error() != withdrawMissing.Error() ||
		strings.Contains(withdrawReal.Error(), "O-Line auction is closed") {
		t.Fatalf("bid.withdraw oracle leak: real=%v missing=%v", withdrawReal, withdrawMissing)
	}
}

func TestSeatReplacementClearsDepartingOwnersPendingWaiverClaim(t *testing.T) {
	f := newMarketFixture(t)
	f.b.records[1].Command.Args.Native.Players = append(f.b.records[1].Command.Args.Native.Players,
		commissioner.NativePlayer{ID: "0004", Name: "Cut One", Franchise: "franchise.01", Status: domain.RosterActive, Salary: 300, ExpirationYear: 2027},
		commissioner.NativePlayer{ID: "0005", Name: "Cut Two", Franchise: "franchise.01", Status: domain.RosterActive, Salary: 300, ExpirationYear: 2027})
	f.facts["0004"] = nativecheck.PlayerFacts{Name: "Cut One"}
	f.facts["0005"] = nativecheck.PlayerFacts{Name: "Cut Two"}
	f.setup = true

	seat := func(franchise, owner string) {
		f.b.add(commissioner.RawCommand{League: rolloverLeague, Command: "commish.seat.replace",
			Args:    commissioner.RawArgs{People: &commissioner.RawPeople{Franchise: franchise, Principal: owner}},
			Request: "seat." + franchise + "." + owner, Reason: "Seat owner", Effective: "now", Visibility: "league"}, f.now)
	}
	seat("franchise.01", "owner.one")
	seat("franchise.02", "owner.two")

	order := make([]string, 32)
	for i := range order {
		order[i] = fmt.Sprintf("franchise.%02d", i+1)
	}
	f.act(t, commissioner.WaiverOrderSet, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Order: order}}, "creator")

	window1 := f.act(t, commissioner.RosterCut, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Player: "0004", Franchise: "franchise.01"}}, "owner.one")
	departingClaim := f.act(t, commissioner.WaiverClaim, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window1, Franchise: "franchise.02"}}, "owner.two")
	seat("franchise.02", "owner.two.next")
	newClaim := f.act(t, commissioner.WaiverClaim, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window1, Franchise: "franchise.02"}}, "owner.two.next")

	f.now = f.now.Add(7 * 24 * time.Hour)
	f.act(t, commissioner.WaiverProcess, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window1}}, "creator")

	frame1, err := commissioner.NewFrame(rolloverLeague, f.b.records, f.now, f.facts, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	var w1Results []commissioner.WaiverClaimResult
	for _, w := range frame1.Book.Windows {
		if w.ID == window1 {
			w1Results = w.Results
			if w.Winner != "franchise.02" {
				t.Fatalf("window1 winner = %q, want franchise.02", w.Winner)
			}
		}
	}
	if len(w1Results) != 2 || w1Results[0].ID != departingClaim || w1Results[0].Refusal == "" ||
		w1Results[1].ID != newClaim || w1Results[1].Refusal != "" {
		t.Fatalf("unexpected window1 claim results: %+v", w1Results)
	}

	// A departing owner's unreplaced claim does not award after seat replacement when the new owner did not claim.
	window2 := f.act(t, commissioner.RosterCut, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Player: "0005", Franchise: "franchise.01"}}, "owner.one")
	f.act(t, commissioner.WaiverClaim, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window2, Franchise: "franchise.02"}}, "owner.two.next")
	seat("franchise.02", "owner.two.third")
	f.now = f.now.Add(7 * 24 * time.Hour)
	f.act(t, commissioner.WaiverProcess, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window2}}, "creator")

	frame2, err := commissioner.NewFrame(rolloverLeague, f.b.records, f.now, f.facts, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range frame2.Book.Windows {
		if w.ID == window2 && w.Winner != "" {
			t.Fatalf("departing owner claim awarded after seat replacement: winner=%q", w.Winner)
		}
	}
}

func TestWaiverOverrideAfterLaterSeatChange(t *testing.T) {
	f := newMarketFixture(t)
	f.b.records[1].Command.Args.Native.Players = append(f.b.records[1].Command.Args.Native.Players,
		commissioner.NativePlayer{ID: "0004", Name: "Cut One", Franchise: "franchise.01", Status: domain.RosterActive, Salary: 300, ExpirationYear: 2027})
	f.facts["0004"] = nativecheck.PlayerFacts{Name: "Cut One"}
	f.setup = true
	seat := func(franchise, owner string) {
		f.b.add(commissioner.RawCommand{League: rolloverLeague, Command: "commish.seat.replace",
			Args:    commissioner.RawArgs{People: &commissioner.RawPeople{Franchise: franchise, Principal: owner}},
			Request: "seat." + franchise + "." + owner, Reason: "Seat owner", Effective: "now", Visibility: "league"}, f.now)
	}
	seat("franchise.01", "owner.one")
	seat("franchise.02", "owner.two")
	seat("franchise.03", "owner.three")
	order := make([]string, 32)
	for i := range order {
		order[i] = fmt.Sprintf("franchise.%02d", i+1)
	}
	f.act(t, commissioner.WaiverOrderSet, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Order: order}}, "creator")
	window := f.act(t, commissioner.RosterCut, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Player: "0004", Franchise: "franchise.01"}}, "owner.one")
	claim2 := f.act(t, commissioner.WaiverClaim, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window, Franchise: "franchise.02"}}, "owner.two")
	claim3 := f.act(t, commissioner.WaiverClaim, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window, Franchise: "franchise.03"}}, "owner.three")
	f.now = f.now.Add(7 * 24 * time.Hour)
	f.act(t, commissioner.WaiverProcess, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window}}, "creator")
	f.now = f.now.Add(30 * 24 * time.Hour)
	seat("franchise.03", "owner.three.next")
	raw := commissioner.RawCommand{League: rolloverLeague, Command: commissioner.WaiverOverride,
		Args:    commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Claim: claim3, Franchise: "franchise.03"}},
		Request: "override", Reason: "Correct award", Effective: "now", Visibility: "league"}
	if err := PrepareWaiverAppend(&raw, "creator", f.b.records, f.now, f.facts, time.UTC); err != nil {
		t.Fatalf("correction refused after a later seat change: %v", err)
	}
	f.b.add(raw, f.now)
	f.now = f.now.Add(15 * 24 * time.Hour)
	seat("franchise.02", "owner.two.next")
	raw2 := commissioner.RawCommand{League: rolloverLeague, Command: commissioner.WaiverOverride,
		Args:    commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Claim: claim2, Franchise: "franchise.02"}},
		Request: "override.back", Reason: "Correct award back", Effective: "now", Visibility: "league"}
	if err := PrepareWaiverAppend(&raw2, "creator", f.b.records, f.now, f.facts, time.UTC); err != nil {
		t.Fatalf("second correction back to franchise.02 refused after seat change: %v", err)
	}
}

func TestWaiverOverrideRefusesClaimVoidedAtProcess(t *testing.T) {
	f := newMarketFixture(t)
	f.b.records[1].Command.Args.Native.Players = append(f.b.records[1].Command.Args.Native.Players,
		commissioner.NativePlayer{ID: "0004", Name: "Cut One", Franchise: "franchise.01", Status: domain.RosterActive, Salary: 300, ExpirationYear: 2027})
	f.facts["0004"] = nativecheck.PlayerFacts{Name: "Cut One"}
	f.setup = true
	seat := func(franchise, owner string) {
		f.b.add(commissioner.RawCommand{League: rolloverLeague, Command: "commish.seat.replace",
			Args:    commissioner.RawArgs{People: &commissioner.RawPeople{Franchise: franchise, Principal: owner}},
			Request: "seat." + franchise + "." + owner, Reason: "Seat owner", Effective: "now", Visibility: "league"}, f.now)
	}
	seat("franchise.01", "owner.one")
	seat("franchise.02", "owner.two")
	seat("franchise.03", "owner.three")
	order := make([]string, 32)
	for i := range order {
		order[i] = fmt.Sprintf("franchise.%02d", i+1)
	}
	f.act(t, commissioner.WaiverOrderSet, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Order: order}}, "creator")
	window := f.act(t, commissioner.RosterCut, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Player: "0004", Franchise: "franchise.01"}}, "owner.one")
	claim2 := f.act(t, commissioner.WaiverClaim, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window, Franchise: "franchise.02"}}, "owner.two")
	f.act(t, commissioner.WaiverClaim, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window, Franchise: "franchise.03"}}, "owner.three")
	seat("franchise.02", "owner.two.next")
	f.now = f.now.Add(7 * 24 * time.Hour)
	f.act(t, commissioner.WaiverProcess, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window}}, "creator")
	raw := commissioner.RawCommand{League: rolloverLeague, Command: commissioner.WaiverOverride,
		Args:    commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Claim: claim2, Franchise: "franchise.02"}},
		Request: "override.voided", Reason: "Attempt voided claim", Effective: "now", Visibility: "league"}
	err := PrepareWaiverAppend(&raw, "creator", f.b.records, f.now, f.facts, time.UTC)
	if err == nil || !strings.Contains(err.Error(), "the corrected winner must have a legal recorded claim") {
		t.Fatalf("expected voided claim refusal, got: %v", err)
	}
}

func TestWaiverClaimJudgedAtCloseNotProcessing(t *testing.T) {
	t.Run("seat replaced after close before processing", func(t *testing.T) {
		f := newMarketFixture(t)
		f.b.records[1].Command.Args.Native.Players = append(f.b.records[1].Command.Args.Native.Players,
			commissioner.NativePlayer{ID: "0004", Name: "Cut One", Franchise: "franchise.01", Status: domain.RosterActive, Salary: 300, ExpirationYear: 2027})
		f.facts["0004"] = nativecheck.PlayerFacts{Name: "Cut One"}
		f.setup = true
		seat := func(franchise, owner string) {
			f.b.add(commissioner.RawCommand{League: rolloverLeague, Command: "commish.seat.replace",
				Args:    commissioner.RawArgs{People: &commissioner.RawPeople{Franchise: franchise, Principal: owner}},
				Request: "seat." + franchise + "." + owner, Reason: "Seat owner", Effective: "now", Visibility: "league"}, f.now)
		}
		seat("franchise.01", "owner.one")
		seat("franchise.02", "owner.two")
		order := make([]string, 32)
		for i := range order {
			order[i] = fmt.Sprintf("franchise.%02d", i+1)
		}
		f.act(t, commissioner.WaiverOrderSet, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Order: order}}, "creator")
		window := f.act(t, commissioner.RosterCut, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Player: "0004", Franchise: "franchise.01"}}, "owner.one")
		claim2 := f.act(t, commissioner.WaiverClaim, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window, Franchise: "franchise.02"}}, "owner.two")
		f.now = f.now.Add(7 * 24 * time.Hour)
		seat("franchise.02", "owner.two.next")
		f.now = f.now.Add(24 * time.Hour)
		f.act(t, commissioner.WaiverProcess, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window}}, "creator")

		frame, err := commissioner.NewFrame(rolloverLeague, f.b.records, f.now, f.facts, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range frame.Book.Windows {
			if w.ID != window {
				continue
			}
			if w.Winner != "franchise.02" {
				t.Fatalf("claim valid at close lost after post-close seat change: winner=%q results=%+v", w.Winner, w.Results)
			}
			if len(w.Results) != 1 || w.Results[0].ID != claim2 || w.Results[0].Refusal != "" {
				t.Fatalf("unexpected claim results after post-close seat change: %+v", w.Results)
			}
		}
	})

	t.Run("seat removed before close voids claim", func(t *testing.T) {
		f := newMarketFixture(t)
		f.b.records[1].Command.Args.Native.Players = append(f.b.records[1].Command.Args.Native.Players,
			commissioner.NativePlayer{ID: "0005", Name: "Cut Two", Franchise: "franchise.01", Status: domain.RosterActive, Salary: 300, ExpirationYear: 2027})
		f.facts["0005"] = nativecheck.PlayerFacts{Name: "Cut Two"}
		f.setup = true
		seat := func(franchise, owner string) {
			f.b.add(commissioner.RawCommand{League: rolloverLeague, Command: "commish.seat.replace",
				Args:    commissioner.RawArgs{People: &commissioner.RawPeople{Franchise: franchise, Principal: owner}},
				Request: "seat." + franchise + "." + owner, Reason: "Seat owner", Effective: "now", Visibility: "league"}, f.now)
		}
		seat("franchise.01", "owner.one")
		seat("franchise.02", "owner.two")
		order := make([]string, 32)
		for i := range order {
			order[i] = fmt.Sprintf("franchise.%02d", i+1)
		}
		f.act(t, commissioner.WaiverOrderSet, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Order: order}}, "creator")
		window := f.act(t, commissioner.RosterCut, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Player: "0005", Franchise: "franchise.01"}}, "owner.one")
		claim2 := f.act(t, commissioner.WaiverClaim, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window, Franchise: "franchise.02"}}, "owner.two")
		f.now = f.now.Add(time.Hour)
		f.b.add(commissioner.RawCommand{League: rolloverLeague, Command: "commish.seat.remove",
			Args:    commissioner.RawArgs{People: &commissioner.RawPeople{Franchise: "franchise.02"}},
			Request: "remove.franchise.02", Reason: "Remove owner", Effective: "now", Visibility: "league"}, f.now)
		f.now = f.now.Add(7 * 24 * time.Hour)
		f.act(t, commissioner.WaiverProcess, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window}}, "creator")

		frame, err := commissioner.NewFrame(rolloverLeague, f.b.records, f.now, f.facts, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range frame.Book.Windows {
			if w.ID != window {
				continue
			}
			if w.Winner != "" {
				t.Fatalf("claim awarded after seat removed before close: winner=%q results=%+v", w.Winner, w.Results)
			}
			const want = "the owner who placed this claim no longer holds the franchise seat"
			if len(w.Results) != 1 || w.Results[0].ID != claim2 || w.Results[0].Refusal != want {
				t.Fatalf("unexpected claim results after seat removal before close: %+v (want refusal %q)", w.Results, want)
			}
		}
	})
}

func TestWaiverClaimVacantAndCaretakerSeats(t *testing.T) {
	newCase := func(t *testing.T, playerID string) (*marketFixture, func(string, string), func(string, string)) {
		t.Helper()
		f := newMarketFixture(t)
		f.b.records[1].Command.Args.Native.Players = append(f.b.records[1].Command.Args.Native.Players,
			commissioner.NativePlayer{ID: playerID, Name: "Cut " + playerID, Franchise: "franchise.01", Status: domain.RosterActive, Salary: 300, ExpirationYear: 2027})
		f.facts[playerID] = nativecheck.PlayerFacts{Name: "Cut " + playerID}
		f.setup = true
		seat := func(franchise, owner string) {
			f.b.add(commissioner.RawCommand{League: rolloverLeague, Command: "commish.seat.replace",
				Args:    commissioner.RawArgs{People: &commissioner.RawPeople{Franchise: franchise, Principal: owner}},
				Request: "seat." + franchise + "." + owner, Reason: "Seat owner", Effective: "now", Visibility: "league"}, f.now)
		}
		caretaker := func(franchise, principal string) {
			f.b.add(commissioner.RawCommand{League: rolloverLeague, Command: commissioner.CaretakerSeat,
				Args:    commissioner.RawArgs{People: &commissioner.RawPeople{Franchise: franchise, Principal: principal}},
				Request: "caretaker." + franchise + "." + principal, Reason: "Seat caretaker", Effective: "now", Visibility: "league"}, f.now)
		}
		seat("franchise.01", "owner.one")
		order := make([]string, 32)
		for i := range order {
			order[i] = fmt.Sprintf("franchise.%02d", i+1)
		}
		f.act(t, commissioner.WaiverOrderSet, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Order: order}}, "creator")
		return f, seat, caretaker
	}
	const refusedMsg = "the owner who placed this claim no longer holds the franchise seat"

	t.Run("unseated claimant for vacant franchise refused at close", func(t *testing.T) {
		f, _, _ := newCase(t, "0004")
		window := f.act(t, commissioner.RosterCut, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Player: "0004", Franchise: "franchise.01"}}, "owner.one")
		claim := f.act(t, commissioner.WaiverClaim, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window, Franchise: "franchise.02"}}, "stranger")
		f.now = f.now.Add(7 * 24 * time.Hour)
		f.act(t, commissioner.WaiverProcess, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window}}, "creator")

		frame, err := commissioner.NewFrame(rolloverLeague, f.b.records, f.now, f.facts, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range frame.Book.Windows {
			if w.ID != window {
				continue
			}
			if w.Winner != "" {
				t.Fatalf("unseated claim on vacant franchise won: winner=%q results=%+v", w.Winner, w.Results)
			}
			if len(w.Results) != 1 || w.Results[0].ID != claim || w.Results[0].Refusal != refusedMsg {
				t.Fatalf("unexpected results: %+v (want refusal %q)", w.Results, refusedMsg)
			}
		}
	})

	t.Run("commissioner caretaker claim wins while caretaking at close", func(t *testing.T) {
		f, _, caretaker := newCase(t, "0005")
		caretaker("franchise.02", "creator")
		window := f.act(t, commissioner.RosterCut, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Player: "0005", Franchise: "franchise.01"}}, "owner.one")
		claim := f.act(t, commissioner.WaiverClaim, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window, Franchise: "franchise.02"}}, "creator")
		f.now = f.now.Add(7 * 24 * time.Hour)
		f.act(t, commissioner.WaiverProcess, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window}}, "creator")

		frame, err := commissioner.NewFrame(rolloverLeague, f.b.records, f.now, f.facts, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range frame.Book.Windows {
			if w.ID != window {
				continue
			}
			if w.Winner != "franchise.02" {
				t.Fatalf("caretaker claim did not win: winner=%q results=%+v", w.Winner, w.Results)
			}
			if len(w.Results) != 1 || w.Results[0].ID != claim || w.Results[0].Refusal != "" {
				t.Fatalf("unexpected results: %+v", w.Results)
			}
		}
	})

	t.Run("commissioner caretaker claim void if owner seated before close", func(t *testing.T) {
		f, seat, caretaker := newCase(t, "0006")
		caretaker("franchise.02", "creator")
		window := f.act(t, commissioner.RosterCut, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Player: "0006", Franchise: "franchise.01"}}, "owner.one")
		claim := f.act(t, commissioner.WaiverClaim, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window, Franchise: "franchise.02"}}, "creator")
		f.now = f.now.Add(time.Hour)
		seat("franchise.02", "owner.two")
		f.now = f.now.Add(7 * 24 * time.Hour)
		f.act(t, commissioner.WaiverProcess, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window}}, "creator")

		frame, err := commissioner.NewFrame(rolloverLeague, f.b.records, f.now, f.facts, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range frame.Book.Windows {
			if w.ID != window {
				continue
			}
			if w.Winner != "" {
				t.Fatalf("caretaker claim won after owner seated before close: winner=%q results=%+v", w.Winner, w.Results)
			}
			if len(w.Results) != 1 || w.Results[0].ID != claim || w.Results[0].Refusal != refusedMsg {
				t.Fatalf("unexpected results: %+v (want refusal %q)", w.Results, refusedMsg)
			}
		}
	})
}

// marketBodiesLedger plays every market command once, checking each appended body against its golden.
func marketBodiesLedger(t *testing.T) *marketFixture {
	t.Helper()
	f := newMarketFixture(t)
	for _, pair := range [][2]string{{"franchise.01", "owner.one"}, {"franchise.02", "owner.two"}, {"franchise.03", "owner.three"}} {
		f.b.add(commissioner.RawCommand{League: rolloverLeague, Command: "commish.seat.replace",
			Args:    commissioner.RawArgs{People: &commissioner.RawPeople{Franchise: pair[0], Principal: pair[1]}},
			Request: "seat." + pair[0] + "." + pair[1], Reason: "Seat owner", Effective: "now", Visibility: "league"}, seasonMoment(5))
	}
	order := make([]string, 32)
	for i := range order {
		order[i] = fmt.Sprintf("franchise.%02d", 32-i)
	}
	f.act(t, commissioner.WaiverOrderSet, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Order: order}}, "creator")
	bid := f.act(t, commissioner.BidPlace, commissioner.RawArgs{Bid: &commissioner.RawBidArgs{Player: "5001", Franchise: "franchise.01", Salary: 500000000, Years: 2}}, "owner.one")
	raised := f.act(t, commissioner.BidRaise, commissioner.RawArgs{Bid: &commissioner.RawBidArgs{Bid: bid, Franchise: "franchise.01", Salary: 600000000, Years: 2}}, "owner.one")
	f.setup = true
	f.act(t, commissioner.BidPlace, commissioner.RawArgs{Bid: &commissioner.RawBidArgs{Player: "5001", Franchise: "franchise.02", Salary: 700000000, Years: 2}}, "owner.two")
	f.setup = false
	f.act(t, commissioner.BidsProcess, commissioner.RawArgs{Bid: &commissioner.RawBidArgs{Player: "5001"}}, "creator")
	f.act(t, commissioner.BidsOverride, commissioner.RawArgs{Bid: &commissioner.RawBidArgs{Bid: raised, Franchise: "franchise.01"}}, "creator")
	f.act(t, commissioner.RosterReserve, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Player: "0002", Franchise: "franchise.02", Bucket: "active"}}, "owner.two")
	window := f.act(t, commissioner.RosterCut, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Player: "0003", Franchise: "franchise.02"}}, "owner.two")
	claim := f.act(t, commissioner.WaiverClaim, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window, Franchise: "franchise.01"}}, "owner.one")
	f.setup = true
	f.act(t, commissioner.WaiverClaim, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window, Franchise: "franchise.03"}}, "owner.three")
	f.setup = false
	f.now = f.now.Add(7 * 24 * time.Hour)
	f.act(t, commissioner.WaiverProcess, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Window: window}}, "creator")
	f.act(t, commissioner.WaiverOverride, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{Claim: claim, Franchise: "franchise.01"}}, "creator")
	f.act(t, commissioner.WaiverOrderAuto, commissioner.RawArgs{Waiver: &commissioner.RawWaiverArgs{}}, "creator")
	for _, who := range []string{"dot.a", "dot.b", "dot.c", "dot.d"} {
		f.b.add(commissioner.RawCommand{League: rolloverLeague, Command: roleGrant, Args: commissioner.RawArgs{People: &commissioner.RawPeople{Principal: who, Role: governance.DOT}}, Effective: "now", Visibility: "private"}, seasonMoment(5))
	}
	offer := f.act(t, commissioner.TradeOffer, commissioner.RawArgs{Trade: &commissioner.RawTradeArgs{Franchise: "franchise.02", Parties: []string{"franchise.02", "franchise.01"}, Assets: []commissioner.TradeAsset{{From: "franchise.02", To: "franchise.01", Season: 2028, Round: 1, Original: "franchise.01"}}}}, "owner.two")
	f.act(t, commissioner.TradeAccept, commissioner.RawArgs{Trade: &commissioner.RawTradeArgs{ID: offer, Franchise: "franchise.01"}}, "owner.one")
	f.act(t, commissioner.TradeReview, commissioner.RawArgs{Trade: &commissioner.RawTradeArgs{ID: offer, Decision: "veto"}}, "dot.a")
	f.setup = true
	f.act(t, commissioner.TradeReview, commissioner.RawArgs{Trade: &commissioner.RawTradeArgs{ID: offer, Decision: "veto"}}, "dot.b")
	f.act(t, commissioner.TradeReview, commissioner.RawArgs{Trade: &commissioner.RawTradeArgs{ID: offer, Decision: "veto"}}, "dot.c")
	f.setup = false
	f.act(t, commissioner.TradeOverride, commissioner.RawArgs{Trade: &commissioner.RawTradeArgs{ID: offer, Decision: "approve"}}, "creator")
	return f
}
