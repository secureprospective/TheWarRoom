package serverhttp

import (
	"testing"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
)

// A draft pick sent through the workflow route names no football; it must be judged by the league's
// own pin, or every pick from the draft room is refused with "reread the pinned football evidence".
func TestWorkflowDraftPickUsesLeaguePinnedFootball(t *testing.T) {
	pin := LeaguePin{Digest: "pinned"}
	if got := workflowFootball(RawWorkflow{Command: commissioner.DraftPick}, pin); got != "pinned" {
		t.Fatalf("draft pick football = %q, want the league pin", got)
	}
	if got := workflowFootball(RawWorkflow{Command: commissioner.DraftAutodraft}, pin); got != "pinned" {
		t.Fatalf("autodraft football = %q, want the league pin", got)
	}
	other := RawWorkflow{Command: commissioner.LineupSet, Football: "reviewed"}
	if got := workflowFootball(other, pin); got != "reviewed" {
		t.Fatalf("other change football = %q, want the evidence the caller reviewed", got)
	}
}
