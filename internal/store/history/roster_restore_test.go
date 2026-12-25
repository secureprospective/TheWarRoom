package history

import (
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/domain"
)

func seededRecoveryStore(t *testing.T) (*Store, commissioner.RawCommand) {
	t.Helper()
	s, _, _ := newStore(t)
	if _, err := s.ExecuteCommissioner(t.Context(), importedLegacy(0), "creator", nil); err != nil {
		t.Fatal(err)
	}
	seed := heldSeedCommand(t)
	if _, err := s.ExecuteCommissioner(t.Context(), seed, "creator", nil); err != nil {
		t.Fatal(err)
	}
	return s, seed
}

func TestRosterRestorePointCapturesExactContractsWithoutHistory(t *testing.T) {
	t.Parallel()
	s, seed := seededRecoveryStore(t)
	point, err := s.RosterRestorePoint(t.Context(), seed.League)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(point.Snapshot.Players, seed.Args.Native.Players) ||
		!reflect.DeepEqual(point.Snapshot.Franchises, seed.Args.Native.Franchises) ||
		!reflect.DeepEqual(point.Snapshot.Adjustments, seed.Args.Native.Adjustments) || point.Revision != 2 {
		t.Fatalf("rosters or exact-cent contracts changed: %+v", point)
	}
	if len(point.Snapshot.Picks) != 0 || point.Validate() != nil {
		t.Fatal("restore point requires draft history")
	}
	if _, err := s.ExecuteCommissioner(t.Context(), seed, "creator", nil); err != nil {
		t.Fatal(err)
	}
	var logs int
	if err := s.pools.Read().QueryRowContext(t.Context(), `SELECT count(*) FROM league_recovery_log WHERE league=?`, seed.League).Scan(&logs); err != nil || logs != 1 {
		t.Fatalf("retry wrote duplicate recovery log: count=%d err=%v", logs, err)
	}
	for _, query := range []string{`UPDATE league_recovery_log SET message='changed'`, `DELETE FROM league_recovery_log`} {
		if _, err := s.pools.Write().ExecContext(t.Context(), query); err == nil {
			t.Fatal("recovery log was rewritten")
		}
	}
}

func TestRosterRestorePointFailureRollsBackLedgerAndAudit(t *testing.T) {
	t.Parallel()
	for _, table := range []string{"league_roster_restore", "league_recovery_log"} {
		t.Run(table, func(t *testing.T) {
			s, _, _ := newStore(t)
			if _, err := s.ExecuteCommissioner(t.Context(), importedLegacy(0), "creator", nil); err != nil {
				t.Fatal(err)
			}
			before, err := s.VerifyAudit(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.pools.Write().ExecContext(t.Context(), `CREATE TRIGGER reject_recovery BEFORE INSERT ON `+table+` BEGIN SELECT RAISE(ABORT,'restore storage unavailable'); END`); err != nil {
				t.Fatal(err)
			}
			seed := heldSeedCommand(t)
			if _, err := s.ExecuteCommissioner(t.Context(), seed, "creator", nil); err == nil {
				t.Fatal("league change acknowledged without its restore point")
			}
			after, err := s.VerifyAudit(t.Context())
			if err != nil || before != after {
				t.Fatalf("failed restore capture changed ledger audit: %+v %+v %v", before, after, err)
			}
			if _, err := s.RosterRestorePoint(t.Context(), seed.League); !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("partial restore point survived rollback: %v", err)
			}
			assets, err := s.NativeAssets(t.Context(), seed.League)
			if err != nil || assets.Seeded {
				t.Fatalf("failed capture left seeded league: %+v %v", assets, err)
			}
		})
	}
}

func TestRosterRestoreMigrationBackfillsWithoutChangingEventBytes(t *testing.T) {
	t.Parallel()
	s, seed := seededRecoveryStore(t)
	before := historyJSON(t, s.pools.Read(), `SELECT json_group_array(payload) FROM (SELECT payload FROM league_event ORDER BY revision)`)
	if _, err := s.pools.Write().ExecContext(t.Context(), `DROP TABLE league_roster_restore; DROP TABLE league_recovery_log`); err != nil {
		t.Fatal(err)
	}
	tx, err := s.pools.BeginWrite(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := addRosterRestorePoints(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	point, err := s.RosterRestorePoint(t.Context(), seed.League)
	if err != nil || !reflect.DeepEqual(point.Snapshot.Players, seed.Args.Native.Players) {
		t.Fatalf("legacy contracts not backfilled: %+v %v", point, err)
	}
	if after := historyJSON(t, s.pools.Read(), `SELECT json_group_array(payload) FROM (SELECT payload FROM league_event ORDER BY revision)`); before != after {
		t.Fatal("migration changed original ledger bytes")
	}
}

func TestRosterRestorePointRejectsStoredIdentityMismatch(t *testing.T) {
	t.Parallel()
	for _, mutation := range []string{
		`json_set(payload,'$.revision',999)`,
		`json_set(payload,'$.league','native.other')`,
		`json_set(payload,'$.snapshot.players[0].salaryCents',-1)`,
	} {
		t.Run(mutation, func(t *testing.T) {
			t.Parallel()
			s, seed := seededRecoveryStore(t)
			if _, err := s.pools.Write().ExecContext(t.Context(), `UPDATE league_roster_restore SET payload=`+mutation); err != nil {
				t.Fatal(err)
			}
			if _, err := s.RosterRestorePoint(t.Context(), seed.League); err == nil {
				t.Fatal("corrupt restore point accepted")
			}
		})
	}
}

func TestRosterRestoreTracksContractChangeAndReversal(t *testing.T) {
	t.Parallel()
	s, seed := seededRecoveryStore(t)
	years, salary := 4, domain.Money(123456789)
	edit := commissioner.RawCommand{League: seed.League, Command: commissioner.ContractEdit,
		Args:     commissioner.RawArgs{Override: &commissioner.RawNativeOverride{Player: "0099", Years: &years, Salary: &salary}},
		Expected: 2, Request: "edit-contract", Reason: "Correct the recorded contract", Effective: "now", Visibility: "league"}
	receipt, err := s.ExecuteCommissioner(t.Context(), edit, "creator", nil)
	if err != nil {
		t.Fatal(err)
	}
	point, err := s.RosterRestorePoint(t.Context(), seed.League)
	if err != nil || point.Revision != receipt.Revision || point.Snapshot.Players[0].Salary != salary {
		t.Fatalf("changed contract not captured: %+v %v", point, err)
	}
	assets, err := s.NativeAssets(t.Context(), seed.League)
	if err != nil || !reflect.DeepEqual(point.Snapshot.Players, assets.Snapshot.Players) {
		t.Fatalf("point differs from league: %v", err)
	}
	if _, err := s.ExecuteCommissioner(t.Context(), reverseCommand(receipt.Entry, 3, "undo-contract"), "creator", nil); err != nil {
		t.Fatal(err)
	}
	point, err = s.RosterRestorePoint(t.Context(), seed.League)
	if err != nil || point.Revision != 4 || !reflect.DeepEqual(point.Snapshot.Players, seed.Args.Native.Players) {
		t.Fatalf("reversal not captured: %+v %v", point, err)
	}
}

func TestInactiveTransferKeepsRosterRestorePointWithoutActivatingLeague(t *testing.T) {
	t.Parallel()
	source, seed := seededRecoveryStore(t)
	events, blobs, _, err := source.CaptureTransfer(t.Context(), seed.League, nil)
	if err != nil {
		t.Fatal(err)
	}
	target, _, _ := newStore(t)
	receipt := ImportReceipt{League: seed.League, SourceEpoch: "source-generation", Content: "checked-document"}
	if _, err := target.StageTransfer(t.Context(), receipt, []byte("checked-document"), events, blobs, nil); err != nil {
		t.Fatal(err)
	}
	point, err := target.RosterRestorePoint(t.Context(), seed.League)
	if err != nil || !reflect.DeepEqual(point.Snapshot.Players, seed.Args.Native.Players) {
		t.Fatalf("inactive import lost recovery data: %+v %v", point, err)
	}
	event := eventFixture("forbidden-import-append")
	event.League, event.Stream = seed.League, "recovery-test"
	if _, err := target.AppendEvent(t.Context(), event, 0); err == nil {
		t.Fatal("recovery capture activated an inactive import")
	}
}

func TestRosterRestoreSkipsInvariantAndCapturesMutators(t *testing.T) {
	t.Parallel()
	s, seed := seededRecoveryStore(t)
	before, err := s.RosterRestorePoint(t.Context(), seed.League)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pools.Write().ExecContext(t.Context(), `CREATE TRIGGER block_restore_writes BEFORE DELETE ON player_ownership BEGIN SELECT RAISE(ABORT,'restore replay ran'); END`); err != nil {
		t.Fatal(err)
	}
	invariants := []commissioner.RawCommand{
		{League: seed.League, Command: commissioner.RulesSet,
			Args:     commissioner.RawArgs{Field: "cap.amount", Value: []byte("25000000000000")},
			Expected: 2, Request: "inv-rule", Reason: "Rule change", Effective: "now", Visibility: "league"},
		{League: seed.League, Command: commissioner.NotePost,
			Args:     commissioner.RawArgs{Note: &commissioner.RawNote{Text: "Invariant note"}},
			Expected: 3, Request: "inv-note", Reason: "Post note", Effective: "now", Visibility: "league"},
		{League: seed.League, Command: commissioner.NoticePublish,
			Args:     commissioner.RawArgs{Note: &commissioner.RawNote{Text: "Invariant notice"}},
			Expected: 4, Request: "inv-notice", Reason: "Post notice", Effective: "now", Visibility: "league"},
	}
	for _, cmd := range invariants {
		if _, err := s.ExecuteCommissioner(t.Context(), cmd, "creator", nil); err != nil {
			t.Fatalf("invariant command %s triggered restore capture: %v", cmd.Command, err)
		}
	}
	after, err := s.RosterRestorePoint(t.Context(), seed.League)
	if err != nil || !reflect.DeepEqual(after.Snapshot, before.Snapshot) {
		t.Fatalf("invariant commands changed restore snapshot: %v", err)
	}
	years, salary := 3, domain.Money(99999999)
	mutators := []commissioner.RawCommand{
		{League: seed.League, Command: commissioner.ContractEdit,
			Args:     commissioner.RawArgs{Override: &commissioner.RawNativeOverride{Player: "0099", Years: &years, Salary: &salary}},
			Expected: 5, Request: "mut-contract", Reason: "Edit contract", Effective: "now", Visibility: "league"},
		{League: seed.League, Command: commissioner.RulesSet,
			Args:     commissioner.RawArgs{Field: "league.teams", Value: []byte("2")},
			Expected: 5, Request: "mut-teams", Reason: "Resize teams", Effective: "now", Visibility: "league"},
	}
	for _, cmd := range mutators {
		if _, err := s.ExecuteCommissioner(t.Context(), cmd, "creator", nil); err == nil {
			t.Fatalf("mutating command %s (%s) bypassed restore capture", cmd.Command, cmd.Args.Field)
		}
	}
	if _, err := s.pools.Write().ExecContext(t.Context(), `DROP TRIGGER block_restore_writes`); err != nil {
		t.Fatal(err)
	}
	edit := mutators[0]
	receipt, err := s.ExecuteCommissioner(t.Context(), edit, "creator", nil)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := s.RosterRestorePoint(t.Context(), seed.League)
	if err != nil || updated.Revision != receipt.Revision || updated.Snapshot.Players[0].Salary != salary {
		t.Fatalf("mutating command did not update restore point: %+v %v", updated, err)
	}
}

func TestRosterRestoreRefreshesIdentitiesAfterLinkPlayerIDsWithoutReplay(t *testing.T) {
	t.Parallel()
	s, seed := seededRecoveryStore(t)
	seededPlayerID := seed.Args.Native.Players[0].ID
	if _, err := s.LinkPlayerIDs(t.Context(), "alpha", []PlayerIDLink{{
		IDType:   "gsis",
		IDValue:  "00-0099999",
		PlayerID: seededPlayerID,
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pools.Write().ExecContext(t.Context(), `CREATE TRIGGER block_restore_writes BEFORE DELETE ON player_ownership BEGIN SELECT RAISE(ABORT,'restore replay ran'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExecuteCommissioner(t.Context(), commissioner.RawCommand{
		League:     seed.League,
		Command:    commissioner.RulesSet,
		Args:       commissioner.RawArgs{Field: "cap.amount", Value: []byte("25000000000000")},
		Expected:   2,
		Request:    "inv-rule-refresh",
		Reason:     "Rule change",
		Effective:  "now",
		Visibility: "league",
	}, "creator", nil); err != nil {
		t.Fatal(err)
	}
	ref := freshReference(t)
	recovery, err := RecoverLeagueIdentities(t.Context(), s.pools, ref)
	if err != nil {
		t.Fatal(err)
	}
	if recovery.Installed == 0 || len(recovery.Conflicts) != 0 {
		t.Fatalf("unexpected recovery result: %+v", recovery)
	}
	var linked int
	if err := ref.Read().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM player_external_id WHERE provider='gsis' AND value='00-0099999'`).Scan(&linked); err != nil || linked != 1 {
		t.Fatalf("linked gsis id missing from recovered reference: count=%d err=%v", linked, err)
	}
	if _, err := s.pools.Write().ExecContext(t.Context(), `CREATE TRIGGER block_restore_save BEFORE UPDATE ON league_roster_restore BEGIN SELECT RAISE(ABORT,'restore point rewritten'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExecuteCommissioner(t.Context(), commissioner.RawCommand{
		League:     seed.League,
		Command:    commissioner.RulesSet,
		Args:       commissioner.RawArgs{Field: "cap.amount", Value: []byte("26000000000000")},
		Expected:   3,
		Request:    "inv-rule-cached",
		Reason:     "Rule change cached",
		Effective:  "now",
		Visibility: "league",
	}, "creator", nil); err != nil {
		t.Fatalf("second invariant command rewrote restore point instead of hitting stamp cache: %v", err)
	}
}

func TestRosterRestoreSkipVerificationHook(t *testing.T) {
	t.Setenv("TWR_VERIFY_RESTORE_SKIP", "1")
	s, seed := seededRecoveryStore(t)
	if !s.verifyRestoreSkip {
		t.Fatal("expected verifyRestoreSkip enabled when TWR_VERIFY_RESTORE_SKIP=1")
	}
	invariants := []commissioner.RawCommand{
		{League: seed.League, Command: commissioner.RulesSet,
			Args:     commissioner.RawArgs{Field: "cap.amount", Value: []byte("25000000000000")},
			Expected: 2, Request: "hook-rule", Reason: "Rule change", Effective: "now", Visibility: "league"},
		{League: seed.League, Command: commissioner.NotePost,
			Args:     commissioner.RawArgs{Note: &commissioner.RawNote{Text: "Hook note"}},
			Expected: 3, Request: "hook-note", Reason: "Post note", Effective: "now", Visibility: "league"},
		{League: seed.League, Command: commissioner.NoticePublish,
			Args:     commissioner.RawArgs{Note: &commissioner.RawNote{Text: "Hook notice"}},
			Expected: 4, Request: "hook-notice", Reason: "Post notice", Effective: "now", Visibility: "league"},
		{League: seed.League, Command: "commish.seat.replace",
			Args:     commissioner.RawArgs{People: &commissioner.RawPeople{Franchise: "franchise.01", Principal: "owner.one"}},
			Expected: 5, Request: "hook-seat", Reason: "Seat owner", Effective: "now", Visibility: "league"},
	}
	for _, cmd := range invariants {
		if _, err := s.ExecuteCommissioner(t.Context(), cmd, "creator", nil); err != nil {
			t.Fatalf("invariant command %s failed restore skip verification: %v", cmd.Command, err)
		}
	}

	records, err := s.nativeRecords(t.Context(), seed.League)
	if err != nil {
		t.Fatal(err)
	}
	years, salary := 3, domain.Money(99999999)
	edit := commissioner.RawCommand{League: seed.League, Command: commissioner.ContractEdit,
		Args:     commissioner.RawArgs{Override: &commissioner.RawNativeOverride{Player: "0099", Years: &years, Salary: &salary}},
		Expected: int64(len(records)), Request: "hook-mut-contract", Reason: "Edit contract", Effective: "now", Visibility: "league"}
	prepared, canonical, err := preparedCommand(edit, "creator", true)
	if err != nil {
		t.Fatal(err)
	}
	rec := commissioner.Record{
		CommandVersion: commissioner.DurableCommandVersion,
		Command:        prepared,
		Principal:      "creator",
		Role:           "commissioner",
		Gravity:        "G3",
		Canonical:      canonical,
		Receipt: commissioner.Receipt{
			Entry:      "act.hook-mut-contract",
			League:     seed.League,
			Revision:   int64(len(records)) + 1,
			RecordedAt: s.now().UTC(),
			Message:    "Recorded in the league ledger.",
		},
	}
	tx, err := s.pools.BeginWrite(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	err = verifySkippedRosterRestore(t.Context(), tx, prepared, append(records, rec))
	if err == nil || !strings.Contains(err.Error(), "would have changed") {
		t.Fatalf("expected verifySkippedRosterRestore to reject mutating ContractEdit, got: %v", err)
	}
}
