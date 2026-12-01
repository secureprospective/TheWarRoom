package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/store/history"
)

// The 12-01 Lab run of sleeper-accuracy -db found no actual points for any player: the live stats
// live only in the running server. -status-socket asks it, and its answer reaches the console.
func TestSleeperAccuracyAsksTheRunningServer(t *testing.T) {
	dir, err := os.MkdirTemp("", "twr-sa")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var asked sleeperAccuracyRequest
	route := sleeperAccuracyRoute(func(_ context.Context, league string, season, week int) (history.SleeperAccuracyReport, error) {
		asked = sleeperAccuracyRequest{League: league, Season: season, Week: week}
		if league == "native.none" {
			return history.SleeperAccuracyReport{}, errors.New("league native.none is not on this server")
		}
		return history.SleeperAccuracyReport{Players: 2, NoActual: 1, MeanAbsError: 3.5, Bias: -1.25,
			Misses: []history.SleeperMiss{{Player: "13604", Projected: 18, Actual: 12.5}}}, nil
	})
	mux := http.NewServeMux()
	mux.Handle(route.Pattern, route.Handler)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: time.Second}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	var out strings.Builder
	args := []string{"-status-socket", socket, "-league", "native.lab", "-season", "2026", "-week", "12"}
	if err := runSleeperAccuracy(t.Context(), args, &out); err != nil {
		t.Fatal(err)
	}
	if asked != (sleeperAccuracyRequest{League: "native.lab", Season: 2026, Week: 12}) {
		t.Fatalf("server was asked %+v", asked)
	}
	for _, want := range []string{"Players: 2", "No actual: 1", "Mean miss: 3.50", "Bias: -1.25", "13604: projected 18.00 actual 12.50"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("report missing %q:\n%s", want, out.String())
		}
	}
	args[3] = "native.none"
	err = runSleeperAccuracy(t.Context(), args, &out)
	if err == nil || !strings.Contains(err.Error(), "not on this server") {
		t.Fatalf("want the server's refusal in words, got %v", err)
	}
	both := []string{"-db", "x", "-status-socket", socket, "-league", "l", "-season", "1", "-week", "1"}
	if err := runSleeperAccuracy(t.Context(), both, &out); err == nil {
		t.Fatal("-db and -status-socket together must be refused")
	}
}
