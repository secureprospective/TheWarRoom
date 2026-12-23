package commissioner

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/domain"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

func buildBenchCapRecords(tb testing.TB, teams, playersPerTeam int) (string, []Record, time.Time) {
	tb.Helper()
	const league = "native.capbench"
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	season := 2026
	var records []Record
	add := func(raw RawCommand, at time.Time) {
		raw.League = league
		prepared, err := raw.Prepared()
		if err != nil {
			tb.Fatalf("prepare %s: %v", raw.Command, err)
		}
		rec := Record{
			Principal: "creator",
			Role:      "commissioner",
			Command:   prepared,
			Receipt: Receipt{
				Entry:      fmt.Sprintf("e-%d", len(records)+1),
				Revision:   int64(len(records) + 1),
				RecordedAt: at,
			},
		}
		records = append(records, rec)
	}
	franchises := make([]NativeFranchise, 0, teams)
	players := make([]NativePlayer, 0, teams*playersPerTeam)
	adjustments := make([]NativeCharge, 0, teams*3)
	for t := 1; t <= teams; t++ {
		fid := fmt.Sprintf("franchise.%02d", t)
		franchises = append(franchises, NativeFranchise{
			ID:           fid,
			HeldID:       fmt.Sprintf("%04d", t),
			Name:         fmt.Sprintf("Team %02d", t),
			Abbreviation: fmt.Sprintf("T%02d", t),
			Division:     fmt.Sprintf("div.%d", (t-1)/4),
		})
		for p := 1; p <= playersPerTeam; p++ {
			sal := domain.Money(500000 + int64(p*100000+t*10000))
			exp := season + (p % 4)
			sched := make([]nativecheck.SeasonAmount, 0, exp-season+1)
			for y := season; y <= exp; y++ {
				sched = append(sched, nativecheck.SeasonAmount{
					Season: y,
					Cents:  sal + domain.Money(y-season)*50000,
				})
			}
			players = append(players, NativePlayer{
				ID:               fmt.Sprintf("%04d", t*100+p),
				Name:             fmt.Sprintf("Player %02d-%02d", t, p),
				Franchise:        fid,
				Status:           domain.RosterActive,
				Salary:           sal,
				ExpirationYear:   exp,
				ContractSchedule: sched,
			})
		}
		adjustments = append(adjustments,
			NativeCharge{ID: fmt.Sprintf("adj-s-%02d", t), Franchise: fid, Season: 0,
				Amount: 250000, Description: "Standing fee"},
			NativeCharge{ID: fmt.Sprintf("adj-d-%02d", t), Franchise: fid, Season: season,
				Kind: deadMoney, Amount: 400000, Description: "Prior dead cap"},
			NativeCharge{ID: fmt.Sprintf("adj-n-%02d", t), Franchise: fid, Season: season + 1,
				Amount: 150000, Description: "Future bonus"},
		)
	}
	add(RawCommand{
		Command:    Create,
		Request:    "create",
		Reason:     "Create cap benchmark league",
		Effective:  "now",
		Visibility: "league",
		Args: RawArgs{
			Name:           "Cap Bench League",
			Preset:         PresetLegacy,
			FranchiseCount: teams,
			Season:         season,
		},
	}, now)
	add(RawCommand{
		Command:    NativeSeed,
		Request:    "seed",
		Reason:     "Seed rosters and charges",
		Effective:  "now",
		Visibility: "league",
		Args: RawArgs{Native: &RawNativeSnapshot{
			Season:      season,
			RosterAt:    now,
			DraftAt:     now,
			FutureAt:    now,
			Franchises:  franchises,
			Players:     players,
			Adjustments: adjustments,
		}},
	}, now.Add(time.Minute))
	return league, records, now.Add(2 * time.Minute)
}

func TestNativeCapCheckRunwayEquivalence(t *testing.T) {
	league, records, now := buildBenchCapRecords(t, 4, 5)
	got, err := NativeCapCheckReading(RawNativeCapScope{League: league, ViewerZone: "UTC"}, records, now)
	if err != nil {
		t.Fatalf("NativeCapCheckReading: %v", err)
	}
	base, err := ReadNativeBase(league, records, now)
	if err != nil {
		t.Fatalf("ReadNativeBase: %v", err)
	}
	if len(got.Franchises) != 4 {
		t.Fatalf("got %d franchises, want 4", len(got.Franchises))
	}
	if got.Name != Replay(records).Name {
		t.Fatalf("name = %q, want %q", got.Name, Replay(records).Name)
	}
	for _, f := range got.Franchises {
		wantRunway, err := NativeCapRunway(base, f.Franchise)
		if err != nil {
			t.Fatalf("NativeCapRunway(%s): %v", f.Franchise, err)
		}
		if !reflect.DeepEqual(f.Runway, wantRunway) {
			t.Fatalf("franchise %s runway mismatch:\n got: %+v\nwant: %+v", f.Franchise, f.Runway, wantRunway)
		}
		if len(f.Charges) != 2 {
			t.Fatalf("franchise %s charges = %d, want 2 (standing + current season)", f.Franchise, len(f.Charges))
		}
		if len(f.Contracts) != 5 {
			t.Fatalf("franchise %s contracts = %d, want 5", f.Franchise, len(f.Contracts))
		}
	}
}

func BenchmarkNativeCapCheckReading(b *testing.B) {
	league, records, now := buildBenchCapRecords(b, 32, 30)
	scope := RawNativeCapScope{League: league, ViewerZone: "UTC"}
	if _, err := NativeCapCheckReading(scope, records, now); err != nil {
		b.Fatalf("warmup NativeCapCheckReading: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := NativeCapCheckReading(scope, records, now); err != nil {
			b.Fatal(err)
		}
	}
}
