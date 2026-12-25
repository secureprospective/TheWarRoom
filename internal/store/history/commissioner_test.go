package history

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/db"
	"github.com/secureprospective/TheWarRoom/internal/governance"
)

func createCommand() commissioner.RawCommand {
	return commissioner.RawCommand{League: "native.test", Command: commissioner.Create,
		Args: commissioner.RawArgs{Name: "Test league", Preset: commissioner.PresetEmpty, Season: 2026, FranchiseCount: 2}, Reason: "  start our league  ",
		Request: "create", Effective: "now", Visibility: "league"}
}

func reverseCommand(entry string, revision int64, request string) commissioner.RawCommand {
	return commissioner.RawCommand{League: "native.test", Command: commissioner.Revert,
		Args: commissioner.RawArgs{Entry: entry}, Reason: "correct our recorded change",
		Expected: revision, Request: request, Effective: "now", Visibility: "league"}
}

type refusingAuthorizer struct{ calls int }

func (a *refusingAuthorizer) Allow(_, _, _ string) (string, error) {
	a.calls++
	return "", errors.New("only the commissioner may make this change")
}

func TestCommissionerDirectValidation(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	for _, reason := range []string{"", " \t\n"} {
		raw := createCommand()
		raw.Reason = reason
		if _, err := s.ExecuteCommissioner(t.Context(), raw, "creator", nil); err == nil {
			t.Fatal("blank direct Go reason accepted")
		}
	}
	raw := createCommand()
	raw.Gravity = "G1"
	if _, err := s.ExecuteCommissioner(t.Context(), raw, "creator", nil); err == nil {
		t.Fatal("caller lowered gravity")
	}
	events, err := s.Events(t.Context(), raw.League, commissioner.Stream, 0)
	if err != nil || len(events) != 0 {
		t.Fatalf("refusal mutated: %v %v", events, err)
	}
	receipt, err := s.ExecuteCommissioner(t.Context(), createCommand(), "creator", nil)
	if err != nil {
		t.Fatal(err)
	}
	events, err = s.Events(t.Context(), raw.League, commissioner.Stream, 0)
	if err != nil || len(events) != 1 {
		t.Fatalf("append: %v %v", events, err)
	}
	record := events[0].Payload.Commissioner
	if receipt.Revision != 1 || record.Role != "commissioner" || record.Gravity != "G3" ||
		record.Command.Reason != "  start our league  " || receipt.Message != "Recorded in the league ledger." {
		t.Fatalf("wrong landed receipt/metadata: %+v %+v", receipt, record)
	}
}

func TestCommissionerRetryConflictAndAuthorization(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	raw := createCommand()
	first, err := s.ExecuteCommissioner(t.Context(), raw, "creator", nil)
	if err != nil {
		t.Fatal(err)
	}
	raw.Gravity = "G3"
	retry, err := s.ExecuteCommissioner(t.Context(), raw, "creator", nil)
	if err != nil || first != retry {
		t.Fatalf("retry: %+v %v", retry, err)
	}
	raw.Reason = "different"
	if _, err := s.ExecuteCommissioner(t.Context(), raw, "creator", nil); err == nil {
		t.Fatal("request key reused with different body")
	}
	revert := reverseCommand(first.Entry, 0, "stale")
	if _, err := s.ExecuteCommissioner(t.Context(), revert, "creator", nil); !errors.Is(err, ErrRevisionConflict) || !strings.Contains(err.Error(), "version is 1") {
		t.Fatalf("stale error does not carry current revision: %v", err)
	}
	revert.Expected = 1
	deny := &refusingAuthorizer{}
	if _, err := s.ExecuteCommissioner(t.Context(), revert, "creator", deny); err == nil || !strings.Contains(err.Error(), "only the commissioner") || deny.calls != 1 {
		t.Fatalf("fake authorizer bypassed: %v calls=%d", err, deny.calls)
	}
	if _, err := s.ExecuteCommissioner(t.Context(), revert, "owner", nil); err == nil {
		t.Fatal("noncreator authorized")
	}
	events, err := s.Events(t.Context(), raw.League, commissioner.Stream, 0)
	if err != nil || len(events) != 1 {
		t.Fatalf("refusals appended: %v %v", events, err)
	}
}

func TestCommissionerCompensationAndRestart(t *testing.T) {
	t.Parallel()
	s, _, pools := newStore(t)
	first, err := s.ExecuteCommissioner(t.Context(), createCommand(), "creator", nil)
	if err != nil {
		t.Fatal(err)
	}
	raw := reverseCommand(first.Entry, 1, "undo")
	raw.Visibility = "private"
	undo, err := s.ExecuteCommissioner(t.Context(), raw, "creator", nil)
	if err != nil {
		t.Fatal(err)
	}
	events, err := s.Events(t.Context(), raw.League, commissioner.Stream, 0)
	if err != nil || len(events) != 2 || events[0].ID != first.Entry || events[1].Supersedes != first.Entry {
		t.Fatalf("not compensation: %+v %v", events, err)
	}
	records, err := commissionerRecords(events)
	if err != nil {
		t.Fatal(err)
	}
	if commissioner.Replay(records).Active[first.Entry] {
		t.Fatal("revert did not compensate original")
	}
	public := reverseCommand(undo.Entry, 2, "undo-undo")
	if _, err := s.ExecuteCommissioner(t.Context(), public, "creator", nil); err == nil {
		t.Fatal("public reversal leaked private target")
	}
	public.Visibility = "private"
	if _, err := s.ExecuteCommissioner(t.Context(), public, "creator", nil); err != nil {
		t.Fatal(err)
	}
	before, err := s.CommissionerLedger(t.Context(), raw.League, "creator", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Close and reopen the file, not just the Store value.
	var path string
	if err := pools.Write().QueryRowContext(t.Context(), `SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&path); err != nil {
		t.Fatal(err)
	}
	if err := pools.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := db.Open(t.Context(), path, SchemaVersion())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	fresh := New(reopened, s.Registry())
	if err := fresh.Initialize(t.Context()); err != nil {
		t.Fatal(err)
	}
	after, err := fresh.CommissionerLedger(t.Context(), raw.League, "creator", nil)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("restart ledger: %+v %v", after, err)
	}
	retry, err := fresh.ExecuteCommissioner(t.Context(), raw, "creator", nil)
	if err != nil || retry != undo {
		t.Fatalf("restart receipt: %+v %v", retry, err)
	}
	events, err = fresh.Events(t.Context(), raw.League, commissioner.Stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	records, err = commissionerRecords(events)
	if err != nil {
		t.Fatal(err)
	}
	projection := commissioner.Replay(records)
	if !projection.Active[first.Entry] || projection.Active[undo.Entry] || len(records) != 3 {
		t.Fatalf("reversal of reversal did not replay: %+v", projection)
	}
	owner, err := fresh.CommissionerLedger(t.Context(), raw.League, "owner", nil)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(owner)
	if err != nil {
		t.Fatal(err)
	}
	if len(owner.Entries) != 1 || strings.Contains(string(wire), undo.Entry) ||
		strings.Contains(string(wire), "correct our recorded change") {
		t.Fatalf("private wire leak: %s", wire)
	}
}

func TestCommissionerConcurrentRetryAcrossStores(t *testing.T) {
	t.Parallel()
	s, _, pools := newStore(t)
	second := New(pools, s.Registry())
	var wg sync.WaitGroup
	receipts := make(chan commissioner.Receipt, 2)
	failures := make(chan error, 2)
	for _, store := range []*Store{s, second} {
		wg.Go(func() {
			r, err := store.ExecuteCommissioner(t.Context(), createCommand(), "creator", nil)
			receipts <- r
			failures <- err
		})
	}
	wg.Wait()
	one, two := <-receipts, <-receipts
	if err := <-failures; err != nil {
		t.Fatal(err)
	}
	if err := <-failures; err != nil {
		t.Fatal(err)
	}
	if one != two {
		t.Fatalf("concurrent retries differ: %+v %+v", one, two)
	}
	events, err := s.Events(t.Context(), "native.test", commissioner.Stream, 0)
	if err != nil || len(events) != 1 {
		t.Fatalf("duplicate append: %v %v", events, err)
	}
}

func TestCommissionerLedgerRejectsDamagedRecord(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	if _, err := s.ExecuteCommissioner(t.Context(), createCommand(), "creator", nil); err != nil {
		t.Fatal(err)
	}
	events, err := s.Events(t.Context(), "native.test", commissioner.Stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, damage := range []func(*LeagueEvent){
		func(e *LeagueEvent) { e.Payload.Commissioner.Role = " " },
		func(e *LeagueEvent) { e.Payload.Commissioner.Gravity = "G0" },
		func(e *LeagueEvent) { e.Payload.Commissioner.Canonical = "different body" },
		func(e *LeagueEvent) { e.Scope = "private" },
		func(e *LeagueEvent) { e.Payload.Commissioner.Receipt.RecordedAt = t0().Add(-time.Hour) },
	} {
		event := events[0]
		record := *event.Payload.Commissioner
		event.Payload.Commissioner = &record
		damage(&event)
		if _, err := commissionerRecords([]LeagueEvent{event}); err == nil {
			t.Fatal("damaged ledger record was read")
		}
	}
}

func TestRetriedReceiptUsesCommissionerRequestIndexAndAliasFallback(t *testing.T) {
	t.Parallel()
	s, _, pools := newStore(t)
	assertExplainUsesCommissionerRequest(t, pools)

	created, err := s.ExecuteCommissioner(t.Context(), createCommand(), "creator", nil)
	if err != nil {
		t.Fatal(err)
	}
	if retry, err := s.ExecuteCommissioner(t.Context(), createCommand(), "creator", nil); err != nil || retry != created {
		t.Fatalf("normal retry: %+v %v; want %+v", retry, err, created)
	}
	changed := createCommand()
	changed.Reason = "different change"
	var refusal *commissioner.Refusal
	if _, err := s.ExecuteCommissioner(t.Context(), changed, "creator", nil); !errors.As(err, &refusal) ||
		!strings.Contains(err.Error(), "this request was already used for a different change") {
		t.Fatalf("modified retry got %v, want refusal with request reuse message", err)
	}

	executePeople(t, s, "creator", "commish.role.grant", commissioner.RawPeople{Principal: "owner-1", Role: governance.CoCommissioner}, 1)
	executePeople(t, s, "creator", "commish.role.grant", commissioner.RawPeople{Principal: "owner-2", Role: governance.CoCommissioner}, 2)
	executePeople(t, s, "creator", "commish.role.grant", commissioner.RawPeople{Principal: "legacy-owner", Role: governance.CoCommissioner}, 3)

	testRecipientScopedRetries(t, s, pools)
	testLinkedAliasRecipientRetry(t, s, pools)
	testRetriedReceiptIndexVsScan(t, s, pools)
}

func assertExplainUsesCommissionerRequest(t *testing.T, pools *db.Pools) {
	t.Helper()
	rows, err := pools.Read().QueryContext(t.Context(),
		`EXPLAIN QUERY PLAN SELECT revision FROM league_event WHERE league=? AND stream='commissioner' AND correlation_id=?`,
		"native.test", "create")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var details []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		details = append(details, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(details, " | ")
	t.Logf("EXPLAIN QUERY PLAN detail: %s", joined)
	if !strings.Contains(joined, "commissioner_request") {
		t.Fatalf("expected commissioner_request index in query plan, got %q", joined)
	}
}

func testRecipientScopedRetries(t *testing.T, s *Store, pools *db.Pools) {
	t.Helper()
	now := s.now().UTC()
	ctx1 := commissioner.WithRecipient(t.Context(), "owner-1", now)
	ledger1, err := s.CommissionerLedger(ctx1, "native.test", "owner-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	cmd1 := peopleCommand("commish.franchise.edit", commissioner.RawPeople{Franchise: "franchise.01", Name: "Falcons", Abbreviation: "FAL"}, ledger1.Revision)
	cmd1.Request = "shared-request"
	r1, err := s.ExecuteCommissioner(ctx1, cmd1, "owner-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if retry1, err := s.ExecuteCommissioner(ctx1, cmd1, "owner-1", nil); err != nil || retry1 != r1 {
		t.Fatalf("recipient retry: %+v %v; want %+v", retry1, err, r1)
	}
	ctx2 := commissioner.WithRecipient(t.Context(), "owner-2", now)
	records, err := s.nativeRecords(t.Context(), "native.test")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pools.Read().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if got, ok, err := retriedReceipt(ctx2, tx, cmd1, "owner-2", records); err != nil || ok {
		t.Fatalf("cross-recipient collision/leak: got=%+v ok=%v err=%v", got, ok, err)
	}
	_ = tx.Rollback()
	ledger2, err := s.CommissionerLedger(ctx2, "native.test", "owner-2", nil)
	if err != nil {
		t.Fatal(err)
	}
	cmd2 := peopleCommand("commish.franchise.edit", commissioner.RawPeople{Franchise: "franchise.02", Name: "Ravens", Abbreviation: "RAV"}, ledger2.Revision)
	cmd2.Request = "shared-request"
	r2, err := s.ExecuteCommissioner(ctx2, cmd2, "owner-2", nil)
	if err != nil || r2.Entry == r1.Entry {
		t.Fatalf("other owner shared request: r2=%+v r1=%+v err=%v", r2, r1, err)
	}
}

func testLinkedAliasRecipientRetry(t *testing.T, s *Store, pools *db.Pools) {
	t.Helper()
	now := s.now().UTC()
	legacyCtx := commissioner.WithRecipient(t.Context(), "legacy-owner", now)
	legacyLedger, err := s.CommissionerLedger(legacyCtx, "native.test", "legacy-owner", nil)
	if err != nil {
		t.Fatal(err)
	}
	legacyCmd := peopleCommand("commish.franchise.edit", commissioner.RawPeople{Franchise: "franchise.01", Name: "Hawks", Abbreviation: "HWK"}, legacyLedger.Revision)
	legacyCmd.Request = "legacy-scoped-req"
	orig, err := s.ExecuteCommissioner(legacyCtx, legacyCmd, "legacy-owner", nil)
	if err != nil {
		t.Fatal(err)
	}
	const account = "acct.12345678-1234-4234-8234-123456789abc"
	acctCtx := commissioner.WithRecipient(aliasContext(t, "native.test", account, "legacy-owner"), account, now)
	acctLedger, err := s.CommissionerLedger(acctCtx, "native.test", account, nil)
	if err != nil {
		t.Fatal(err)
	}
	retried, err := s.ExecuteCommissioner(acctCtx, legacyCmd, account, nil)
	if err != nil || retried.Entry != orig.Entry || retried.League != orig.League ||
		!retried.RecordedAt.Equal(orig.RecordedAt) || retried.Message != orig.Message || retried.Revision != acctLedger.Revision {
		t.Fatalf("linked-alias recipient retry: %+v %v; want entry=%s rev=%d", retried, err, orig.Entry, acctLedger.Revision)
	}
	records, err := s.nativeRecords(acctCtx, "native.test")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pools.Read().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	stored := records[len(records)-1].Receipt
	if got, ok, err := retriedReceipt(acctCtx, tx, legacyCmd, account, records); err != nil || !ok || got != stored {
		t.Fatalf("retriedReceipt alias fallback: got=%+v ok=%v err=%v; want %+v", got, ok, err, stored)
	}
}

func testRetriedReceiptIndexVsScan(t *testing.T, s *Store, pools *db.Pools) {
	t.Helper()
	records, err := s.nativeRecords(t.Context(), "native.test")
	if err != nil {
		t.Fatal(err)
	}
	synthetic := records[len(records)-1]
	synthetic.Command.Request = "synthetic-in-memory-only"
	synthetic.Receipt.Revision = int64(len(records) + 1)
	withSynthetic := append(slices.Clone(records), synthetic)
	tx, err := pools.Read().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if got, ok, err := retriedReceipt(t.Context(), tx, synthetic.Command, synthetic.Principal, withSynthetic); err != nil || ok || got != (commissioner.Receipt{}) {
		t.Fatalf("synthetic record matched via scan instead of index: got=%+v ok=%v err=%v", got, ok, err)
	}
	if got, ok, err := retriedReceipt(t.Context(), tx, records[0].Command, records[0].Principal, withSynthetic); err != nil || !ok || got != records[0].Receipt {
		t.Fatalf("real indexed record did not match: got=%+v ok=%v err=%v", got, ok, err)
	}
}

func insertDirectCommissionerEvent(t *testing.T, s *Store, pools *db.Pools, raw commissioner.RawCommand, principal, entry, correlationID string, expectedRev int64) commissioner.Receipt {
	t.Helper()
	prepared, canonical, err := preparedCommand(raw, principal, true)
	if err != nil {
		t.Fatal(err)
	}
	definition, err := prepared.EffectiveDefinition()
	if err != nil {
		t.Fatal(err)
	}
	prepared.Gravity = definition.Gravity
	now := s.now().UTC()
	receipt := commissioner.Receipt{
		Entry:      entry,
		League:     prepared.League,
		Revision:   expectedRev + 1,
		RecordedAt: now,
		Message:    "Recorded in the league ledger.",
	}
	record := commissioner.Record{
		CommandVersion: commissioner.DurableCommandVersion,
		Command:        prepared,
		Principal:      principal,
		Role:           "commissioner",
		Gravity:        definition.Gravity,
		Canonical:      canonical,
		Receipt:        receipt,
	}
	hash := sha256.Sum256([]byte(canonical))
	event := LeagueEvent{
		ID:            entry,
		League:        prepared.League,
		Stream:        commissioner.Stream,
		EffectiveAt:   now,
		RecordedAt:    now,
		Actor:         principal,
		Scope:         prepared.Visibility,
		Kind:          prepared.Command,
		Payload:       EventPayload{Version: eventPayloadVersion, Commissioner: &record},
		InputHash:     hex.EncodeToString(hash[:]),
		CorrelationID: correlationID,
	}
	tx, err := pools.BeginWrite(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := s.insertEvent(t.Context(), tx, event, expectedRev); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return receipt
}

func TestRetriedReceiptEarliestMatchAndTransferCompatibility(t *testing.T) {
	t.Parallel()

	t.Run("bare before scoped returns earliest", func(t *testing.T) {
		t.Parallel()
		s, _, pools := newStore(t)
		if _, err := s.ExecuteCommissioner(t.Context(), createCommand(), "creator", nil); err != nil {
			t.Fatal(err)
		}
		cmd := peopleCommand("commish.franchise.edit", commissioner.RawPeople{Franchise: "franchise.01", Name: "Falcons", Abbreviation: "FAL"}, 1)
		cmd.Request = "bare-before-scoped"
		bareReceipt, err := s.ExecuteCommissioner(t.Context(), cmd, "creator", nil)
		if err != nil {
			t.Fatal(err)
		}
		scopedReceipt := insertDirectCommissionerEvent(t, s, pools, cmd, "creator", "act.scoped-rev3", recipientRequestKey("creator", cmd.Request), 2)

		ctx := commissioner.WithRecipient(t.Context(), "creator", s.now().UTC())
		records, err := s.nativeRecords(t.Context(), "native.test")
		if err != nil {
			t.Fatal(err)
		}
		tx, err := pools.Read().BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		if got, ok, err := retriedReceipt(ctx, tx, cmd, "creator", records); err != nil || !ok || got != bareReceipt {
			t.Fatalf("retriedReceipt bare+scoped: got=%+v ok=%v err=%v; want rev 2 %+v (not rev 3 %+v)", got, ok, err, bareReceipt, scopedReceipt)
		}
		_ = tx.Rollback()

		retry, err := s.ExecuteCommissioner(ctx, cmd, "creator", nil)
		if err != nil || retry.Entry != bareReceipt.Entry || retry.Entry == scopedReceipt.Entry {
			t.Fatalf("ExecuteCommissioner bare+scoped: got=%+v err=%v; want entry=%s", retry, err, bareReceipt.Entry)
		}
		if events, err := s.Events(t.Context(), "native.test", commissioner.Stream, 0); err != nil || len(events) != 3 {
			t.Fatalf("retry appended duplicate: len=%d err=%v", len(events), err)
		}
	})

	t.Run("earlier alias scoped row and later account bare row", func(t *testing.T) {
		t.Parallel()
		s, _, pools := newStore(t)
		if _, err := s.ExecuteCommissioner(t.Context(), createCommand(), "legacy-owner", nil); err != nil {
			t.Fatal(err)
		}
		now := s.now().UTC()
		legacyCtx := commissioner.WithRecipient(t.Context(), "legacy-owner", now)
		ledger, err := s.CommissionerLedger(legacyCtx, "native.test", "legacy-owner", nil)
		if err != nil {
			t.Fatal(err)
		}
		cmd := peopleCommand("commish.franchise.edit", commissioner.RawPeople{Franchise: "franchise.01", Name: "Hawks", Abbreviation: "HWK"}, ledger.Revision)
		cmd.Request = "alias-before-account"
		orig, err := s.ExecuteCommissioner(legacyCtx, cmd, "legacy-owner", nil)
		if err != nil {
			t.Fatal(err)
		}
		const account = "acct.12345678-1234-4234-8234-123456789abc"
		later := insertDirectCommissionerEvent(t, s, pools, cmd, account, "act.acct-bare-rev3", cmd.Request, 2)

		acctCtx := commissioner.WithRecipient(aliasContext(t, "native.test", account, "legacy-owner"), account, now)
		records, err := s.nativeRecords(acctCtx, "native.test")
		if err != nil {
			t.Fatal(err)
		}
		tx, err := pools.Read().BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		if got, ok, err := retriedReceipt(acctCtx, tx, cmd, account, records); err != nil || !ok || got.Revision != 2 || got.Entry != orig.Entry {
			t.Fatalf("retriedReceipt alias+bare: got=%+v ok=%v err=%v; want rev 2 entry=%s (not %s)", got, ok, err, orig.Entry, later.Entry)
		}
		_ = tx.Rollback()

		retry, err := s.ExecuteCommissioner(acctCtx, cmd, account, nil)
		if err != nil || retry.Entry != orig.Entry || retry.Entry == later.Entry {
			t.Fatalf("ExecuteCommissioner alias+bare: got=%+v err=%v; want entry=%s", retry, err, orig.Entry)
		}
		if events, err := s.Events(t.Context(), "native.test", commissioner.Stream, 0); err != nil || len(events) != 3 {
			t.Fatalf("retry appended duplicate: len=%d err=%v", len(events), err)
		}
	})

	t.Run("custom transfer correlation ID", func(t *testing.T) {
		t.Parallel()
		s, _, pools := newStore(t)
		if _, err := s.ExecuteCommissioner(t.Context(), createCommand(), "creator", nil); err != nil {
			t.Fatal(err)
		}
		cmd := peopleCommand("commish.franchise.edit", commissioner.RawPeople{Franchise: "franchise.01", Name: "Bears", Abbreviation: "CHI"}, 1)
		cmd.Request = "transfer-req"
		transferReceipt := insertDirectCommissionerEvent(t, s, pools, cmd, "creator", "act.transfer-rev2", "custom-transfer-corr", 1)

		retry, err := s.ExecuteCommissioner(t.Context(), cmd, "creator", nil)
		if err != nil || retry != transferReceipt {
			t.Fatalf("ExecuteCommissioner custom transfer retry: got=%+v err=%v; want %+v", retry, err, transferReceipt)
		}
		if events, err := s.Events(t.Context(), "native.test", commissioner.Stream, 0); err != nil || len(events) != 2 {
			t.Fatalf("transfer retry appended duplicate: len=%d err=%v", len(events), err)
		}

		tx, err := pools.Read().BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		records, err := s.transactionRecords(t.Context(), tx, "native.test")
		if err != nil {
			t.Fatal(err)
		}
		prepared, _, err := preparedCommand(cmd, "creator", true)
		if err != nil {
			t.Fatal(err)
		}
		_, checkedRetry, err := s.checkCommissionerCommand(t.Context(), tx, prepared, "creator", nil, records, appendFacts{}, s.now().UTC())
		if err != nil || checkedRetry == nil || *checkedRetry != transferReceipt {
			t.Fatalf("checkCommissionerCommand custom transfer retry: retry=%+v err=%v; want %+v", checkedRetry, err, transferReceipt)
		}
	})

	t.Run("local request colliding with another principal scoped row", func(t *testing.T) {
		t.Parallel()
		s, _, _ := newStore(t)
		if _, err := s.ExecuteCommissioner(t.Context(), createCommand(), "creator", nil); err != nil {
			t.Fatal(err)
		}
		executePeople(t, s, "creator", "commish.role.grant", commissioner.RawPeople{Principal: "owner-1", Role: governance.CoCommissioner}, 1)
		executePeople(t, s, "creator", "commish.role.grant", commissioner.RawPeople{Principal: "owner-2", Role: governance.CoCommissioner}, 2)

		ctx1 := commissioner.WithRecipient(t.Context(), "owner-1", s.now().UTC())
		ledger1, err := s.CommissionerLedger(ctx1, "native.test", "owner-1", nil)
		if err != nil {
			t.Fatal(err)
		}
		cmd1 := peopleCommand("commish.franchise.edit", commissioner.RawPeople{Franchise: "franchise.01", Name: "Falcons", Abbreviation: "FAL"}, ledger1.Revision)
		cmd1.Request = "local-vs-scoped-collision"
		if _, err := s.ExecuteCommissioner(ctx1, cmd1, "owner-1", nil); err != nil {
			t.Fatal(err)
		}

		cmd2 := peopleCommand("commish.franchise.edit", commissioner.RawPeople{Franchise: "franchise.02", Name: "Ravens", Abbreviation: "RAV"}, 4)
		cmd2.Request = "local-vs-scoped-collision"
		var refusal *commissioner.Refusal
		if _, err := s.ExecuteCommissioner(t.Context(), cmd2, "owner-2", nil); !errors.As(err, &refusal) ||
			!strings.Contains(err.Error(), "this request was already used for a different change") {
			t.Fatalf("expected request reuse refusal, got %v", err)
		}
		if events, err := s.Events(t.Context(), "native.test", commissioner.Stream, 0); err != nil || len(events) != 4 {
			t.Fatalf("collision appended event: len=%d err=%v", len(events), err)
		}
	})
}
