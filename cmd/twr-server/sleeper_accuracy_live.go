package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/serverstatus"
	"github.com/secureprospective/TheWarRoom/internal/store/history"
)

// The running server holds the week's live stats in memory (live-scores/), so only it can score actual
// points. A cold read of the league file found no actual points for any player (Lab, 12-01): with
// -status-socket the console asks the running server instead.
const sleeperAccuracyPath = "/sleeper-accuracy"

type sleeperAccuracyRequest struct {
	League string `json:"league"`
	Season int    `json:"season"`
	Week   int    `json:"week"`
}

type sleeperAccuracyFunc func(ctx context.Context, league string, season, week int) (history.SleeperAccuracyReport, error)

func sleeperAccuracyRoute(accuracy sleeperAccuracyFunc) serverstatus.Route {
	return serverstatus.Route{Pattern: "POST " + sleeperAccuracyPath, Handler: func(w http.ResponseWriter, r *http.Request) {
		var request sleeperAccuracyRequest
		err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&request)
		if err != nil || request.League == "" || request.Season == 0 || request.Week == 0 {
			http.Error(w, "sleeper-accuracy needs a league, season and week", http.StatusBadRequest)
			return
		}
		report, err := accuracy(r.Context(), request.League, request.Season, request.Week)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(report)
	}}
}

// pinnedSleeperAccuracy scores through the league's live pin: the store the server reads with, live stats included.
func pinnedSleeperAccuracy(pins *leaguePins) sleeperAccuracyFunc {
	return func(ctx context.Context, league string, season, week int) (history.SleeperAccuracyReport, error) {
		pin := pins.pin(ctx, league)
		if pin.Err != nil {
			return history.SleeperAccuracyReport{}, pin.Err
		}
		return pin.Store.SleeperAccuracy(ctx, league, season, week)
	}
}

func askSleeperAccuracy(ctx context.Context, socket string, request sleeperAccuracyRequest) (history.SleeperAccuracyReport, error) {
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Timeout: 5 * time.Minute, Transport: transport}
	body, err := json.Marshal(request)
	if err != nil {
		return history.SleeperAccuracyReport{}, fmt.Errorf("encode sleeper accuracy request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://twr-server"+sleeperAccuracyPath, bytes.NewReader(body))
	if err != nil {
		return history.SleeperAccuracyReport{}, fmt.Errorf("create sleeper accuracy request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return history.SleeperAccuracyReport{}, fmt.Errorf("reach status socket: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		words, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return history.SleeperAccuracyReport{}, fmt.Errorf("sleeper accuracy: server returned %s: %s", resp.Status, bytes.TrimSpace(words))
	}
	var report history.SleeperAccuracyReport
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&report); err != nil {
		return history.SleeperAccuracyReport{}, fmt.Errorf("read sleeper accuracy: %w", err)
	}
	return report, nil
}
