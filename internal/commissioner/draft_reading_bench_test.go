package commissioner

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/domain"
	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

func benchAddRecord(records []Record, raw RawCommand, principal, role string, at time.Time) []Record {
	rev := int64(len(records) + 1)
	entry := raw.Request
	if entry == "" {
		entry = fmt.Sprintf("e.%d", rev)
	}
	return append(records, Record{
		Command:   raw,
		Principal: principal,
		Role:      role,
		Receipt: Receipt{
			Entry:      entry,
			League:     raw.League,
			Revision:   rev,
			RecordedAt: at,
		},
	})
}

func benchSetRule(records []Record, league, field, value string, at time.Time) []Record {
	return benchAddRecord(records, RawCommand{
		League:     league,
		Command:    RulesSet,
		Args:       RawArgs{Field: field, Value: json.RawMessage(value)},
		Request:    fmt.Sprintf("rule.%d", len(records)+1),
		Effective:  "now",
		Visibility: "league",
	}, "creator", "commissioner", at)
}

func benchPosition(i int) leaguerules.Position {
	switch i % 5 {
	case 0:
		return leaguerules.QB
	case 1:
		return leaguerules.RB
	case 2:
		return leaguerules.WR
	case 3:
		return leaguerules.TE
	default:
		return leaguerules.LB
	}
}

func benchFacts(count, draftYear int, rookie bool) nativecheck.Facts {
	facts := make(nativecheck.Facts, count)
	for i := range count {
		id := fmt.Sprintf("%04d", 1001+i)
		f := nativecheck.PlayerFacts{
			Name:     fmt.Sprintf("Player %03d", i+1),
			Position: benchPosition(i),
		}
		if rookie {
			f.DraftYearHeld = true
			f.DraftYear = draftYear
		}
		facts[id] = f
	}
	return facts
}

func benchFranchises(n int) []string {
	out := make([]string, n)
	for i := range n {
		out[i] = fmt.Sprintf("franchise.%02d", i+1)
	}
	return out
}

func benchCreateLeague(b *testing.B, league string, teams int, baseAt time.Time) []Record {
	b.Helper()
	create, err := RawCommand{
		League:  league,
		Command: Create,
		Args: RawArgs{
			Name:           "Bench League",
			Preset:         PresetDefault32,
			Source:         SourceNative,
			Season:         2026,
			FranchiseCount: teams,
		},
		Request:    "create",
		Effective:  "now",
		Visibility: "league",
	}.Prepared()
	if err != nil {
		b.Fatal(err)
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

func benchRookieFixture(b *testing.B) ([]Record, nativecheck.Facts, time.Time, string) {
	b.Helper()
	const league = "native.bench.rookie"
	const teams = 32
	const season = 2027
	baseAt := time.Date(2026, time.September, 1, 12, 0, 0, 0, time.UTC)
	records := benchCreateLeague(b, league, teams, baseAt)
	franchises := benchFranchises(teams)

	setupAt := baseAt.Add(time.Hour)
	records = benchSetRule(records, league, "draft.rounds", "3", setupAt)
	records = benchSetRule(records, league, "draft.clock", "10000000000", setupAt)

	seed, err := NativeStart(league, records, setupAt)
	if err != nil {
		b.Fatal(err)
	}
	seed.Picks = make([]NativePick, 0, teams*3)
	for round := 1; round <= 3; round++ {
		for _, f := range franchises {
			seed.Picks = append(seed.Picks, NativePick{
				Season:   season,
				Round:    round,
				Original: f,
				Owner:    f,
			})
		}
	}
	records = benchAddRecord(records, RawCommand{
		League:     league,
		Command:    NativeSeed,
		Args:       RawArgs{Native: &seed},
		Request:    "seed",
		Effective:  "now",
		Visibility: "league",
	}, "creator", "commissioner", setupAt)

	records = benchAddRecord(records, RawCommand{
		League:     league,
		Command:    DraftOrderSet,
		Args:       RawArgs{Draft: &RawDraftArgs{Season: season, Order: franchises}},
		Request:    "order",
		Effective:  "now",
		Visibility: "league",
	}, "creator", "commissioner", setupAt)

	startAt := setupAt.Add(time.Hour)
	records = benchAddRecord(records, RawCommand{
		League:     league,
		Command:    DraftStart,
		Args:       RawArgs{Draft: &RawDraftArgs{Season: season, At: startAt}},
		Request:    "start",
		Effective:  "now",
		Visibility: "league",
	}, "creator", "commissioner", setupAt)

	facts := benchFacts(250, season, true)
	now := startAt.Add(time.Second)
	for i := range 48 {
		owner := franchises[i%teams]
		player := fmt.Sprintf("%04d", 1001+i)
		raw, err := PlanDraftPick(DraftPickInput{
			League:    league,
			Season:    season,
			Franchise: owner,
			Player:    player,
			Request:   fmt.Sprintf("pick.%02d", i+1),
			Expected:  int64(len(records)),
		}, records, facts, now, time.UTC, NoDraftStandings{})
		if err != nil {
			b.Fatalf("pick %d (%s -> %s): %v", i+1, owner, player, err)
		}
		records = benchAddRecord(records, raw, "owner."+owner, "owner", now)
		now = now.Add(time.Second)
	}
	return WithReplayCache(records), facts, now, league
}

func benchStartupAuctionFixture(b *testing.B) ([]Record, nativecheck.Facts, time.Time, string) {
	b.Helper()
	const league = "native.bench.auction"
	const teams = 32
	const season = 2026
	baseAt := time.Date(2026, time.September, 1, 12, 0, 0, 0, time.UTC)
	records := benchCreateLeague(b, league, teams, baseAt)

	setupAt := baseAt.Add(time.Hour)
	records = benchSetRule(records, league, "draft.startupMethod", `"auction"`, setupAt)
	seed, err := NativeStart(league, records, setupAt)
	if err != nil {
		b.Fatal(err)
	}
	records = benchAddRecord(records, RawCommand{
		League:     league,
		Command:    NativeSeed,
		Args:       RawArgs{Native: &seed},
		Request:    "seed",
		Effective:  "now",
		Visibility: "league",
	}, "creator", "commissioner", setupAt)

	facts := benchFacts(500, season, false)
	openAt := setupAt.Add(time.Hour)
	openRaw := RawCommand{
		League:     league,
		Command:    DraftStartupOpen,
		Args:       RawArgs{Draft: &RawDraftArgs{Season: season, Startup: true}},
		Request:    "open",
		Effective:  "now",
		Visibility: "league",
	}
	if err := PrepareDraftAppend(&openRaw, records, openAt, facts, NoDraftStandings{}); err != nil {
		b.Fatal(err)
	}
	if err := CheckDraftAppend(openRaw, records, openAt, NoDraftStandings{}); err != nil {
		b.Fatal(err)
	}
	records = benchAddRecord(records, openRaw, "creator", "commissioner", openAt)

	key := DraftKey{Season: season, Startup: true}
	now := openAt.Add(time.Second)
	nextPlayer := 0
	otherTeam := func(order []string, team string) string {
		for _, f := range order {
			if f != team {
				return f
			}
		}
		return team
	}
	appendAuction := func(cmd, franchise, player string, amount domain.Money, principal, role string) {
		raw := RawCommand{
			League:  league,
			Command: cmd,
			Args: RawArgs{Draft: &RawDraftArgs{
				Season:  season,
				Startup: true,
				Act:     &RawDraftAct{Franchise: franchise, Player: player, Amount: int64(amount)},
			}},
			Request:    fmt.Sprintf("auc.%d", len(records)+1),
			Effective:  "now",
			Visibility: "league",
		}
		if err := CheckDraftAppend(raw, records, now, NoDraftStandings{}); err != nil {
			b.Fatalf("%s (%s, %s, %d): %v", cmd, franchise, player, amount, err)
		}
		records = benchAddRecord(records, raw, principal, role, now)
	}

	// 12 completed sales (each: nominate + 2 bids + sale = 48 records) plus 1 active lot with 3 bids.
	for range 12 {
		r, ok, err := ReadAuction(records, key, now)
		if err != nil || !ok {
			b.Fatalf("ReadAuction: ok=%v err=%v", ok, err)
		}
		nom := r.Auction.Nominator
		b1 := otherTeam(r.Setup.Order, nom)
		b2 := otherTeam(r.Setup.Order, b1)
		if b2 == nom {
			b2 = r.Setup.Order[2]
		}
		player := fmt.Sprintf("%04d", 1001+nextPlayer)
		nextPlayer++
		minSal := r.Setup.MinimumSalary
		raise := r.Setup.MinimumRaise

		appendAuction(DraftNominate, nom, player, minSal, "owner."+nom, "owner")
		now = now.Add(2 * time.Second)
		appendAuction(DraftBid, b1, player, minSal+raise, "owner."+b1, "owner")
		now = now.Add(2 * time.Second)
		appendAuction(DraftBid, b2, player, minSal+2*raise, "owner."+b2, "owner")
		now = now.Add(r.Setup.BidClock + time.Second)

		sale, due, err := DueAuctionSale(records, key, now)
		if err != nil || !due {
			b.Fatalf("DueAuctionSale: due=%v err=%v", due, err)
		}
		sale.Request = fmt.Sprintf("sale.%d", len(records)+1)
		sale.Expected = int64(len(records))
		if err := CheckDraftAppend(sale, records, now, NoDraftStandings{}); err != nil {
			b.Fatalf("check sale: %v", err)
		}
		records = benchAddRecord(records, sale, DraftAutoPickPrincipal, "automatic", now)
		now = now.Add(time.Second)
	}

	// Leave one lot actively in bidding.
	r, ok, err := ReadAuction(records, key, now)
	if err != nil || !ok {
		b.Fatalf("ReadAuction active lot: ok=%v err=%v", ok, err)
	}
	nom := r.Auction.Nominator
	b1 := otherTeam(r.Setup.Order, nom)
	b2 := otherTeam(r.Setup.Order, b1)
	if b2 == nom {
		b2 = r.Setup.Order[2]
	}
	player := fmt.Sprintf("%04d", 1001+nextPlayer)
	minSal := r.Setup.MinimumSalary
	raise := r.Setup.MinimumRaise
	appendAuction(DraftNominate, nom, player, minSal, "owner."+nom, "owner")
	now = now.Add(2 * time.Second)
	appendAuction(DraftBid, b1, player, minSal+raise, "owner."+b1, "owner")
	now = now.Add(2 * time.Second)
	appendAuction(DraftBid, b2, player, minSal+2*raise, "owner."+b2, "owner")
	now = now.Add(2 * time.Second)

	return WithReplayCache(records), facts, now, league
}

func BenchmarkNativeDraftReading(b *testing.B) {
	b.Run("Rookie", func(b *testing.B) {
		records, facts, at, league := benchRookieFixture(b)
		scope := RawNativeDraftScope{
			League:    league,
			Season:    2027,
			Franchise: "franchise.01",
			At:        at,
		}
		b.ReportAllocs()
		for b.Loop() {
			got, err := NativeDraftReading(scope, records, time.UTC, NoDraftStandings{}, facts)
			if err != nil {
				b.Fatal(err)
			}
			if len(got.Draft.Picks) == 0 || len(got.Available) == 0 {
				b.Fatalf("unexpected rookie draft reading: picks=%d available=%d", len(got.Draft.Picks), len(got.Available))
			}
		}
	})

	b.Run("StartupAuction", func(b *testing.B) {
		records, facts, at, league := benchStartupAuctionFixture(b)
		scope := RawNativeDraftScope{
			League:    league,
			Season:    2026,
			Franchise: "franchise.01",
			At:        at,
			Startup:   true,
		}
		b.ReportAllocs()
		for b.Loop() {
			got, err := NativeDraftReading(scope, records, time.UTC, NoDraftStandings{}, facts)
			if err != nil {
				b.Fatal(err)
			}
			if got.Auction == nil || len(got.Auction.Sales) < 10 {
				b.Fatalf("unexpected auction reading: auction=%v", got.Auction)
			}
		}
	})
}
