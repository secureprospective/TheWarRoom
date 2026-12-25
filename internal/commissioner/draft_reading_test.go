package commissioner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

func testDraftLeague(t *testing.T, league string, teams, season int, baseAt time.Time) []Record {
	t.Helper()
	create, err := RawCommand{
		League:  league,
		Command: Create,
		Args: RawArgs{
			Name:           "Draft Test League",
			Preset:         PresetDefault32,
			Source:         SourceNative,
			Season:         season,
			FranchiseCount: teams,
		},
		Request:    "create",
		Effective:  "now",
		Visibility: "league",
	}.Prepared()
	if err != nil {
		t.Fatal(err)
	}
	records := benchAddRecord(nil, create, "creator", "commissioner", baseAt)
	for _, f := range benchFranchises(teams) {
		records = benchAddRecord(records, RawCommand{
			League:     league,
			Command:    "commish.seat.replace",
			Args:       RawArgs{People: &RawPeople{Franchise: f, Principal: "owner." + f}},
			Request:    "seat." + f,
			Effective:  "now",
			Visibility: "league",
		}, "creator", "commissioner", baseAt)
	}
	return records
}

func testSeedLeague(t *testing.T, records []Record, league string, at time.Time) []Record {
	t.Helper()
	seed, err := NativeStart(league, records, at)
	if err != nil {
		t.Fatal(err)
	}
	return benchAddRecord(records, RawCommand{
		League:     league,
		Command:    NativeSeed,
		Args:       RawArgs{Native: &seed},
		Request:    fmt.Sprintf("seed.%d", len(records)+1),
		Effective:  "now",
		Visibility: "league",
	}, "creator", "commissioner", at)
}

func mustDraftJSON(t *testing.T, d NativeDraft) []byte {
	t.Helper()
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatalf("marshal draft: %v", err)
	}
	return b
}

func testAppendChecked(t *testing.T, records []Record, raw RawCommand, facts nativecheck.Facts,
	principal, role string, at time.Time) []Record {
	t.Helper()
	if err := PrepareDraftAppend(&raw, records, at, facts, NoDraftStandings{}); err != nil {
		t.Fatalf("prepare %s: %v", raw.Command, err)
	}
	if err := CheckDraftAppend(raw, records, at, NoDraftStandings{}); err != nil {
		t.Fatalf("check %s: %v", raw.Command, err)
	}
	return benchAddRecord(records, raw, principal, role, at)
}

func testOtherTeam(order []string, avoid ...string) string {
	for _, f := range order {
		skip := false
		for _, a := range avoid {
			if f == a {
				skip = true
				break
			}
		}
		if !skip {
			return f
		}
	}
	return order[0]
}

func testRunAuctionSale(t *testing.T, records []Record, league string, season int, player string,
	now time.Time) ([]Record, time.Time) {
	t.Helper()
	key := DraftKey{Season: season, Startup: true}
	r, ok, err := ReadAuction(records, key, now)
	if err != nil || !ok {
		t.Fatalf("ReadAuction: ok=%v err=%v", ok, err)
	}
	nom := r.Auction.Nominator
	records = testAppendChecked(t, records, RawCommand{
		League:  league,
		Command: DraftNominate,
		Args: RawArgs{Draft: &RawDraftArgs{
			Season:  season,
			Startup: true,
			Act:     &RawDraftAct{Franchise: nom, Player: player, Amount: int64(r.Setup.MinimumSalary)},
		}},
		Request:    fmt.Sprintf("nom.%d", len(records)+1),
		Effective:  "now",
		Visibility: "league",
	}, nil, "owner."+nom, "owner", now)
	now = now.Add(r.Setup.BidClock + time.Second)
	sale, due, err := DueAuctionSale(records, key, now)
	if err != nil || !due {
		t.Fatalf("DueAuctionSale: due=%v err=%v", due, err)
	}
	sale.Request = fmt.Sprintf("sale.%d", len(records)+1)
	sale.Expected = int64(len(records))
	records = testAppendChecked(t, records, sale, nil, DraftAutoPickPrincipal, "automatic", now)
	return records, now.Add(time.Second)
}

func TestNativeDraftReadingRookieMidAndClosed(t *testing.T) {
	const league = "native.test.rookie"
	const teams = 4
	baseAt := time.Date(2026, time.September, 1, 12, 0, 0, 0, time.UTC)
	records := testDraftLeague(t, league, teams, 2026, baseAt)
	setupAt := baseAt.Add(time.Hour)
	franchises := benchFranchises(teams)
	seed, err := NativeStart(league, records, setupAt)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range franchises {
		seed.Picks = append(seed.Picks, NativePick{
			Season:   2027,
			Round:    1,
			Original: f,
			Owner:    f,
		})
	}
	records = benchAddRecord(records, RawCommand{
		League:     league,
		Command:    NativeSeed,
		Args:       RawArgs{Native: &seed},
		Request:    "seed",
		Effective:  "now",
		Visibility: "league",
	}, "creator", "commissioner", setupAt)

	records = benchSetRule(records, league, "draft.rounds", `1`, setupAt)
	records = benchSetRule(records, league, "draft.clock", `300000000000`, setupAt)
	records = benchAddRecord(records, RawCommand{
		League:     league,
		Command:    DraftOrderSet,
		Args:       RawArgs{Draft: &RawDraftArgs{Season: 2027, Order: franchises}},
		Request:    "order",
		Effective:  "now",
		Visibility: "league",
	}, "creator", "commissioner", setupAt)

	facts := benchFacts(8, 2027, true)
	startAt := time.Date(2027, time.May, 1, 12, 0, 0, 0, time.UTC)
	records = benchAddRecord(records, RawCommand{
		League:     league,
		Command:    DraftStart,
		Args:       RawArgs{Draft: &RawDraftArgs{Season: 2027, At: startAt}},
		Request:    "start",
		Effective:  "now",
		Visibility: "league",
	}, "creator", "commissioner", setupAt)

	pickAt := startAt.Add(time.Minute)
	rawPick1, err := PlanDraftPick(DraftPickInput{
		League:    league,
		Season:    2027,
		Franchise: "franchise.01",
		Player:    "1001",
		Request:   "pick.1",
		Expected:  int64(len(records)),
	}, records, facts, pickAt, time.UTC, NoDraftStandings{})
	if err != nil {
		t.Fatalf("plan pick 1: %v", err)
	}
	records = benchAddRecord(records, rawPick1, "owner.franchise.01", "owner", pickAt)

	// Mid-draft reading via explicit season and via auto-selected season=0 (reuses cached assets).
	midExplicit, err := NativeDraftReading(RawNativeDraftScope{
		League: league, Season: 2027, Franchise: "franchise.02", At: pickAt.Add(time.Minute),
	}, WithReplayCache(records), time.UTC, NoDraftStandings{}, facts)
	if err != nil {
		t.Fatalf("mid explicit: %v", err)
	}
	midAuto, err := NativeDraftReading(RawNativeDraftScope{
		League: league, Season: 0, Franchise: "franchise.02", At: pickAt.Add(time.Minute),
	}, WithReplayCache(records), time.UTC, NoDraftStandings{}, facts)
	if err != nil {
		t.Fatalf("mid auto: %v", err)
	}
	if !bytes.Equal(mustDraftJSON(t, midExplicit), mustDraftJSON(t, midAuto)) {
		t.Fatalf("explicit and auto rookie readings diverged")
	}
	if midExplicit.Auction != nil || midExplicit.Closed != nil || len(midExplicit.Available) != 7 || midExplicit.Next == nil {
		t.Fatalf("unexpected mid-draft state: auction=%v closed=%v avail=%d next=%v",
			midExplicit.Auction, midExplicit.Closed, len(midExplicit.Available), midExplicit.Next)
	}
	if len(midExplicit.Checkpoints) != 2 {
		t.Fatalf("expected 2 checkpoints (pick + start), got %d", len(midExplicit.Checkpoints))
	}

	// Make remaining picks and close the draft.
	now := pickAt
	for i := 2; i <= teams; i++ {
		now = now.Add(time.Minute)
		f := fmt.Sprintf("franchise.%02d", i)
		p := fmt.Sprintf("%04d", 1000+i)
		rawPick, err := PlanDraftPick(DraftPickInput{
			League:    league,
			Season:    2027,
			Franchise: f,
			Player:    p,
			Request:   fmt.Sprintf("pick.%d", i),
			Expected:  int64(len(records)),
		}, records, facts, now, time.UTC, NoDraftStandings{})
		if err != nil {
			t.Fatalf("plan pick %d: %v", i, err)
		}
		records = benchAddRecord(records, rawPick, "owner."+f, "owner", now)
	}
	closeAt := now.Add(time.Minute)
	records = testAppendChecked(t, records, RawCommand{
		League:     league,
		Command:    DraftArchive,
		Args:       RawArgs{Draft: &RawDraftArgs{Season: 2027}},
		Request:    "close",
		Effective:  "now",
		Visibility: "league",
	}, facts, "creator", "commissioner", closeAt)

	closed, err := NativeDraftReading(RawNativeDraftScope{
		League: league, Season: 2027, Franchise: "franchise.01", At: closeAt.Add(time.Minute),
	}, WithReplayCache(records), time.UTC, NoDraftStandings{}, facts)
	if err != nil {
		t.Fatalf("closed: %v", err)
	}
	if closed.Closed == nil || len(closed.Closed.Pool) != 4 || closed.Words != "The rookie draft is closed." {
		t.Fatalf("unexpected closed state: closed=%v words=%q", closed.Closed, closed.Words)
	}
}

func TestNativeDraftReadingStartupSnake(t *testing.T) {
	const league = "native.test.startup.snake"
	const teams = 4
	baseAt := time.Date(2026, time.September, 1, 12, 0, 0, 0, time.UTC)
	records := testDraftLeague(t, league, teams, 2026, baseAt)
	setupAt := baseAt.Add(time.Hour)
	records = benchSetRule(records, league, "draft.startupMethod", `"picks"`, setupAt)
	records = benchSetRule(records, league, "draft.startupRounds", `2`, setupAt)
	records = testSeedLeague(t, records, league, setupAt)

	facts := benchFacts(16, 2026, false)
	openAt := setupAt.Add(time.Hour)
	records = testAppendChecked(t, records, RawCommand{
		League:     league,
		Command:    DraftStartupOpen,
		Args:       RawArgs{Draft: &RawDraftArgs{Season: 2026, Startup: true}},
		Request:    "open",
		Effective:  "now",
		Visibility: "league",
	}, facts, "creator", "commissioner", openAt)

	got, err := NativeDraftReading(RawNativeDraftScope{
		League: league, Season: 2026, Startup: true, Franchise: "franchise.01", At: openAt.Add(time.Minute),
	}, WithReplayCache(records), time.UTC, NoDraftStandings{}, facts)
	if err != nil {
		t.Fatalf("startup snake reading: %v", err)
	}
	if got.Auction != nil || !got.Startup || len(got.Order) != 2 || len(got.Available) != 16 {
		t.Fatalf("unexpected startup snake state: auction=%v startup=%v rounds=%d avail=%d",
			got.Auction, got.Startup, len(got.Order), len(got.Available))
	}
	if len(got.Checkpoints) != 1 {
		t.Fatalf("expected 1 checkpoint (open), got %d", len(got.Checkpoints))
	}
}

func TestNativeDraftReadingStartupPureAuctionPhases(t *testing.T) {
	const league = "native.test.startup.auction"
	const teams = 3
	baseAt := time.Date(2026, time.September, 1, 12, 0, 0, 0, time.UTC)
	records := testDraftLeague(t, league, teams, 2026, baseAt)
	setupAt := baseAt.Add(time.Hour)
	records = benchSetRule(records, league, "draft.startupMethod", `"auction"`, setupAt)
	records = benchSetRule(records, league, "draft.startupRounds", `1`, setupAt)
	records = testSeedLeague(t, records, league, setupAt)

	facts := benchFacts(10, 2026, false)
	openAt := setupAt.Add(time.Hour)
	records = testAppendChecked(t, records, RawCommand{
		League:     league,
		Command:    DraftStartupOpen,
		Args:       RawArgs{Draft: &RawDraftArgs{Season: 2026, Startup: true}},
		Request:    "open",
		Effective:  "now",
		Visibility: "league",
	}, facts, "creator", "commissioner", openAt)

	key := DraftKey{Season: 2026, Startup: true}
	read := func(at time.Time) NativeDraft {
		t.Helper()
		got, err := NativeDraftReading(RawNativeDraftScope{
			League: league, Season: 2026, Startup: true, Franchise: "franchise.01", At: at,
		}, WithReplayCache(records), time.UTC, NoDraftStandings{}, facts)
		if err != nil {
			t.Fatalf("NativeDraftReading at %v: %v", at, err)
		}
		if got.Auction == nil {
			t.Fatalf("expected Auction reading at %v", at)
		}
		return got
	}

	// Nominating phase.
	now := openAt.Add(time.Second)
	nom := read(now)
	if nom.Auction.Phase != "nominating" || len(nom.Checkpoints) != 1 {
		t.Fatalf("nominating: phase=%q checkpoints=%d", nom.Auction.Phase, len(nom.Checkpoints))
	}

	// Bidding phase.
	r, _, err := ReadAuction(records, key, now)
	if err != nil {
		t.Fatal(err)
	}
	nominator := r.Auction.Nominator
	records = testAppendChecked(t, records, RawCommand{
		League:  league,
		Command: DraftNominate,
		Args: RawArgs{Draft: &RawDraftArgs{
			Season:  2026,
			Startup: true,
			Act:     &RawDraftAct{Franchise: nominator, Player: "1001", Amount: int64(r.Setup.MinimumSalary)},
		}},
		Request:    "nom.1",
		Effective:  "now",
		Visibility: "league",
	}, facts, "owner."+nominator, "owner", now)
	bidder := testOtherTeam(r.Setup.Order, nominator)
	now = now.Add(time.Second)
	records = testAppendChecked(t, records, RawCommand{
		League:  league,
		Command: DraftBid,
		Args: RawArgs{Draft: &RawDraftArgs{
			Season:  2026,
			Startup: true,
			Act:     &RawDraftAct{Franchise: bidder, Player: "1001", Amount: int64(r.Setup.MinimumSalary + r.Setup.MinimumRaise)},
		}},
		Request:    "bid.1",
		Effective:  "now",
		Visibility: "league",
	}, facts, "owner."+bidder, "owner", now)
	bidding := read(now)
	if bidding.Auction.Phase != "bidding" || bidding.Auction.Block == nil || bidding.Auction.Block.Player != "1001" {
		t.Fatalf("bidding: phase=%q block=%v", bidding.Auction.Phase, bidding.Auction.Block)
	}
	if len(bidding.Checkpoints) != 1 {
		t.Fatalf("bidding checkpoints must exclude nom/bid, got %d", len(bidding.Checkpoints))
	}

	// Paused phase.
	now = now.Add(time.Second)
	records = testAppendChecked(t, records, RawCommand{
		League:  league,
		Command: DraftTimer,
		Args: RawArgs{Draft: &RawDraftArgs{
			Season:  2026,
			Startup: true,
			Act:     &RawDraftAct{Timer: TimerPause},
		}},
		Request:    "pause.1",
		Effective:  "now",
		Visibility: "league",
	}, facts, "creator", "commissioner", now)
	paused := read(now)
	if paused.Auction.Phase != "paused" || len(paused.Checkpoints) != 1 {
		t.Fatalf("paused: phase=%q checkpoints=%d", paused.Auction.Phase, len(paused.Checkpoints))
	}

	// Resume, record sale #1, then restore to open (keeping pause-free behavior).
	now = now.Add(time.Second)
	records = testAppendChecked(t, records, RawCommand{
		League:  league,
		Command: DraftTimer,
		Args: RawArgs{Draft: &RawDraftArgs{
			Season:  2026,
			Startup: true,
			Act:     &RawDraftAct{Timer: TimerResume},
		}},
		Request:    "resume.1",
		Effective:  "now",
		Visibility: "league",
	}, facts, "creator", "commissioner", now)
	now = now.Add(r.Setup.BidClock + time.Second)
	sale, due, err := DueAuctionSale(records, key, now)
	if err != nil || !due {
		t.Fatalf("DueAuctionSale: due=%v err=%v", due, err)
	}
	sale.Request = "sale.1"
	sale.Expected = int64(len(records))
	records = testAppendChecked(t, records, sale, facts, DraftAutoPickPrincipal, "automatic", now)
	afterSale := read(now)
	if len(afterSale.Auction.Sales) != 1 || len(afterSale.Checkpoints) != 2 {
		t.Fatalf("afterSale: sales=%d checkpoints=%d", len(afterSale.Auction.Sales), len(afterSale.Checkpoints))
	}

	// Restore back to open checkpoint.
	openEntry := afterSale.Checkpoints[len(afterSale.Checkpoints)-1].Entry
	now = now.Add(time.Second)
	records = testAppendChecked(t, records, RawCommand{
		League:  league,
		Command: DraftRevert,
		Args: RawArgs{Draft: &RawDraftArgs{
			Season:  2026,
			Startup: true,
			Act:     &RawDraftAct{To: openEntry},
		}},
		Request:    "revert.1",
		Effective:  "now",
		Visibility: "league",
	}, facts, "creator", "commissioner", now)
	restored := read(now)
	if restored.Auction.Phase != "nominating" || len(restored.Auction.Sales) != 0 || len(restored.Checkpoints) != 1 {
		t.Fatalf("restored: phase=%q sales=%d checkpoints=%d",
			restored.Auction.Phase, len(restored.Auction.Sales), len(restored.Checkpoints))
	}

	// Sell all 3 quota spots -> done phase.
	now = now.Add(time.Second)
	for i := range teams {
		records, now = testRunAuctionSale(t, records, league, 2026, fmt.Sprintf("%04d", 1001+i), now)
	}
	done := read(now)
	if done.Auction.Phase != "done" || len(done.Auction.Sales) != teams || len(done.Checkpoints) != teams+1 {
		t.Fatalf("done: phase=%q sales=%d checkpoints=%d",
			done.Auction.Phase, len(done.Auction.Sales), len(done.Checkpoints))
	}
}

func TestNativeDraftReadingStartupHybridTransition(t *testing.T) {
	const league = "native.test.startup.hybrid"
	const teams = 3
	baseAt := time.Date(2026, time.September, 1, 12, 0, 0, 0, time.UTC)
	records := testDraftLeague(t, league, teams, 2026, baseAt)
	setupAt := baseAt.Add(time.Hour)
	records = benchSetRule(records, league, "draft.startupMethod", `"auction_then_picks"`, setupAt)
	records = benchSetRule(records, league, "draft.startupRounds", `2`, setupAt)
	records = benchSetRule(records, league, "draft.auctionPlayers", `1`, setupAt)
	records = benchSetRule(records, league, "draft.clock", `300000000000`, setupAt)
	records = testSeedLeague(t, records, league, setupAt)

	facts := benchFacts(12, 2026, false)
	openAt := setupAt.Add(time.Hour)
	records = testAppendChecked(t, records, RawCommand{
		League:     league,
		Command:    DraftStartupOpen,
		Args:       RawArgs{Draft: &RawDraftArgs{Season: 2026, Startup: true}},
		Request:    "open",
		Effective:  "now",
		Visibility: "league",
	}, facts, "creator", "commissioner", openAt)

	now := openAt.Add(time.Second)
	for i := range teams {
		records, now = testRunAuctionSale(t, records, league, 2026, fmt.Sprintf("%04d", 1001+i), now)
	}
	picksPhase, err := NativeDraftReading(RawNativeDraftScope{
		League: league, Season: 2026, Startup: true, Franchise: "franchise.01", At: now,
	}, WithReplayCache(records), time.UTC, NoDraftStandings{}, facts)
	if err != nil {
		t.Fatalf("hybrid picks phase: %v", err)
	}
	if picksPhase.Auction == nil || picksPhase.Auction.Phase != "done" {
		t.Fatalf("expected done auction on hybrid picks phase, got %v", picksPhase.Auction)
	}
	if len(picksPhase.Draft.Picks) != teams || len(picksPhase.Order) != 1 {
		t.Fatalf("expected %d picks in 1 remaining round, got picks=%d rounds=%d",
			teams, len(picksPhase.Draft.Picks), len(picksPhase.Order))
	}
	if len(picksPhase.Checkpoints) != teams+1 {
		t.Fatalf("expected %d checkpoints (open + sales), got %d", teams+1, len(picksPhase.Checkpoints))
	}
	if len(picksPhase.Available) != 12-teams {
		t.Fatalf("expected %d available players after auction, got %d", 12-teams, len(picksPhase.Available))
	}
}

func TestReadAuctionWithBasisMatchesReadAuctionAfterRuleChange(t *testing.T) {
	const league = "native.test.auction.rules"
	const teams = 3
	baseAt := time.Date(2026, time.September, 1, 12, 0, 0, 0, time.UTC)
	records := testDraftLeague(t, league, teams, 2026, baseAt)
	setupAt := baseAt.Add(time.Hour)
	records = benchSetRule(records, league, "draft.startupMethod", `"auction"`, setupAt)
	records = benchSetRule(records, league, "draft.startupRounds", `1`, setupAt)
	records = testSeedLeague(t, records, league, setupAt)

	facts := benchFacts(8, 2026, false)
	openAt := setupAt.Add(time.Hour)
	records = testAppendChecked(t, records, RawCommand{
		League:     league,
		Command:    DraftStartupOpen,
		Args:       RawArgs{Draft: &RawDraftArgs{Season: 2026, Startup: true}},
		Request:    "open",
		Effective:  "now",
		Visibility: "league",
	}, facts, "creator", "commissioner", openAt)

	// Change draft clock and cap quantum after the startup auction has opened.
	afterOpen := openAt.Add(time.Minute)
	records = benchSetRule(records, league, "draft.clock", `600000000000`, afterOpen)
	records = benchSetRule(records, league, "cap.quantum", `500`, afterOpen)

	key := DraftKey{Season: 2026, Startup: true}
	at := afterOpen.Add(time.Minute)
	through := RecordsThrough(records, at)
	want, wantOK, err := ReadAuction(through, key, at)
	if err != nil || !wantOK {
		t.Fatalf("ReadAuction: ok=%v err=%v", wantOK, err)
	}
	basis, ready, err := startupBasis(through, key, at)
	if err != nil || !ready {
		t.Fatalf("startupBasis: ready=%v err=%v", ready, err)
	}
	got, gotOK, err := readAuctionWithBasis(through, basis, at)
	if err != nil || !gotOK {
		t.Fatalf("readAuctionWithBasis: ok=%v err=%v", gotOK, err)
	}
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(wantJSON, gotJSON) {
		t.Fatalf("readAuctionWithBasis diverged from ReadAuction after post-open rule change:\nwant=%s\ngot=%s",
			wantJSON, gotJSON)
	}
}
