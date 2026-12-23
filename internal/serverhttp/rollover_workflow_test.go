package serverhttp_test

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
)

// TestHostedSeasonRolloverWorkflow previews and executes a season rollover through
// POST /v1/native/workflow, then reloads assets (season, players/contracts, picks) and verifies
// the updated state matches a fresh ledger replay.
func TestHostedSeasonRolloverWorkflow(t *testing.T) {
	c := workflowClient(t)

	var before commissioner.NativeAssets
	if err := json.Unmarshal(c.invoke("native.assets.read", "read",
		[]byte(`{"league":"native.hosted"}`), 200).Data, &before); err != nil {
		t.Fatal(err)
	}
	if before.Snapshot == nil || before.Snapshot.Season != 2026 {
		t.Fatalf("expected initial season 2026, got %+v", before.Snapshot)
	}

	raw := c.command(commissioner.SeasonRollover, commissioner.RawArgs{
		Rollover: &commissioner.RawRolloverArgs{To: 2027},
	}, "rollover.workflow.e2e")
	body, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}

	var preview commissioner.Preview
	if err := json.Unmarshal(c.invoke(raw.Command, "preview", body, 200).Data, &preview); err != nil {
		t.Fatal(err)
	}
	if len(preview.Blockers) > 0 {
		t.Fatalf("rollover preview blocked: %v", preview.Blockers)
	}

	first := c.invoke(raw.Command, "execute", body, 200)
	replay := c.invoke(raw.Command, "execute", body, 200)
	if string(first.Data) != string(replay.Data) {
		t.Fatalf("idempotent rollover execute differed:\nfirst=%s\nreplay=%s", first.Data, replay.Data)
	}

	var after commissioner.NativeAssets
	if err := json.Unmarshal(c.invoke("native.assets.read", "read",
		[]byte(`{"league":"native.hosted"}`), 200).Data, &after); err != nil {
		t.Fatal(err)
	}
	if after.Revision == before.Revision {
		t.Fatal("rollover did not advance ledger revision")
	}
	if after.Snapshot == nil || after.Snapshot.Season != 2027 {
		t.Fatalf("expected season 2027 after rollover, got %+v", after.Snapshot)
	}

	events, err := c.f.history.Events(t.Context(), "native.hosted", commissioner.Stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	records := make([]commissioner.Record, 0, len(events))
	for _, e := range events {
		records = append(records, *e.Payload.Commissioner)
	}
	now := time.Unix(0, c.f.now.Load()).UTC()
	season, err := commissioner.SeasonAt(records, commissioner.ReadingInstant(records, now))
	if err != nil {
		t.Fatal(err)
	}
	if season != 2027 {
		t.Fatalf("season after rollover = %d, want 2027", season)
	}

	replayed, err := commissioner.NativeAssetsReading("native.hosted", records)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after.Snapshot.Players, replayed.Snapshot.Players) {
		t.Fatalf("players/contracts after rollover differ from ledger replay")
	}
	if !reflect.DeepEqual(after.Snapshot.Picks, replayed.Snapshot.Picks) {
		t.Fatalf("picks after rollover differ from ledger replay")
	}

	// Verify the server's HTTP ledger read also reflects the rollover event.
	ledgerResp := c.invoke("commish.ledger.read", "read", []byte(`{"league":"native.hosted"}`), 200)
	var ledger struct {
		Revision int64 `json:"revision"`
	}
	if err := json.Unmarshal(ledgerResp.Data, &ledger); err != nil {
		t.Fatal(err)
	}
	if ledger.Revision != after.Revision {
		t.Fatalf("ledger revision = %d, want %d", ledger.Revision, after.Revision)
	}
}
