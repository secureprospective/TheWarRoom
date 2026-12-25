package history

import (
	"strings"
	"testing"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
)

func TestDescribePreparedChangeSurfacesPreviewTrialError(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)

	emptyRaw := commissioner.RawCommand{
		League:  "native.test",
		Command: commissioner.ScheduleGenerate,
		Args:    commissioner.RawArgs{Schedule: &commissioner.RawScheduleArgs{Weeks: 1}},
		Request: "sched-empty",
	}
	_, err := s.describePreparedChange(t.Context(), emptyRaw, "creator", nil, commissioner.PreviewCatalogue{}, appendFacts{}, nil, nil, true)
	if err == nil {
		t.Fatal("expected error for empty records, got nil")
	}
	if !strings.Contains(err.Error(), "build preview trial") ||
		!strings.Contains(err.Error(), "create the league before generating its schedule") {
		t.Fatalf("unexpected error for empty records: %v", err)
	}

	create := commissioner.RawCommand{
		League:  "native.test",
		Command: commissioner.Create,
		Args: commissioner.RawArgs{
			Name:           "Test league",
			Preset:         commissioner.PresetEmpty,
			Season:         2026,
			FranchiseCount: 2,
		},
		Reason:     "start our league",
		Request:    "create",
		Effective:  "now",
		Visibility: "league",
	}
	if _, err := s.ExecuteCommissioner(t.Context(), create, "creator", nil); err != nil {
		t.Fatal(err)
	}
	records, err := s.leagueRecords(t.Context(), "native.test")
	if err != nil {
		t.Fatal(err)
	}

	invalidRaw := commissioner.RawCommand{
		League:  "native.test",
		Command: commissioner.ScheduleGenerate,
		Args: commissioner.RawArgs{Schedule: &commissioner.RawScheduleArgs{
			Weeks:    1,
			Fixtures: []commissioner.ScheduleWeek{{Week: 99}},
		}},
		Request: "sched-invalid",
	}
	_, err = s.describePreparedChange(t.Context(), invalidRaw, "creator", records, commissioner.PreviewCatalogue{}, appendFacts{}, nil, nil, true)
	if err == nil {
		t.Fatal("expected error for invalid schedule fixtures, got nil")
	}
	if !strings.Contains(err.Error(), "build preview trial") {
		t.Fatalf("unexpected error for invalid schedule fixtures: %v", err)
	}
}
