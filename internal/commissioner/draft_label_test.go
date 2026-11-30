package commissioner

import (
	"strings"
	"testing"
)

// An auction's steps keep their own words in the ledger and the restore list; they are draft entries a
// restore can set aside, not restores (Lab 11-30: every sale read "Restored the draft to an earlier point").
func TestAuctionStepsKeepTheirLabels(t *testing.T) {
	d := &RawDraftArgs{Season: 2026, Startup: true, Act: &RawDraftAct{Franchise: "franchise.02", Player: "1001",
		Amount: 1_000_000}}
	for command, want := range map[string]string{DraftSale: "Sold: ", DraftNominate: "", DraftBid: ""} {
		got := draftLabel(Record{Command: RawCommand{Command: command, Args: RawArgs{Draft: d}}})
		if strings.Contains(got, "Restored") || !strings.HasPrefix(got, want) {
			t.Errorf("%s label %q", command, got)
		}
	}
	end := &RawDraftArgs{Season: 2026, Startup: true, Act: &RawDraftAct{Timer: TimerEnd}}
	if got := draftLabel(Record{Command: RawCommand{Command: DraftTimer, Args: RawArgs{Draft: end}}}); !strings.Contains(got,
		"Ended the auction") {
		t.Errorf("end label %q", got)
	}
}
