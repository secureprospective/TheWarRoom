package leaguerules

import "sync"

type RuleSet struct {
	LeagueID     string
	Season       int
	League       LeagueRules
	Roster       RosterRules
	Lineup       LineupRules
	Scoring      ScoringRules
	Standings    StandingsRules
	Cap          CapRules
	Contracts    ContractsRules
	IR           IRRules
	Taxi         TaxiRules
	Waivers      WaiversRules
	Bids         BidsRules
	Trades       TradesRules
	Transactions TransactionRules `json:",omitzero"`
	MFL          MFLRules         `json:",omitzero"`
	Schedule     ScheduleRules
	Playoffs     PlayoffsRules
	House        HouseRules
	Calendar     CalendarRules
	Draft        DraftRules
	Notify       NotifyRules
}

func LegacyNFL() RuleSet {
	return RuleSet{
		League:       legacyLeague(),
		Roster:       legacyRoster(),
		Lineup:       legacyLineup(),
		Scoring:      legacyScoring(),
		Standings:    legacyStandings(),
		Cap:          legacyCap(),
		Contracts:    legacyContracts(),
		IR:           legacyIR(),
		Taxi:         legacyTaxi(),
		Waivers:      legacyWaivers(),
		Bids:         legacyBids(),
		Trades:       legacyTrades(),
		Transactions: TransactionRules{Follow: cited(false, "Follow reference transactions only when enabled")},
		MFL:          MFLRules{League: cited("", "Follows no MFL league until one is named")},
		Schedule:     legacySchedule(),
		Playoffs:     legacyPlayoffs(),
		House:        legacyHouse(),
		Calendar:     legacyCalendar(),
		Draft:        legacyDraft(),
		Notify:       legacyNotify(),
	}
}

type ruleFieldIndex struct {
	fields []ruleField
	byPath map[FieldPath]ruleField
}

//nolint:gochecknoglobals // fixed by the code, built once, read-only
var cachedRuleFields = sync.OnceValue(func() ruleFieldIndex {
	var result []ruleField
	result = append(result, leagueFields()...)
	result = append(result, rosterFields()...)
	result = append(result, lineupFields()...)
	result = append(result, scoringFields()...)
	result = append(result, scoringKindFields()...)
	result = append(result, standingsFields()...)
	result = append(result, capFields()...)
	result = append(result, contractsFields()...)
	result = append(result, irFields()...)
	result = append(result, taxiFields()...)
	result = append(result, waiversFields()...)
	result = append(result, bidsFields()...)
	result = append(result, tradesFields()...)
	result = append(result, scheduleFields()...)
	result = append(result, transactionFields()...)
	result = append(result, mflFields()...)
	result = append(result, playoffsFields()...)
	result = append(result, houseFields()...)
	result = append(result, calendarFields()...)
	result = append(result, draftFields()...)
	result = append(result, notifyFields()...)
	byPath := make(map[FieldPath]ruleField, len(result))
	for _, f := range result {
		byPath[f.pathName()] = f
	}
	return ruleFieldIndex{fields: result, byPath: byPath}
})

// ruleFields returns the shared, read-only list of all rule fields.
func ruleFields() []ruleField { return cachedRuleFields().fields }

func lookupRuleField(path FieldPath) (ruleField, bool) {
	f, ok := cachedRuleFields().byPath[path]
	return f, ok
}
