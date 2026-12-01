package rookiedraft

import (
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/domain"
	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
)

// The auction reads the league's real settings: a hybrid auctions draft.auctionPlayers of the startup
// spots, room is each team's cap room after the players it already holds, and picks leagues have none.
func TestNewAuctionSetupReadsTheLeagueSettings(t *testing.T) {
	r := leaguerules.Default32()
	if Auctioned(r.Draft) {
		t.Fatal("a picks league has an auction")
	}
	r.Draft.StartupMethod = leaguerules.Known(leaguerules.AuctionThenPicks)
	held := []PlayerContract{{ID: "p1", Franchise: "B", Salary: 5 * million, Status: domain.RosterActive}}
	s, err := NewAuctionSetup(r, []string{"A", "B"}, SelectionBasis{Players: held, Local: time.UTC}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.Quota != 10 || s.Spots != r.Draft.StartupRounds.Value || s.BidClock != 30*time.Second ||
		s.NominateClock != time.Minute || s.MinimumSalary != domain.Money(r.Draft.StartupSalary.Value) ||
		s.MinimumRaise != domain.Money(r.Cap.Quantum.Value) {
		t.Fatalf("setup: %+v", s)
	}
	if s.Room["A"]-s.Room["B"] != 5*million {
		t.Fatalf("room A %v B %v: B's held salary should count", s.Room["A"], s.Room["B"])
	}
	r.Draft.StartupMethod = leaguerules.Known(leaguerules.AuctionMethod)
	if s, err := NewAuctionSetup(r, []string{"A"}, SelectionBasis{Local: time.UTC}, nil); err != nil ||
		s.Quota != s.Spots {
		t.Fatalf("a pure auction fills every startup spot: %+v %v", s, err)
	}
}
