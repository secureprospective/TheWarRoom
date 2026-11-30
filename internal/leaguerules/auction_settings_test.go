package leaguerules

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

// A league seeded before the auction settings drafts with picks, exactly as it did, and reads the
// auction settings a new league has; a league that chose an auction keeps its own choice.
func TestSeedBeforeAuctionSettingsDraftsWithPicks(t *testing.T) {
	chosen := Default32()
	chosen.Draft.StartupMethod = cited(AuctionThenPicks, "commissioner")
	chosen.Draft.AuctionPlayers = cited(12, "commissioner")
	for _, row := range []struct {
		name    string
		preset  RuleSet
		strip   bool
		method  StartupMethod
		players int
	}{
		{"legacy seeded before", LegacyNFL(), true, PicksMethod, 10},
		{"default32 seeded before", Default32(), true, PicksMethod, 10},
		{"seeded with an auction", chosen, false, AuctionThenPicks, 12},
	} {
		seed := SeedChanges(row.preset, "old", 2026, testTime())
		if row.strip {
			seed = slices.DeleteFunc(seed, func(c Change) bool { return slices.Contains(auctionPaths(), c.Field) })
		}
		rules, err := Resolve(UpgradeSeed(seed), 2026, testTime())
		if err != nil {
			t.Fatal(err)
		}
		d := rules.Draft
		if d.StartupMethod.State != IsKnown || d.StartupMethod.Value != row.method ||
			d.AuctionPlayers.Value != row.players || d.BidClock.Value != 30*time.Second ||
			d.NominationClock.Value != time.Minute {
			t.Fatalf("%s: method %+v players %+v bid %+v nominate %+v", row.name,
				d.StartupMethod, d.AuctionPlayers, d.BidClock, d.NominationClock)
		}
	}
}

// Every style is a menu choice with plain words, an unknown style is refused, and each style can be set
// and set back through the one rule-change decoder.
func TestStartupMethodIsAPlainMenu(t *testing.T) {
	choices := catalogueChoices("StartupMethod")
	if len(choices) != 3 {
		t.Fatalf("choices: %+v", choices)
	}
	for _, method := range []StartupMethod{AuctionMethod, AuctionThenPicks, PicksMethod} {
		body, _ := json.Marshal(string(method))
		if _, err := DecodeSetting("draft.startupMethod", body); err != nil {
			t.Fatalf("%s refused: %v", method, err)
		}
	}
	if _, err := DecodeSetting("draft.startupMethod", json.RawMessage(`"lottery"`)); err == nil {
		t.Fatal("an unknown draft style was accepted")
	}
	for _, c := range choices {
		if c.Label == c.Value || c.Label == "" {
			t.Fatalf("choice %q has no plain words", c.Value)
		}
	}
}
