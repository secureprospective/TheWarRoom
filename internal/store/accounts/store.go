// Package accounts persists credentials in the server-owned SQLite pool, never the league ledger.
package accounts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	identity "github.com/secureprospective/TheWarRoom/internal/accounts"
	"github.com/secureprospective/TheWarRoom/internal/db"
)

// FenceScope names the leagues whose in-flight writers must drain after a sign-in withdrawal commits.
type FenceScope struct {
	All        bool
	Leagues    []string
	Principals []string
}

type Store struct {
	pools *db.Pools
	now   func() time.Time
	// server marks the hosted server's own sign-in file, versioned by its user_version. A shared
	// desktop file keeps the accounts list under schema_version, because history owns user_version there.
	server bool
	// fence, when set, reserves affected league writers in league order before a credential-withdrawing
	// sign-in write commits, so any error leaves sign-in state unchanged.
	fence func(context.Context, FenceScope) (func(), error)
}

// SetCommitFence installs the pre-commit league writer reservation; the desktop's shared file needs none.
func (s *Store) SetCommitFence(fence func(context.Context, FenceScope) (func(), error)) {
	s.fence = fence
}

func (s *Store) fenced(ctx context.Context, scope FenceScope) (func(), error) {
	if s.fence == nil {
		return func() {}, nil
	}
	release, err := s.fence(ctx, scope)
	if err != nil {
		return nil, fmt.Errorf("accounts: wait for league writes: %w", err)
	}
	return release, nil
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func accountPrincipalsRead(ctx context.Context, q queryer, accountIDs ...string) ([]string, error) {
	var principals []string
	for _, id := range accountIDs {
		principals = append(principals, "acct."+id)
		aliases, err := readAccountAliases(ctx, q, id)
		if err != nil {
			return nil, err
		}
		principals = append(principals, aliases...)
	}
	slices.Sort(principals)
	return slices.Compact(principals), nil
}

func accountPrincipalsTx(ctx context.Context, tx *sql.Tx, accountIDs ...string) ([]string, error) {
	return accountPrincipalsRead(ctx, tx, accountIDs...)
}

func readAccountAliases(ctx context.Context, q queryer, accountID string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT alias FROM account_aliases WHERE account_id = ? ORDER BY alias`, accountID)
	if err != nil {
		return nil, fmt.Errorf("accounts: read linked aliases: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var aliases []string
	for rows.Next() {
		var alias string
		if err := rows.Scan(&alias); err != nil {
			return nil, fmt.Errorf("accounts: scan linked alias: %w", err)
		}
		aliases = append(aliases, alias)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("accounts: read linked aliases: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("accounts: close linked aliases: %w", err)
	}
	return aliases, nil
}

func principalsCovered(covered, current []string) bool {
	for _, p := range current {
		if !slices.Contains(covered, p) {
			return false
		}
	}
	return true
}

func (s *Store) withPrincipalsFence(ctx context.Context, readPrincipals func() ([]string, error),
	body func(tx *sql.Tx, covered []string) (bool, error)) error {
	for range 2 {
		principals, err := readPrincipals()
		if err != nil {
			return err
		}
		release, err := s.fenced(ctx, FenceScope{Principals: principals})
		if err != nil {
			return err
		}
		retry, err := s.runPrincipalsTx(ctx, principals, body)
		release()
		if !retry {
			return err
		}
	}
	return fmt.Errorf("accounts: concurrent identity link prevented writer reservation; try again")
}

func (s *Store) runPrincipalsTx(ctx context.Context, covered []string,
	body func(tx *sql.Tx, covered []string) (bool, error)) (bool, error) {
	tx, err := s.pools.BeginWrite(ctx)
	if err != nil {
		return false, fmt.Errorf("accounts: begin fenced write: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	retry, err := body(tx, covered)
	if err != nil || retry {
		return retry, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("accounts: commit fenced write: %w", err)
	}
	return false, nil
}

func New(pools *db.Pools) *Store { return &Store{pools: pools, now: time.Now} }

// AccountExists reports whether the immutable account identity is in the sign-in store.
func (s *Store) AccountExists(ctx context.Context, id string) (bool, error) {
	var exists bool
	if err := s.pools.Read().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM accounts WHERE id = ?)`, id).Scan(&exists); err != nil {
		return false, fmt.Errorf("accounts: check identity: %w", err)
	}
	return exists, nil
}

// SetClock configures the server clock before serving requests.
func (s *Store) SetClock(now func() time.Time) { s.now = now }

func createAccounts(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS accounts (
 id TEXT PRIMARY KEY NOT NULL,
 username TEXT NOT NULL UNIQUE,
 password_hash TEXT NOT NULL
) STRICT;
CREATE TRIGGER IF NOT EXISTS accounts_identity_immutable
 BEFORE UPDATE OF id, username ON accounts
 BEGIN SELECT RAISE(ABORT, 'account identity is immutable'); END;
CREATE TRIGGER IF NOT EXISTS accounts_no_delete
 BEFORE DELETE ON accounts
 BEGIN SELECT RAISE(ABORT, 'accounts cannot be deleted'); END;
CREATE TABLE IF NOT EXISTS account_enrollments (
 code_hash TEXT PRIMARY KEY NOT NULL CHECK(length(code_hash) = 64),
 username TEXT NOT NULL,
 league TEXT NOT NULL,
 issuer TEXT NOT NULL,
 issued_at INTEGER NOT NULL,
 expires_at INTEGER NOT NULL,
 redeemed_account TEXT REFERENCES accounts(id),
 CHECK(expires_at > issued_at)
) STRICT;
CREATE TABLE IF NOT EXISTS account_totp (
 account_id TEXT PRIMARY KEY NOT NULL REFERENCES accounts(id),
 sealed_seed BLOB NOT NULL CHECK(length(sealed_seed) = 48),
 pending_until INTEGER NOT NULL,
 confirmed INTEGER NOT NULL DEFAULT 0 CHECK(confirmed IN (0, 1)),
 last_counter INTEGER NOT NULL DEFAULT -1,
 proof_hash TEXT NOT NULL DEFAULT '',
 authenticated_at INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE TABLE IF NOT EXISTS account_recovery_codes (
 account_id TEXT NOT NULL REFERENCES accounts(id),
 code_hash TEXT NOT NULL CHECK(length(code_hash) = 64),
 PRIMARY KEY(account_id, code_hash)
) STRICT;
CREATE TABLE IF NOT EXISTS account_auth_generation (
 account_id TEXT PRIMARY KEY NOT NULL REFERENCES accounts(id),
 generation INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE TABLE IF NOT EXISTS account_security_audit (
 sequence INTEGER PRIMARY KEY,
 account_id TEXT NOT NULL REFERENCES accounts(id),
 operation TEXT NOT NULL,
 reason TEXT NOT NULL,
 occurred_at INTEGER NOT NULL
) STRICT;`)
	if err != nil {
		return fmt.Errorf("accounts: initialize schema: %w", err)
	}
	return nil
}

// SchemaName keys the accounts migration list in schema_version. The shared file's user_version
// belongs to history; this list carries its own version so it can move to its own file unchanged.
const SchemaName = "accounts"

// SchemaVersion is the newest accounts migration this build can read.
func SchemaVersion() int { return len(migrations()) }

// migrations is append-only. v1 adopts the tables earlier builds created at runtime: every
// statement is IF NOT EXISTS, so a file already holding them keeps its rows.
func migrations() []db.Migration {
	return []db.Migration{adoptAccounts}
}

func adoptAccounts(ctx context.Context, tx *sql.Tx) error {
	for _, step := range []db.Migration{createAccounts, createSessions, createAliases, createTokens, createJoin} {
		if err := step(ctx, tx); err != nil {
			return err
		}
	}
	return nil
}

// Initialize migrates the accounts schema, then verifies (or first adopts) the security audit chain.
func (s *Store) Initialize(ctx context.Context) error {
	if s.server {
		if err := PrepareServerFile(ctx, s.pools); err != nil {
			return err
		}
	} else if err := s.pools.MigrateSchema(ctx, SchemaName, migrations()...); err != nil {
		return fmt.Errorf("accounts: %w", err)
	}
	return s.initializeAudit(ctx)
}

// Insert serializes uniqueness and first-account bootstrap at the single writer.
func (s *Store) Insert(ctx context.Context, credential identity.Credential, onlyIfEmpty bool) error {
	if err := credential.Validate(); err != nil {
		return fmt.Errorf("accounts: insert: %w", err)
	}
	result, err := s.pools.ExecWrite(ctx, func(tx *sql.Tx) (sql.Result, error) {
		return tx.ExecContext(ctx, `
INSERT INTO accounts(id, username, password_hash)
 SELECT ?, ?, ? WHERE NOT ? OR NOT EXISTS (SELECT 1 FROM accounts)
 ON CONFLICT(username) DO NOTHING`, credential.ID, credential.Username, credential.PasswordHash, onlyIfEmpty)
	})
	if err != nil {
		return fmt.Errorf("accounts: insert: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("accounts: insert result: %w", err)
	}
	if count == 0 {
		if onlyIfEmpty {
			return identity.ErrBootstrapClosed
		}
		return identity.ErrUsernameTaken
	}
	return nil
}

func (s *Store) Credential(ctx context.Context, username string) (identity.Credential, error) {
	var credential identity.Credential
	err := s.pools.Read().QueryRowContext(ctx,
		`SELECT id, username, password_hash FROM accounts WHERE username = ?`, username).
		Scan(&credential.ID, &credential.Username, &credential.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return identity.Credential{}, identity.ErrNotFound
	}
	if err != nil {
		return identity.Credential{}, fmt.Errorf("accounts: read credential: %w", err)
	}
	if err := credential.Validate(); err != nil {
		return identity.Credential{}, fmt.Errorf("accounts: stored credential: %w", err)
	}
	return credential, nil
}
