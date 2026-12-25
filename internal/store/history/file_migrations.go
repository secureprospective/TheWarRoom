package history

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/secureprospective/TheWarRoom/internal/db"
)

// League numbering continues from the last combined schema so older servers still refuse
// future league files. Only the league's own steps follow this baseline.
const leagueMigrationBase = 13

func LeagueSchemaVersion() int    { return leagueMigrationBase + len(leagueMigrations()) }
func ReferenceSchemaVersion() int { return len(referenceMigrations()) }

func leagueMigrations() []db.Migration {
	return []db.Migration{createLeagueFile, addLeagueIdentity, createPrivateEntries}
}
func referenceMigrations() []db.Migration {
	return []db.Migration{createReferenceFile, addMFLMirrorPlayers, addReferenceReadIndexes}
}

func addMFLMirrorPlayers(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS mfl_mirror_players (
 season INTEGER PRIMARY KEY, fetched_at TEXT NOT NULL, body TEXT NOT NULL)`); err != nil {
		return fmt.Errorf("create mfl_mirror_players: %w", err)
	}
	return nil
}

func addReferenceReadIndexes(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `
CREATE INDEX IF NOT EXISTS fetch_log_url ON fetch_log(url, status, fetched_at, fetch_id);
CREATE INDEX IF NOT EXISTS live_board_evidence ON live_board(evidence_id);`); err != nil {
		return fmt.Errorf("create reference read indexes: %w", err)
	}
	return nil
}

func createLeagueFile(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, eventsDDL+appendOnlyDDL("league_event")); err != nil {
		return fmt.Errorf("create league events: %w", err)
	}
	for _, step := range []db.Migration{guardLeagueJSON, addClosedBooks, initializeLedgerAudit,
		addInactiveImports, addTransferAuthority, db.CreateServerRelease, db.CreateLeagueRecovery, db.CreateLeagueOwnership} {
		if err := step(ctx, tx); err != nil {
			return err
		}
	}
	return nil
}

func createPrivateEntries(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `CREATE TABLE private_entries (
 franchise_id TEXT NOT NULL, mine TEXT NOT NULL, kind TEXT NOT NULL, entity TEXT NOT NULL,
 entity_id TEXT NOT NULL, text TEXT NOT NULL, at TEXT NOT NULL, ordinal INTEGER NOT NULL,
 PRIMARY KEY (franchise_id, mine, kind, entity, entity_id, at), CHECK (franchise_id = mine));
 CREATE INDEX private_entries_franchise_kind ON private_entries(franchise_id, kind);
 CREATE UNIQUE INDEX private_entries_marker ON private_entries(franchise_id, mine, kind, entity, entity_id)
 WHERE kind != 'note';`); err != nil {
		return fmt.Errorf("create private entries: %w", err)
	}
	return nil
}

func guardLeagueJSON(ctx context.Context, tx *sql.Tx) error {
	if err := db.GuardJSON(ctx, tx, db.JSONColumn{Table: "league_event", Column: "payload", Versioned: true}); err != nil {
		return fmt.Errorf("guard league payload: %w", err)
	}
	return nil
}

func createReferenceFile(ctx context.Context, tx *sql.Tx) error {
	var ddl strings.Builder
	ddl.WriteString(historyDDL)
	ddl.WriteString(registryDDL)
	ddl.WriteString(quarantineDDL)
	ddl.WriteString(featureViewsDDL())
	for _, table := range appendOnly() {
		if table != "league_event" {
			ddl.WriteString(appendOnlyDDL(table))
		}
	}
	for _, table := range []string{"quarantine_model_runs", "quarantine_model_scores"} {
		ddl.WriteString(appendOnlyDDL(table))
	}
	if _, err := tx.ExecContext(ctx, ddl.String()); err != nil {
		return fmt.Errorf("create reference schema: %w", err)
	}
	for _, step := range []db.Migration{db.CreateReferenceIdentity, guardReferenceJSON, db.GuardPlayerEvidence,
		db.CreatePlayerRecord, db.AddPlayerCareer, addLiveEvidence, db.CreateServerRelease} {
		if err := step(ctx, tx); err != nil {
			return err
		}
	}
	return nil
}
