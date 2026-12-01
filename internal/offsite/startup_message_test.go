package offsite

import (
	"strings"
	"testing"
)

// Right after a restart no backup has been verified yet and none has failed: the pause is expected
// and short, so owners are told to wait, not to call their commissioner.
func TestCheckWriteRightAfterStartSaysWaitNotCommissioner(t *testing.T) {
	for _, kind := range []SetKind{LeagueSet, SignInSet, ReferenceSet} {
		m := NewKindManager(kind, nil, "", nil, nil)
		err := m.CheckWrite()
		if err == nil || !strings.Contains(err.Error(), "couple of minutes") ||
			strings.Contains(err.Error(), "commissioner") {
			t.Fatalf("kind %v fresh start: %v", kind, err)
		}
		m.status.Failure = "upload refused"
		if err := m.CheckWrite(); err == nil || !strings.Contains(err.Error(), "commissioner") {
			t.Fatalf("kind %v after a failure must name the commissioner: %v", kind, err)
		}
	}
}
