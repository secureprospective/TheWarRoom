//go:build leaguebench

package market

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
)

func benchWhatIfRecords(b *testing.B) ([]commissioner.Record, time.Time) {
	b.Helper()
	var records []commissioner.Record
	add := func(raw commissioner.RawCommand, at time.Time) {
		raw.Reason = "Benchmark setup"
		raw.Expected = int64(len(records))
		prepared, err := raw.Prepared()
		if err != nil {
			b.Fatal(err)
		}
		rev := int64(len(records) + 1)
		records = append(records, commissioner.Record{
			Command:   prepared,
			Principal: "creator",
			Role:      "commissioner",
			Receipt:   commissioner.Receipt{Entry: fmt.Sprintf("bench.%d", rev), Revision: rev, RecordedAt: at},
		})
	}
	set := func(field, value string, at time.Time) {
		add(commissioner.RawCommand{
			League: rolloverLeague, Command: commissioner.RulesSet,
			Args:    commissioner.RawArgs{Field: field, Value: json.RawMessage(value)},
			Request: "set." + field, Effective: "now", Visibility: "league",
		}, at)
	}
	add(commissioner.RawCommand{
		League: rolloverLeague, Command: commissioner.Create,
		Args:    commissioner.RawArgs{Name: "Ours", Preset: commissioner.PresetLegacy, Source: commissioner.SourceMFLImport, FranchiseCount: 32, Season: 2026},
		Request: "create", Effective: "now", Visibility: "league",
	}, seasonMoment(1))
	add(commissioner.RawCommand{
		League: rolloverLeague, Command: commissioner.NativeSeed,
		Args:    commissioner.RawArgs{Native: ledgerSnapshot()},
		Request: "seed", Effective: "now", Visibility: "league",
	}, seasonMoment(2))
	set("calendar.boundary", `"start_of_day"`, seasonMoment(3))
	set("calendar.tradeDeadline", `"2026-11-09T05:00:00Z"`, seasonMoment(4))
	set("calendar.timezone", `"UTC"`, seasonMoment(5))
	set("calendar.windows", `{"native":{"start":{"month":1,"day":1},"opens":["cut"]}}`, seasonMoment(6))
	return records, records[len(records)-1].Receipt.RecordedAt
}

// BenchmarkLeagueWhatIf measures the live contract what-if stack reading.
// Caller trace: cmd/twr-server -> commandcatalog/workflow_commands.go:243 ->
// leagueservice.TargetNativeWhatIfStackContext -> market.QuoteWhatIfStack.
func BenchmarkLeagueWhatIf(b *testing.B) {
	records, now := benchWhatIfRecords(b)
	raw := RawWhatIfStack{
		League:     rolloverLeague,
		ViewerZone: "UTC",
		Moves: []RawWhatIfMove{
			{Player: "0002", Action: "cut"},
			{Player: "0003", Action: "cut"},
		},
	}
	b.ReportAllocs()
	for b.Loop() {
		got, err := QuoteWhatIfStack(raw, records, now, time.UTC, nil, "franchise.02")
		if err != nil {
			b.Fatal(err)
		}
		if len(got.Moves) != 2 {
			b.Fatalf("moves=%d want 2", len(got.Moves))
		}
	}
}
