package crosswalk

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func buildBenchCrosswalkCSV(rows int) []byte {
	positions := [...]string{"QB", "RB", "WR", "TE", "DL", "LB", "DB", "K"}
	teams := [...]string{"ARI", "ATL", "BAL", "BUF", "CAR", "CHI", "CIN", "CLE", "DAL", "DEN", "DET", "GB", "HOU", "IND", "JAX", "KC"}
	var buf bytes.Buffer
	buf.Grow(rows * 96)
	buf.WriteString("mfl_id,gsis_id,pfr_id,espn_id,yahoo_id,sleeper_id,rotowire_id,fantasypros_id,name,position,team\n")
	for i := range rows {
		mflID := 1000 + i
		fmt.Fprintf(&buf, "%d,00-%07d,Play%04d,%d,%d,%d,%d,%d,Player %d,%s,%s\n",
			mflID, i+1, i+1, 3000000+i, 40000+i, 5000+i, 60000+i, 70000+i,
			i+1, positions[i%len(positions)], teams[i%len(teams)])
	}
	return buf.Bytes()
}

func BenchmarkCrosswalkFetch(b *testing.B) {
	body := buildBenchCrosswalkCSV(20000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}))
	b.Cleanup(srv.Close)

	ctx := context.Background()
	client := srv.Client()
	b.ReportAllocs()
	for b.Loop() {
		got, err := Fetch(ctx, client, srv.URL)
		if err != nil {
			b.Fatal(err)
		}
		if len(got.entries) == 0 || got.Len() == 0 {
			b.Fatalf("unexpected crosswalk result: entries=%d mfl=%d", len(got.entries), got.Len())
		}
	}
}
