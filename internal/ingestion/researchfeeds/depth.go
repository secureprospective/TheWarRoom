package researchfeeds

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/fantasyscore/source"
	"github.com/secureprospective/TheWarRoom/internal/ingestion"
)

type RawDepth = source.RawDepth

func newestDepth(rows []RawDepth) ([]RawDepth, error) {
	var newest time.Time
	out := []RawDepth{}
	for _, r := range rows {
		if err := r.Validate(); err != nil {
			return nil, fmt.Errorf("depth row: %w", err)
		}
		at, err := time.Parse(time.RFC3339, r.DT)
		if err != nil {
			return nil, fmt.Errorf("depth date: %w", err)
		}
		if at.After(newest) {
			newest, out = at, out[:0]
		}
		if at.Equal(newest) {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Team != b.Team {
			return a.Team < b.Team
		}
		if a.GroupID != b.GroupID {
			return a.GroupID < b.GroupID
		}
		if a.Slot != b.Slot {
			return a.Slot < b.Slot
		}
		return a.Rank < b.Rank
	})
	return out, nil
}
func ParseDepth(body []byte) ([]RawDepth, error) {
	var rows []RawDepth
	var newest time.Time
	err := source.ScanDepthHistory(body, func(row RawDepth) {
		at, _ := time.Parse(time.RFC3339, row.DT) // The scanner validated the timestamp.
		if at.After(newest) {
			newest, rows = at, rows[:0]
		}
		if at.Equal(newest) {
			rows = append(rows, row)
		}
	})
	if err != nil {
		return nil, fmt.Errorf("depth charts: %w", err)
	}
	return newestDepth(rows)
}
func DepthURL(season int) string {
	return source.DepthHistoryURL(season)
}
func FetchDepth(ctx context.Context, client *http.Client, season int) ([]RawDepth, error) {
	body, err := ingestion.Get(ctx, client, DepthURL(season), 32<<20)
	if err != nil {
		return nil, fmt.Errorf("depth charts: %w", err)
	}
	return ParseDepth(body)
}
