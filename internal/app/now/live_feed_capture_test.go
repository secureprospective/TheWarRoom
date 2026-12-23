package now

import (
	"compress/gzip"
	"context"
	"io"
	"os"
	"testing"

	"github.com/secureprospective/TheWarRoom/internal/fantasyscore/source"
	"github.com/secureprospective/TheWarRoom/internal/ingestion/livegame"
)

func capturedLiveFeed(t *testing.T, name string) []byte {
	t.Helper()
	f, err := os.Open("testdata/" + name + ".json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	body, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestCapturedSleeperWeekFeedsAcquisition(t *testing.T) {
	body := capturedLiveFeed(t, "sleeper-week8-live")
	rows, err := source.LiveSleeperLines(source.RawSleeperWeek{Season: 2026, Week: 8, Body: string(body)})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) < 500 {
		t.Fatalf("only %d converted rows", len(rows))
	}
	// Use a real athlete row, not a team aggregate or fantasy-points field.
	id := ""
	for key, line := range rows {
		if key[0] >= '0' && key[0] <= '9' && line.Quantities["passing_yards"] > 2000000 {
			id = key
			break
		}
	}
	if id == "" {
		t.Fatal("captured passing evidence missing")
	}
	held := &capturedSleeperHistory{id: id}
	network := &sleeperTransport{t: t, status: 200, body: string(body)}
	lines := map[string]source.PlayerWeek{}
	if !fillLiveSleeper(t.Context(), LiveStatsRun{Network: network}, held,
		[]livegame.Game{{Season: 2026, Week: 8, SeasonType: 2, Status: "in"}}, lines) {
		t.Fatal("acquisition failed")
	}
	if lines["0099"].Line.Quantities["passing_yards"] != rows[id].Quantities["passing_yards"] || lines["0099"].Provenance != source.Sleeper {
		t.Fatalf("captured statistics lost: %+v", lines)
	}
}

type capturedSleeperHistory struct {
	livePollHistory
	id string
}

func (h *capturedSleeperHistory) SourceIDs(context.Context, string) (map[string]string, error) {
	return map[string]string{"0099": h.id}, nil
}
