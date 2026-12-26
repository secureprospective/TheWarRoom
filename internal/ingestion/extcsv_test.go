package ingestion

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func serveCSV(t *testing.T, status int, body string) (*http.Client, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.Client(), srv.URL
}

// M3 gate-proof: the byte cap is not real until a deliberate over-cap payload is
// seen to fail it. A single-column body avoids field-count noise on truncation, so
// the failure is unambiguously the cap, not a parse error.
func TestScanCSV_ExceedsCapFailsLoud(t *testing.T) {
	t.Parallel()
	body := strings.Repeat("a", 600) + "\n"
	client, url := serveCSV(t, http.StatusOK, body)

	err := ScanCSV(context.Background(), client, url, 50, nil, func(_, _ []string) error { return nil })
	if err == nil {
		t.Fatal("expected a cap-exceeded error, got nil")
	}
	if !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("want a cap-exceeded error, got %v", err)
	}
}

// A payload at/under the cap parses normally — proves the cap rejects only genuine
// overflow, not legitimate files (the false-positive half of the gate).
func TestScanCSV_UnderCapSucceeds(t *testing.T) {
	t.Parallel()
	client, url := serveCSV(t, http.StatusOK, "col_a,col_b\n1,2\n3,4\n")

	var rows int
	err := ScanCSV(context.Background(), client, url, DefaultMaxCSVBytes, nil, func(header, _ []string) error {
		if len(header) != 2 {
			t.Fatalf("got header len %d, want 2", len(header))
		}
		rows++
		return nil
	})
	if err != nil {
		t.Fatalf("ScanCSV: %v", err)
	}
	if rows != 2 {
		t.Fatalf("got %d data rows, want 2", rows)
	}
}

func TestScanCSV_Non200(t *testing.T) {
	t.Parallel()
	client, url := serveCSV(t, http.StatusNotFound, "nope")
	err := ScanCSV(context.Background(), client, url, DefaultMaxCSVBytes, nil, func(_, _ []string) error { return nil })
	if err == nil {
		t.Fatal("expected error on 404")
	}
}

func TestScanCSV_EmptyFailsLoud(t *testing.T) {
	t.Parallel()
	client, url := serveCSV(t, http.StatusOK, "")
	err := ScanCSV(context.Background(), client, url, DefaultMaxCSVBytes, nil, func(_, _ []string) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "no rows") {
		t.Fatalf("want no-rows error, got %v", err)
	}
}

func TestScanCSV_CallbackErrorShortCircuits(t *testing.T) {
	t.Parallel()
	client, url := serveCSV(t, http.StatusOK, "a,b\n1,2\n3,4\n5,6\n")
	sentinel := errors.New("stop")
	var seen int
	err := ScanCSV(context.Background(), client, url, DefaultMaxCSVBytes, nil, func(_, _ []string) error {
		seen++
		return sentinel
	})
	if !errors.Is(err, sentinel) || seen != 1 {
		t.Fatalf("got err=%v seen=%d, want sentinel and seen=1", err, seen)
	}
}
