package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/parquet-go/parquet-go"
	"github.com/secureprospective/TheWarRoom/internal/fantasyscore/source"
	"github.com/secureprospective/TheWarRoom/internal/store/history"
)

func newStoredNFLReferenceFixture(t *testing.T) (nflReferenceFeed, stateFiles) {
	t.Helper()
	base := newOneFileServer(t)
	files, err := openSignInFiles(t.Context(), base.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := files.Close(); err != nil {
			t.Errorf("close reference fixture: %v", err)
		}
	})
	for _, league := range files.leagues.stores() {
		if err := league.Initialize(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	return newNFLReferenceFeed(files.leagues.family.Over(files.reference)), files
}

func TestRefreshNFLReferenceIsAnOperatorSubcommand(t *testing.T) {
	handled, err := subcommand(t.Context(), "refresh-nfl-reference", nil, io.Discard)
	if !handled || err == nil || !strings.Contains(err.Error(), "needs -db") {
		t.Fatalf("operator command dispatch: handled=%t err=%v", handled, err)
	}
}

func TestNFLReferenceRefreshLoadsStatsObservationsAndDepthIdempotently(t *testing.T) {
	feed, files := newStoredNFLReferenceFixture(t)
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	feed.now = func() time.Time { return now }

	// Link one real GSIS id from weeks.csv so resolved observations are written to observations.
	if _, err := feed.store.LinkPlayerIDs(t.Context(), "dynastyprocess", []history.PlayerIDLink{
		{IDType: "gsis", IDValue: "00-0023459", PlayerID: "1001"},
	}); err != nil {
		t.Fatal(err)
	}

	rawWeeks, err := os.ReadFile("../../internal/fantasyscore/source/testdata/weeks.csv")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(rawWeeks), "\n")
	weeklySample := strings.Join(lines[:5], "\n") + "\n"

	gsis := "00-0023459"
	var depthBuf bytes.Buffer
	if err := parquet.Write(&depthBuf, []source.RawDepth{
		{DT: "2026-10-11T13:56:31Z", Team: "PIT", Name: "Aaron Rodgers", GSIS: &gsis,
			GroupID: 1, Group: "3WR 1TE", Position: "QB", Slot: 9, Rank: 1},
	}); err != nil {
		t.Fatal(err)
	}
	depthBytes := depthBuf.Bytes()

	statsFeed, ok := feed.store.Registry().Feed("stats_player_week")
	if !ok {
		t.Fatal("missing stats_player_week feed")
	}
	wantStatsURL := statsFeed.URLFor(2025)
	wantDepthURL := source.DepthHistoryURL(2026)

	var hits []string
	rt := injuryRoundTripper(func(req *http.Request) (*http.Response, error) {
		hits = append(hits, req.URL.String())
		switch req.URL.String() {
		case wantStatsURL:
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header),
				Body: io.NopCloser(strings.NewReader(weeklySample)), Request: req}, nil
		case wantDepthURL:
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header),
				Body: io.NopCloser(bytes.NewReader(depthBytes)), Request: req}, nil
		default:
			return nil, errors.New("unexpected URL: " + req.URL.String())
		}
	})

	var out strings.Builder
	if err := feed.Refresh(t.Context(), 2026, rt, &out); err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("expected 2 fetches (stats + depth), got %d: %v", len(hits), hits)
	}
	if !strings.Contains(out.String(), "weekly stat rows") || !strings.Contains(out.String(), "depth chart row") {
		t.Fatalf("unexpected output: %q", out.String())
	}

	var obsCount int
	if err := files.reference.Read().QueryRowContext(t.Context(),
		`SELECT count(*) FROM observations WHERE season = 2025 AND player_id = '1001'`).Scan(&obsCount); err != nil {
		t.Fatal(err)
	}
	if obsCount == 0 {
		t.Fatal("observations table is still empty for resolved player after refresh")
	}

	weeks, sha, err := feed.store.HeldWeeks(t.Context(), 2025)
	if err != nil || sha == "" || len(weeks) == 0 {
		t.Fatalf("HeldWeeks(2025) = (%d rows, sha=%q, err=%v), want archived weekly stats", len(weeks), sha, err)
	}
	if count, _, err := feed.store.ArchiveMark(t.Context(), wantDepthURL); err != nil || count != 1 {
		t.Fatalf("depth archive mark = (%d, %v), want 1", count, err)
	}

	// Second pass within the freshness window must not refetch either file.
	hits = nil
	if err := feed.Refresh(t.Context(), 2026, rt, io.Discard); err != nil {
		t.Fatalf("second Refresh failed: %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("second pass refetched fresh files: %v", hits)
	}
}

func TestNFLReferenceRefreshIsolatesFailuresAndRejectsCorruptDepth(t *testing.T) {
	feed, _ := newStoredNFLReferenceFixture(t)
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	feed.now = func() time.Time { return now }

	rawWeeks, err := os.ReadFile("../../internal/fantasyscore/source/testdata/weeks.csv")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(rawWeeks), "\n")
	weeklySample := strings.Join(lines[:3], "\n") + "\n"

	statsFeed, _ := feed.store.Registry().Feed("stats_player_week")
	wantStatsURL := statsFeed.URLFor(2025)
	wantDepthURL := source.DepthHistoryURL(2026)

	rt := injuryRoundTripper(func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case wantStatsURL:
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header),
				Body: io.NopCloser(strings.NewReader(weeklySample)), Request: req}, nil
		case wantDepthURL:
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header),
				Body: io.NopCloser(strings.NewReader("corrupt parquet")), Request: req}, nil
		default:
			return nil, errors.New("unexpected URL")
		}
	})

	if err := feed.Refresh(t.Context(), 2026, rt, io.Discard); err == nil {
		t.Fatal("expected error for corrupt depth parquet")
	}
	// Weekly stats must still have loaded despite the depth chart error.
	if weeks, _, err := feed.store.HeldWeeks(t.Context(), 2025); err != nil || len(weeks) == 0 {
		t.Fatalf("stats did not load when depth failed: %d, %v", len(weeks), err)
	}
	// Corrupt depth must remain due for retry.
	due, err := feed.due(t.Context(), wantDepthURL, nflReferenceDepthWindow)
	if err != nil || !due {
		t.Fatalf("corrupt depth should remain due: due=%t err=%v", due, err)
	}
}
