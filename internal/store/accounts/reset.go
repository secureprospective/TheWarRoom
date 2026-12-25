package accounts

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
	"unicode"

	identity "github.com/secureprospective/TheWarRoom/internal/accounts"
	"github.com/secureprospective/TheWarRoom/internal/governance"
)

// ResetSignIns is the operator-only incident port. A new auth epoch ends every device
// session, helper token and recent second-factor proof issued before it; passwords and
// authenticators are kept. Never expose it as a league command or an HTTP route.
func (s *Store) ResetSignIns(ctx context.Context, reason string) (int, error) {
	return s.resetAuth(ctx, reason, "sign_ins_reset", false)
}

// ResetAfterRestore runs on a restored copy before any listener opens. Besides the new
// epoch it removes what the copy may have revived: a printed recovery code or invitation
// used after the snapshot reads as unused in it, so every printed code and unredeemed
// invitation goes. Owners print new codes after signing in with password and authenticator.
func (s *Store) ResetAfterRestore(ctx context.Context, reason string) (int, error) {
	return s.resetAuth(ctx, reason, "restored_sign_ins_reset", true)
}

func (s *Store) resetAuth(ctx context.Context, reason, operation string, restored bool) (int, error) {
	if reason == "" || len(reason) > 256 || strings.IndexFunc(reason, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return 0, fmt.Errorf("accounts: a printable reason of up to 256 characters is required")
	}
	release, err := s.fenced(ctx, FenceScope{All: true})
	if err != nil {
		return 0, err
	}
	defer release()
	epoch, err := newAuthEpoch()
	if err != nil {
		return 0, err
	}
	tx, err := s.pools.BeginWrite(ctx)
	if err != nil {
		return 0, fmt.Errorf("accounts: begin sign-in reset: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	statements := []string{`UPDATE account_auth_epoch SET epoch = ? WHERE singleton = 1`,
		`UPDATE account_totp SET proof_hash = '', authenticated_at = 0`}
	if restored {
		statements = append(statements, `DELETE FROM account_recovery_codes`,
			`DELETE FROM account_enrollments WHERE redeemed_account IS NULL`)
	}
	for i, statement := range statements {
		args := []any{}
		if i == 0 {
			args = append(args, epoch)
		}
		if _, err := tx.ExecContext(ctx, statement, args...); err != nil {
			return 0, fmt.Errorf("accounts: reset sign-ins: %w", err)
		}
	}
	ids, err := accountIDs(ctx, tx)
	if err != nil {
		return 0, err
	}
	now := s.now().UTC().UnixNano()
	for _, id := range ids {
		if err := recoveryAudit(ctx, tx, id, operation, reason, now); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("accounts: commit sign-in reset: %w", err)
	}
	return len(ids), nil
}

// SignOutPrincipals signs out only the named accounts (a one-league restore signs out that league's
// owners): their sessions, helper tokens and authenticator proofs stop working; every other account is
// untouched. Each sign-out is recorded in the sign-in history. It returns how many accounts it reached.
func (s *Store) SignOutPrincipals(ctx context.Context, principals []string, reason string) (int, error) {
	if reason == "" || len(reason) > 256 || strings.IndexFunc(reason, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return 0, fmt.Errorf("accounts: a printable reason of up to 256 characters is required")
	}
	named := map[string]bool{}
	for _, p := range principals {
		named[p] = true
	}
	reached := 0
	err := s.withPrincipalsFence(ctx, func() ([]string, error) {
		ids, err := matchedAccountIDs(ctx, s.pools.Read(), named)
		if err != nil {
			return nil, err
		}
		resolved, err := accountPrincipalsRead(ctx, s.pools.Read(), ids...)
		if err != nil {
			return nil, err
		}
		return append(resolved, principals...), nil
	}, func(tx *sql.Tx, covered []string) (bool, error) {
		matchedIDs, err := matchedAccountIDs(ctx, tx, named)
		if err != nil {
			return false, err
		}
		current, err := accountPrincipalsTx(ctx, tx, matchedIDs...)
		if err != nil {
			return false, err
		}
		if !principalsCovered(covered, current) {
			return true, nil
		}
		now := s.now().UTC().UnixNano()
		for _, id := range matchedIDs {
			if err := signOutAccountTx(ctx, tx, id, reason, now); err != nil {
				return false, err
			}
		}
		reached = len(matchedIDs)
		return false, nil
	})
	if err != nil {
		return 0, err
	}
	return reached, nil
}

func matchedAccountIDs(ctx context.Context, q queryer, named map[string]bool) ([]string, error) {
	ids, err := accountIDs(ctx, q)
	if err != nil {
		return nil, err
	}
	var matched []string
	for _, id := range ids {
		principal, err := governance.AccountPrincipal(id)
		if err == nil && named[string(principal)] {
			matched = append(matched, id)
		}
	}
	return matched, nil
}

func signOutAccountTx(ctx context.Context, tx *sql.Tx, id, reason string, now int64) error {
	for _, statement := range []string{`INSERT INTO account_auth_generation(account_id, generation) VALUES (?, 1)
 ON CONFLICT(account_id) DO UPDATE SET generation = generation + 1`, `UPDATE account_totp SET proof_hash = '', authenticated_at = 0 WHERE account_id = ?`} {
		if _, err := tx.ExecContext(ctx, statement, id); err != nil {
			return fmt.Errorf("accounts: sign out: %w", err)
		}
	}
	return recoveryAudit(ctx, tx, id, "league_restored_sign_out", reason, now)
}

func accountIDs(ctx context.Context, q queryer) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM accounts ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("accounts: list accounts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("accounts: list accounts: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("accounts: list accounts: %w", err)
	}
	return ids, nil
}

// Reset is the newest sign-in reset of one kind, read back from the sign-in history.
// The zero value means none has happened on this league's history.
type Reset struct {
	At       time.Time
	Reason   string
	Accounts int
}

// LastResets reads the newest spare-host restore and the newest incident reset for the
// private dashboard. Both are hash-chained history entries, so they survive restarts
// and ride along in every off-site backup.
func (s *Store) LastResets(ctx context.Context) (restore, incident Reset, err error) {
	if restore, err = s.lastReset(ctx, "restored_sign_ins_reset"); err != nil {
		return Reset{}, Reset{}, err
	}
	if incident, err = s.lastReset(ctx, "sign_ins_reset"); err != nil {
		return Reset{}, Reset{}, err
	}
	return restore, incident, nil
}

func (s *Store) lastReset(ctx context.Context, operation string) (Reset, error) {
	var reason sql.NullString
	var at sql.NullInt64
	var count int
	err := s.pools.Read().QueryRowContext(ctx, `SELECT MAX(reason), MAX(occurred_at), COUNT(*) FROM account_security_audit
 WHERE operation = ?1 AND occurred_at = (SELECT MAX(occurred_at) FROM account_security_audit WHERE operation = ?1)`, operation).Scan(&reason, &at, &count)
	if err != nil {
		return Reset{}, fmt.Errorf("accounts: read last sign-in reset: %w", err)
	}
	if count == 0 {
		return Reset{}, nil
	}
	return Reset{At: time.Unix(0, at.Int64).UTC(), Reason: reason.String, Accounts: count}, nil
}

// ChangePassword replaces one account's hash and moves its credential generation. Sessions,
// helper tokens and recent-auth proofs issued before the move no longer resolve.
func (s *Store) ChangePassword(ctx context.Context, accountID, passwordHash string) error {
	if _, _, err := identity.DecodePasswordHash(passwordHash); err != nil {
		return fmt.Errorf("accounts: change password: %w", err)
	}
	return s.withPrincipalsFence(ctx, func() ([]string, error) {
		return accountPrincipalsRead(ctx, s.pools.Read(), accountID)
	}, func(tx *sql.Tx, covered []string) (bool, error) {
		current, err := accountPrincipalsTx(ctx, tx, accountID)
		if err != nil {
			return false, err
		}
		if !principalsCovered(covered, current) {
			return true, nil
		}
		result, err := tx.ExecContext(ctx, `UPDATE accounts SET password_hash = ? WHERE id = ?`, passwordHash, accountID)
		if err != nil {
			return false, fmt.Errorf("accounts: change password: %w", err)
		}
		count, err := result.RowsAffected()
		if err != nil {
			return false, fmt.Errorf("accounts: change password result: %w", err)
		}
		if count != 1 {
			return false, identity.ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO account_auth_generation(account_id, generation) VALUES (?, 1)
 ON CONFLICT(account_id) DO UPDATE SET generation = generation + 1`, accountID); err != nil {
			return false, fmt.Errorf("accounts: revoke credentials: %w", err)
		}
		return false, recoveryAudit(ctx, tx, accountID, "password_changed", "", s.now().UTC().UnixNano())
	})
}
