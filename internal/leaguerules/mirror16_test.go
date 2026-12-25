package leaguerules

import (
	"reflect"
	"testing"
)

// Every 16-Team Mirror value is cited and valid as a commissioner setting; it is per-side pools on two
// conferences of eight, with no O-Line anywhere, and its startup draft fills the whole roster.
func TestMirror16PresetIsCitedAndValid(t *testing.T) {
	preset := Mirror16()
	assertCitations(t, reflect.ValueOf(preset))
	for _, c := range SeedChanges(preset, "test-league", 2026, testTime()) {
		if err := c.Validate(); err != nil {
			t.Fatalf("preset %s: %v", c.Field, err)
		}
	}
	if !PoolsPerSide(preset) || OLineOn(preset) || preset.Scoring.LineUnit.Value.Used {
		t.Fatal("the mirror is per-side pools with O-Line off")
	}
	if _, ok := preset.Lineup.Positions.Value[OL]; ok {
		t.Fatal("the lineup still starts an O-Line card")
	}
	sides := map[string]int{}
	for _, side := range CountedSides(preset) {
		sides[side]++
	}
	if len(sides) != 2 || sides["AFC"] != 8 || sides["NFC"] != 8 {
		t.Fatalf("sides: %v", sides)
	}
	if preset.Draft.StartupRounds.Value != preset.Roster.Limits.Value.Max.Value {
		t.Fatalf("startup rounds %d", preset.Draft.StartupRounds.Value)
	}
}

func TestMirror16ForTeamsAsksForTheCountDependentValues(t *testing.T) {
	if !reflect.DeepEqual(Mirror16ForTeams(16), Mirror16()) {
		t.Error("at 16 the Mirror changed")
	}
	want, got := Mirror16(), Mirror16ForTeams(20)
	if got.League.Teams.State != IsKnown || got.League.Teams.Value != 20 {
		t.Errorf("teams: %+v, want 20", got.League.Teams)
	}
	if got.League.Pools != want.League.Pools {
		t.Errorf("pools: %+v, want a pool per side", got.League.Pools)
	}
	for name, state := range map[string]State{
		"league.divisions": got.League.Divisions.State, "league.alignment": got.League.Alignment.State,
		"league.divisionConferences": got.League.DivisionConferences.State,
		"playoffs.perConference":     got.Playoffs.PerConference.State,
		"playoffs.graph":             got.Playoffs.Graph.State, "schedule.pattern": got.Schedule.Pattern.State,
	} {
		if state != NeedsRuling {
			t.Errorf("%s: %v, want Needs a ruling", name, state)
		}
	}
	if !reflect.DeepEqual(got.Lineup, want.Lineup) || !reflect.DeepEqual(got.Roster, want.Roster) ||
		!reflect.DeepEqual(got.Scoring, want.Scoring) {
		t.Error("lineup, roster or scoring changed with the team count")
	}
}

func TestTeamCountSettingsNeedsReasons(t *testing.T) {
	cases := []struct {
		name      string
		count     int
		build     func(int) RuleSet
		baseCount int
		confWhy   string
	}{
		{"default32/1", 1, Default32ForTeams, 32, "Choose the conference of each division."},
		{"default32/2", 2, Default32ForTeams, 32, "Choose the conference of each division."},
		{"default32/3", 3, Default32ForTeams, 32, "Choose the conference of each division."},
		{"default32/4", 4, Default32ForTeams, 32, "Choose the conference of each division."},
		{"default32/16", 16, Default32ForTeams, 32, "Choose the conference of each division."},
		{"default32/32", 32, Default32ForTeams, 32, ""},
		{"mirror16/1", 1, Mirror16ForTeams, 16, "Choose the conference, and so the side, of each division."},
		{"mirror16/2", 2, Mirror16ForTeams, 16, "Choose the conference, and so the side, of each division."},
		{"mirror16/3", 3, Mirror16ForTeams, 16, "Choose the conference, and so the side, of each division."},
		{"mirror16/4", 4, Mirror16ForTeams, 16, "Choose the conference, and so the side, of each division."},
		{"mirror16/16", 16, Mirror16ForTeams, 16, ""},
		{"mirror16/32", 32, Mirror16ForTeams, 16, "Choose the conference, and so the side, of each division."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := tc.build(tc.baseCount)
			got := tc.build(tc.count)
			if tc.count == tc.baseCount {
				if got.League.DivisionConferences.State != IsKnown {
					t.Fatalf("divisionConferences state = %v, want IsKnown", got.League.DivisionConferences.State)
				}
			} else {
				if got.League.DivisionConferences.State != NeedsRuling || got.League.DivisionConferences.Citation != tc.confWhy {
					t.Fatalf("divisionConferences = (%v, %q), want (NeedsRuling, %q)",
						got.League.DivisionConferences.State, got.League.DivisionConferences.Citation, tc.confWhy)
				}
			}
			tradeFields := []struct {
				name      string
				state     State
				citation  string
				baseState State
				baseCite  string
				want      string
			}{
				{"trades.review", got.Trades.Review.State, got.Trades.Review.Citation,
					base.Trades.Review.State, base.Trades.Review.Citation,
					"Fewer than four teams: choose who reviews trades."},
				{"trades.dotSeats", got.Trades.DOTSeats.State, got.Trades.DOTSeats.Citation,
					base.Trades.DOTSeats.State, base.Trades.DOTSeats.Citation,
					"Fewer than four teams: choose how many people review trades."},
				{"trades.maximumParties", got.Trades.MaximumParties.State, got.Trades.MaximumParties.Citation,
					base.Trades.MaximumParties.State, base.Trades.MaximumParties.Citation,
					"Fewer than four teams: choose the maximum parties in a trade."},
			}
			for _, f := range tradeFields {
				if tc.count < 4 {
					if f.state != NeedsRuling || f.citation != f.want {
						t.Errorf("%s = (%v, %q), want (NeedsRuling, %q)", f.name, f.state, f.citation, f.want)
					}
				} else if f.state != f.baseState || f.citation != f.baseCite {
					t.Errorf("%s = (%v, %q), want base (%v, %q)", f.name, f.state, f.citation, f.baseState, f.baseCite)
				}
			}
		})
	}
}
