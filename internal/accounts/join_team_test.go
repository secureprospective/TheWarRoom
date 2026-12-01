package accounts

import (
	"errors"
	"testing"
)

// A short name left blank comes from the team name; a name or short name that does not fit is refused.
func TestJoinClaimTeamName(t *testing.T) {
	for _, c := range []struct{ name, short, wantName, wantShort string }{
		{"Gotham Rogues", "", "Gotham Rogues", "GR"},
		{"Bandits", "", "Bandits", "BAN"},
		{"the 49 ers of Reno", "", "the 49 ers of Reno", "T4EO"},
		{" Iron  Wolves ", "iw", "Iron Wolves", "IW"},
		{"", "", "", ""},
	} {
		name, short, err := RawJoinClaim{TeamName: c.name, TeamAbbreviation: c.short}.team()
		if err != nil || name != c.wantName || short != c.wantShort {
			t.Errorf("%q %q = %q %q %v, want %q %q", c.name, c.short, name, short, err, c.wantName, c.wantShort)
		}
	}
	for _, c := range []struct{ name, short string }{{"X", ""}, {"", "GR"}, {"Rogues", "G-R"}, {"Rogues", "ROGUE"},
		{"Bad\aname", ""}, {"!!", ""}} {
		if _, _, err := (RawJoinClaim{TeamName: c.name, TeamAbbreviation: c.short}).team(); !errors.Is(err, ErrJoinTeamName) {
			t.Errorf("%q %q accepted: %v", c.name, c.short, err)
		}
	}
}
