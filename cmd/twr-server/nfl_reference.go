package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/archive"
	"github.com/secureprospective/TheWarRoom/internal/ingestion"
	"github.com/secureprospective/TheWarRoom/internal/ingestion/feeds"
	"github.com/secureprospective/TheWarRoom/internal/ingestion/researchfeeds"
	"github.com/secureprospective/TheWarRoom/internal/measures"
	"github.com/secureprospective/TheWarRoom/internal/store/history"
)

const (
	nflReferenceRefreshCadence = 6 * time.Hour
	nflReferenceRefreshTimeout = 3 * time.Minute
	nflReferenceStatsWindow    = 30 * 24 * time.Hour
	nflReferenceDepthWindow    = 20 * time.Hour
	nflReferenceDepthMaxBytes  = 32 << 20
)

type nflReferenceFeed struct {
	store *history.Store
	now   func() time.Time
}

func newNFLReferenceFeed(store *history.Store) nflReferenceFeed {
	return nflReferenceFeed{store: store, now: time.Now}
}

// Refresh loads nflverse's completed prior-season weekly statistics (into raw_archive and
// observations) and the current season's depth charts (into raw_archive). Each feed runs
// independently so one outage never blocks the other.
func (f nflReferenceFeed) Refresh(ctx context.Context, season int, base http.RoundTripper,
	output io.Writer) error {
	client := &http.Client{
		Timeout:   nflReferenceRefreshTimeout,
		Transport: &archive.Transport{Base: base, Sink: f.store},
	}
	statsErr := f.refreshPriorStats(ctx, client, season-1, output)
	depthErr := f.refreshDepth(ctx, client, season, output)
	return errors.Join(statsErr, depthErr)
}

func (f nflReferenceFeed) refreshPriorStats(ctx context.Context, client *http.Client,
	season int, output io.Writer) error {
	reg := f.store.Registry()
	feed, ok := reg.Feed("stats_player_week")
	if !ok || season < feed.FirstSeason {
		return nil
	}
	due, err := f.due(ctx, feed.URLFor(season), nflReferenceStatsWindow)
	if err != nil || !due {
		return err
	}
	res, err := feeds.Read(ctx, client, reg, feed, season)
	if err != nil {
		return errors.Join(fmt.Errorf("fetch %d weekly stats: %w", season, err),
			f.store.LoadFailed(ctx, feed.Source, err))
	}
	rep, err := f.store.Ingest(ctx, res.Batch)
	if err != nil {
		return fmt.Errorf("ingest %d weekly stats: %w", season, err)
	}
	if output != nil {
		if _, err := fmt.Fprintf(output,
			"Stored %d weekly stat rows (%d added, %d waiting) for season %d.\n",
			res.Rows, rep.Added, rep.Unresolved, season); err != nil {
			return fmt.Errorf("report weekly stats refresh: %w", err)
		}
	}
	return nil
}

func (f nflReferenceFeed) refreshDepth(ctx context.Context, client *http.Client,
	season int, output io.Writer) error {
	if season < 2021 {
		return nil
	}
	url := researchfeeds.DepthURL(season)
	due, err := f.due(ctx, url, nflReferenceDepthWindow)
	if err != nil || !due {
		return err
	}
	body, err := ingestion.Get(ctx, client, url, nflReferenceDepthMaxBytes)
	if err != nil {
		return errors.Join(fmt.Errorf("fetch %d depth charts: %w", season, err),
			f.store.LoadFailed(ctx, "nflverse", err))
	}
	rows, err := researchfeeds.ParseDepth(body)
	if err != nil {
		return errors.Join(fmt.Errorf("parse %d depth charts: %w", season, err),
			f.store.LoadFailed(ctx, "nflverse", err))
	}
	sum := sha256.Sum256(body)
	if _, err := f.store.Ingest(ctx, measures.Batch{
		Source: "nflverse", BodySHA256: hex.EncodeToString(sum[:]),
	}); err != nil {
		return fmt.Errorf("record %d depth charts load: %w", season, err)
	}
	if output != nil {
		if _, err := fmt.Fprintf(output,
			"Stored %d NFL depth chart row(s) for season %d.\n", len(rows), season); err != nil {
			return fmt.Errorf("report depth chart refresh: %w", err)
		}
	}
	return nil
}

func (f nflReferenceFeed) due(ctx context.Context, url string, window time.Duration) (bool, error) {
	at, ok, err := f.store.LastLoadOf(ctx, url)
	if err != nil {
		return false, fmt.Errorf("check reference freshness: %w", err)
	}
	if !ok {
		return true, nil
	}
	return f.now().Sub(at) > window, nil
}

func startHostedReferenceRefresh(ctx context.Context, store *history.Store) func() {
	workerCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		feed := newNFLReferenceFeed(store)
		refresh := func() {
			attempt, cancel := context.WithTimeout(workerCtx, nflReferenceRefreshTimeout)
			defer cancel()
			season := nflSeasonAt(time.Now())
			if err := feed.Refresh(attempt, season, nil, nil); err != nil {
				log.Printf("hosted NFL reference: %v", err)
				return
			}
			log.Printf("hosted NFL reference: checked season %d depth and %d stats", season, season-1)
		}
		refresh()
		ticker := time.NewTicker(nflReferenceRefreshCadence)
		defer ticker.Stop()
		for {
			select {
			case <-workerCtx.Done():
				return
			case <-ticker.C:
				refresh()
			}
		}
	}()
	return func() { stop(); <-done }
}

func runRefreshNFLReference(ctx context.Context, args []string, output io.Writer) error {
	return runStoppedSeasonRefresh(ctx, "refresh-nfl-reference", 2022, nflReferenceRefreshTimeout, args,
		func(ctx context.Context, store *history.Store, season int) error {
			return newNFLReferenceFeed(store).Refresh(ctx, season, nil, output)
		})
}
