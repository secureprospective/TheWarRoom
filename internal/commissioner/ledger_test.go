package commissioner

import (
	"reflect"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/governance"
)

func TestRecordPlainCopiesEveryExportedField(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	rec := Record{
		replay:            &replayMemo{},
		govern:            &governanceCache{},
		books:             &closedBooks{},
		principals:        &governance.Principals{},
		CommandVersion:    DurableCommandVersion,
		TokenAuditID:      "audit-1",
		GeneratedSchedule: []ScheduleWeek{{Week: 1}},
		Before:            &RolloverBefore{NoAssets: true, At: now},
		Command:           RawCommand{League: "native.test", Command: Create, Request: "req-1"},
		Principal:         "creator",
		Role:              "commissioner",
		Gravity:           "G1",
		Canonical:         "canonical-body",
		Receipt:           Receipt{Entry: "act.1", League: "native.test", Revision: 1, RecordedAt: now},
	}
	rt := reflect.TypeFor[Record]()
	rv := reflect.ValueOf(rec)
	for i := range rt.NumField() {
		f := rt.Field(i)
		if f.IsExported() && rv.Field(i).IsZero() {
			t.Fatalf("exported Record field %s must be populated in this test", f.Name)
		}
	}
	got := rec.Plain()
	if got.replay != nil || got.govern != nil || got.books != nil || got.principals != nil {
		t.Fatalf("Plain() kept in-memory cache fields: %+v", got)
	}
	gv := reflect.ValueOf(got)
	for i := range rt.NumField() {
		f := rt.Field(i)
		if !f.IsExported() {
			continue
		}
		if !reflect.DeepEqual(gv.Field(i).Interface(), rv.Field(i).Interface()) {
			t.Errorf("Plain() changed exported field %s: got %#v, want %#v", f.Name, gv.Field(i).Interface(), rv.Field(i).Interface())
		}
	}
}
