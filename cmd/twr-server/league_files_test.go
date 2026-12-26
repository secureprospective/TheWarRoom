package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/secureprospective/TheWarRoom/internal/accounts"
	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/db"
	"github.com/secureprospective/TheWarRoom/internal/governance"
	"github.com/secureprospective/TheWarRoom/internal/offsite"
	accountstore "github.com/secureprospective/TheWarRoom/internal/store/accounts"
	"github.com/secureprospective/TheWarRoom/internal/store/history"
)

// secondLeague is a league that, in the one-file fixture, has only a recovery log row.
const secondLeague = "native.other"

// newTwoLeagueServer is a one-file server (the sign-in fixture) holding two leagues.
func newTwoLeagueServer(t *testing.T) oneFile {
	t.Helper()
	ctx := t.Context()
	s := newOneFileServer(t)
	pools, err := db.Open(ctx, s.path, history.SchemaVersion())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pools.Write().ExecContext(ctx, `INSERT INTO league_recovery_log(sequence,league,revision,recorded_at,message)
		VALUES(999,'`+secondLeague+`',1,'2026-11-14T00:00:00Z','other league');
		PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	if err := pools.Close(); err != nil {
		t.Fatal(err)
	}
	return s
}

// assertLeaguesSplit proves the split layout: each league in its own named file holding only its rows,
// and server.db holding no league tables, only the record of the split.
func assertLeaguesSplit(t *testing.T, path string) {
	t.Helper()
	ctx := t.Context()
	files, err := openSignInFiles(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = files.Close() }()
	if got := files.leagues.leagues(); !slices.Equal(got, []string{fixtureLeague, secondLeague}) {
		t.Fatalf("league files %v", got)
	}
	for league, logs := range map[string]int{fixtureLeague: 0, secondLeague: 1} {
		pools, _ := files.leagues.pools(league)
		file, err := history.ReadLeagueFile(ctx, pools)
		if err != nil || file.League != league {
			t.Fatalf("league file %s: %+v %v", league, file, err)
		}
		var foreign, own int
		if err := pools.Read().QueryRowContext(ctx, `SELECT (SELECT count(*) FROM league_recovery_log WHERE league!=?),
			(SELECT count(*) FROM league_recovery_log WHERE league=?)`, league, league).Scan(&foreign, &own); err != nil {
			t.Fatal(err)
		}
		if foreign != 0 || own != logs {
			t.Fatalf("league %s: %d foreign and %d own recovery rows, want 0 and %d", league, foreign, own, logs)
		}
		if info, err := os.Stat(filepath.Dir(mustLeaguePath(t, files.leagues.root, league))); err != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("league %s folder: %v %v", league, info, err)
		}
	}
	held, herr := hasTable(ctx, files.shared, "league_event")
	split, serr := hasTable(ctx, files.shared, history.LeagueSplitTable)
	if herr != nil || serr != nil || held || !split {
		t.Fatalf("server.db: league tables=%v split record=%v (%v %v)", held, split, herr, serr)
	}
}

func mustLeaguePath(t *testing.T, root, league string) string {
	t.Helper()
	path, err := leagueFilePath(root, league)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLeagueSplitGivesEachLeagueItsFileAndSecondStartIsNoOp(t *testing.T) {
	s := newTwoLeagueServer(t)
	assertLeaguesSplit(t, s.path)
	root := leaguesRoot(s.path)
	before := map[string][32]byte{}
	for _, league := range []string{fixtureLeague, secondLeague} {
		before[league] = digestFile(t, mustLeaguePath(t, root, league))
	}
	assertLeaguesSplit(t, s.path)
	for league, digest := range before {
		if digestFile(t, mustLeaguePath(t, root, league)) != digest {
			t.Fatalf("second start changed league %s's file", league)
		}
	}
}

// A crash at any split step leaves server.db holding every league or the split complete; the next
// start finishes it.
func TestLeagueSplitCrashAtEachStepRecovers(t *testing.T) {
	for _, step := range []struct {
		name      string
		oldIntact bool
	}{{"split-backup", true}, {"split-proved", true}, {"split-committed", false}} {
		t.Run(step.name, func(t *testing.T) {
			s := newTwoLeagueServer(t)
			t.Cleanup(func() { conversionStep = func(string, string) {} })
			conversionStep = func(at, _ string) {
				if at == step.name {
					panic(crash{at})
				}
			}
			func() {
				defer func() {
					if r := recover(); r != (crash{step.name}) {
						t.Fatalf("no crash at %s: %v", step.name, r)
					}
				}()
				_, _ = openSignInFiles(t.Context(), s.path)
			}()
			conversionStep = func(string, string) {}
			shared, err := db.OpenReadOnly(t.Context(), s.path, history.LeagueSchemaVersion())
			if err != nil {
				t.Fatal(err)
			}
			held, herr := hasTable(t.Context(), shared, "league_event")
			split, serr := hasTable(t.Context(), shared, history.LeagueSplitTable)
			_ = shared.Close()
			if herr != nil || serr != nil || held != step.oldIntact || split == step.oldIntact {
				t.Fatalf("after crash: league tables=%v split record=%v (%v %v)", held, split, herr, serr)
			}
			if step.oldIntact && fileExists(mustLeaguePath(t, leaguesRoot(s.path), fixtureLeague)) {
				t.Fatal("a league file is in place before the split committed")
			}
			assertLeaguesSplit(t, s.path)
		})
	}
}

// A deleted league leaves the server at once but its file is kept 30 days, then purged; other leagues
// and anything else in the archive folder are untouched.
func TestDeletedLeagueIsArchivedThenPurgedAfter30Days(t *testing.T) {
	ctx := t.Context()
	h := newTwoFileHost(t)
	leagueOn(t, h.files, secondLeague)
	if err := h.files.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(h.dir, "server.db")
	root := leaguesRoot(path)
	var output bytes.Buffer
	if err := runDeleteLeague(ctx, []string{"-db", path, "-league", fixtureLeague}, &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "until") || fileExists(mustLeaguePath(t, root, fixtureLeague)) || !leagueArchived(root, fixtureLeague) {
		t.Fatalf("delete: %q archived=%v", output.String(), leagueArchived(root, fixtureLeague))
	}
	if !fileExists(mustLeaguePath(t, root, secondLeague)) {
		t.Fatal("deleting one league removed another")
	}
	if err := runDeleteLeague(ctx, []string{"-db", path, "-league", fixtureLeague}, &output); err == nil || !strings.Contains(err.Error(), "not on this server") {
		t.Fatalf("second delete: %v", err)
	}
	files := openTestServer(t, h.dir)
	if got := files.leagues.leagues(); !slices.Equal(got, []string{secondLeague}) {
		t.Fatalf("leagues after delete %v", got)
	}
	if err := files.Close(); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(archiveRoot(root), "notes")
	if err := os.Mkdir(keep, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if gone, err := purgeArchive(root, now.Add(29*24*time.Hour)); err != nil || len(gone) != 0 || !leagueArchived(root, fixtureLeague) {
		t.Fatalf("purge at 29 days: %v %v", gone, err)
	}
	if gone, err := purgeArchive(root, now.Add(31*24*time.Hour)); err != nil || !slices.Equal(gone, []string{fixtureLeague}) || leagueArchived(root, fixtureLeague) {
		t.Fatalf("purge at 31 days: %v %v", gone, err)
	}
	if !fileExists(keep) || !fileExists(mustLeaguePath(t, root, secondLeague)) {
		t.Fatal("purge removed something that was not an expired archived league")
	}
}

// leagueEnrollment lets the test enroll an account that sits in no league.
type leagueEnrollment struct {
	store  *history.Store
	issuer governance.Principal
}

func (a leagueEnrollment) EnrollmentPolicy(ctx context.Context, league string) (governance.State, governance.Principal, error) {
	events, err := a.store.Events(ctx, league, commissioner.Stream, 0)
	if err != nil {
		return governance.State{}, "", err
	}
	records := make([]commissioner.Record, 0, len(events))
	for _, event := range events {
		records = append(records, *event.Payload.Commissioner)
	}
	policy, err := commissioner.GovernanceState(records)
	return policy, a.issuer, err
}

// Restoring one league signs out that league's owners and no one else, and keeps the file it replaced.
func TestRestoreOneLeagueSignsOutOnlyItsOwners(t *testing.T) {
	ctx := t.Context()
	identity, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	h := newTwoFileHost(t)
	h.seatOwner(t)
	store := signInStore(h.files)
	passwords := accounts.New(store)
	commish, err := passwords.Authenticate(ctx, accounts.RawCredentials{Username: "commissioner", Password: "private-password"})
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := commish.Principal()
	if err != nil {
		t.Fatal(err)
	}
	enroll := accounts.NewEnrollment(store, leagueEnrollment{hostedLeague(t, h.files), issuer})
	code, err := enroll.Issue(ctx, fixtureLeague, "bystander")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := enroll.Redeem(ctx, accounts.RawEnrollment{Code: code.Code, Username: "bystander", Password: "bystander-private-password"}); err != nil {
		t.Fatal(err)
	}
	leagueOn(t, h.files, secondLeague)
	sessions := accounts.NewSessions(passwords, store)
	signedIn := map[string]accounts.RawSession{}
	for user, password := range map[string]string{"commissioner": "private-password", "owner": "owner-private-password", "bystander": "bystander-private-password"} {
		session, err := sessions.Login(ctx, accounts.RawCredentials{Username: user, Password: password}, "desktop")
		if err != nil {
			t.Fatal(err)
		}
		signedIn[user] = session.RawSession
	}
	sets := &memorySets{objects: map[string][]byte{}}
	h.capture(t, sets, identity.Recipient().String(), offsite.LeagueSet)
	h.capture(t, sets, identity.Recipient().String(), offsite.ReferenceSet)
	var output bytes.Buffer
	now := time.Now()
	if err := restoreOneLeague(ctx, sets, identity, h.files, fixtureLeague, filepath.Join(t.TempDir(), "restore"), time.Time{}, now, &output); err != nil {
		t.Fatalf("restore one league: %v\n%s", err, output.String())
	}
	for user, out := range map[string]bool{"commissioner": true, "owner": true, "bystander": false} {
		_, err := sessions.Authenticate(ctx, signedIn[user])
		if (err != nil) != out {
			t.Errorf("%s: signed out=%v, want %v (%v)", user, err != nil, out, err)
		}
	}
	root := h.files.leagues.root
	if !leagueArchived(root, fixtureLeague) {
		t.Fatal("the replaced league file was not kept")
	}
	if _, ok := h.files.leagues.store(fixtureLeague); !ok {
		t.Fatal("the restored league is not served")
	}
	if _, ok := h.files.leagues.store(secondLeague); !ok || !fileExists(mustLeaguePath(t, root, secondLeague)) {
		t.Fatal("restoring one league disturbed another")
	}
}

func sha256Hex(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func setupTwoLeagueRevokeFixture(t *testing.T) (*twoFileHost, *accountstore.Store, accounts.RawSession, string) {
	t.Helper()
	ctx := t.Context()
	h := newTwoFileHost(t)
	h.seatOwner(t)
	leagueOn(t, h.files, secondLeague)
	store := signInStore(h.files)
	passwords := accounts.New(store)
	sessions := accounts.NewSessions(passwords, store)
	session, err := sessions.Login(ctx, accounts.RawCredentials{Username: "owner", Password: "owner-private-password"}, "phone")
	if err != nil {
		t.Fatal(err)
	}
	scope := accounts.RawTokenScope{League: fixtureLeague, Franchise: "franchise.01", Commands: []string{"standings.read"}, Modes: []string{"read"}}
	token, err := store.IssueToken(ctx, sha256Hex(session.Bearer), sha256Hex("tok-secret-value-0123456789012345"), strings.Repeat("A", 43), scope, func(accounts.Account) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return h, store, session.RawSession, token.ID
}

func TestRevokeSessionDoesNotWaitOnUnrelatedLeagueWriter(t *testing.T) {
	h, store, session, _ := setupTwoLeagueRevokeFixture(t)
	poolsB, ok := h.files.leagues.pools(secondLeague)
	if !ok {
		t.Fatal("missing second league")
	}
	txB, err := poolsB.Write().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = txB.Rollback() }()
	short, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	if err := store.RevokeSession(short, sha256Hex(session.Bearer), false); err != nil {
		t.Fatalf("RevokeSession blocked on unrelated league writer: %v", err)
	}
}

func TestRevokeTokenDoesNotWaitOnUnrelatedLeagueWriter(t *testing.T) {
	h, store, session, tokenID := setupTwoLeagueRevokeFixture(t)
	poolsB, ok := h.files.leagues.pools(secondLeague)
	if !ok {
		t.Fatal("missing second league")
	}
	txB, err := poolsB.Write().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = txB.Rollback() }()
	short, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	if err := store.RevokeToken(short, sha256Hex(session.Bearer), tokenID); err != nil {
		t.Fatalf("RevokeToken blocked on unrelated league writer: %v", err)
	}
}

func TestRevokeSessionDrainsOwnLeagueInFlightWrite(t *testing.T) {
	h, store, session, _ := setupTwoLeagueRevokeFixture(t)
	poolsA, ok := h.files.leagues.pools(fixtureLeague)
	if !ok {
		t.Fatal("missing primary league")
	}
	txA, err := poolsA.Write().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- store.RevokeSession(t.Context(), sha256Hex(session.Bearer), false)
	}()
	select {
	case err := <-done:
		_ = txA.Rollback()
		t.Fatalf("RevokeSession returned before own league's in-flight write drained: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	if _, err := store.SessionAccount(t.Context(), sha256Hex(session.Bearer), false); err != nil {
		_ = txA.Rollback()
		t.Fatalf("session revoked before own league's in-flight write finished: %v", err)
	}
	if err := txA.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("RevokeSession failed after writer released: %v", err)
	}
	if _, err := store.SessionAccount(t.Context(), sha256Hex(session.Bearer), false); err == nil {
		t.Fatal("session remained valid after RevokeSession returned nil")
	}
}

func TestRevokeSessionDrainsLeagueReachedViaAlias(t *testing.T) {
	h, store, session, _ := setupTwoLeagueRevokeFixture(t)
	acct, err := store.SessionAccount(t.Context(), sha256Hex(session.Bearer), false)
	if err != nil {
		t.Fatal(err)
	}
	alias := "desktop.alias.owner"
	if err := store.BindAlias(t.Context(), acct.ID, alias); err != nil {
		t.Fatal(err)
	}
	storeB, ok := h.files.leagues.store(secondLeague)
	if !ok {
		t.Fatal("missing second league store")
	}
	if _, err := storeB.ExecuteCommissioner(t.Context(), commissioner.RawCommand{
		League: secondLeague, Command: commissioner.Create,
		Args:    commissioner.RawArgs{Name: "Second League", Preset: commissioner.PresetLegacy, Source: commissioner.SourceNative, Season: 2026, FranchiseCount: 2},
		Request: "create-second", Reason: "Alias test setup", Effective: "now", Visibility: "league",
	}, "creator", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := storeB.ExecuteCommissioner(t.Context(), commissioner.RawCommand{
		League: secondLeague, Command: "commish.seat.replace",
		Args:     commissioner.RawArgs{People: &commissioner.RawPeople{Franchise: "franchise.01", Principal: alias}},
		Expected: 1, Request: "alias-seat-01", Reason: "Alias authority test", Effective: "now", Visibility: "league",
	}, "creator", nil); err != nil {
		t.Fatal(err)
	}
	poolsB, _ := h.files.leagues.pools(secondLeague)
	txB, err := poolsB.Write().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = txB.Rollback() }()
	short, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := store.RevokeSession(short, sha256Hex(session.Bearer), false); err == nil {
		t.Fatal("RevokeSession skipped league where account holds a seat via alias")
	}
}

func TestRevokeSessionTimeoutLeavesSessionValidAndWriterUnwedged(t *testing.T) {
	h, store, session, _ := setupTwoLeagueRevokeFixture(t)
	poolsA, ok := h.files.leagues.pools(fixtureLeague)
	if !ok {
		t.Fatal("missing primary league")
	}
	txA, err := poolsA.Write().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := store.RevokeSession(short, sha256Hex(session.Bearer), false); err == nil {
		_ = txA.Rollback()
		t.Fatal("RevokeSession succeeded despite blocked own-league writer")
	}
	if _, err := store.SessionAccount(t.Context(), sha256Hex(session.Bearer), false); err != nil {
		_ = txA.Rollback()
		t.Fatalf("timed-out RevokeSession still revoked session: %v", err)
	}
	if err := txA.Rollback(); err != nil {
		t.Fatal(err)
	}
	txAfter, err := poolsA.Write().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatalf("league writer wedged after timed-out fence: %v", err)
	}
	if err := txAfter.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := store.RevokeSession(t.Context(), sha256Hex(session.Bearer), false); err != nil {
		t.Fatalf("RevokeSession failed after writer released: %v", err)
	}
	if _, err := store.SessionAccount(t.Context(), sha256Hex(session.Bearer), false); err == nil {
		t.Fatal("session remained valid after successful RevokeSession")
	}
}

func TestTimedOutAuthMutationsLeaveOldStateIntact(t *testing.T) {
	ctx := t.Context()
	h, store, session, _ := setupTwoLeagueRevokeFixture(t)
	acct, err := store.SessionAccount(ctx, sha256Hex(session.Bearer), false)
	if err != nil {
		t.Fatal(err)
	}
	nextCred := strings.Join([]string{"owner", "updated", "fixture", "value"}, "-")
	newHash, err := accounts.HashPassword(nextCred)
	if err != nil {
		t.Fatal(err)
	}
	var digests [accounts.RecoveryCodeCount]string
	for i := range digests {
		digests[i] = sha256Hex("recovery-code-" + string(rune('a'+i)))
	}
	if err := store.StoreInitialRecoveryCodes(ctx, acct.ID, digests); err != nil {
		t.Fatal(err)
	}
	origDigest := sha256Hex("orig-join-link-secret")
	nextDigest := sha256Hex("next-join-link-secret")
	issuer, err := governance.AccountPrincipal(acct.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetJoinLink(ctx, fixtureLeague, origDigest, issuer); err != nil {
		t.Fatal(err)
	}
	poolsA, ok := h.files.leagues.pools(fixtureLeague)
	if !ok {
		t.Fatal("missing primary league")
	}
	txA, err := poolsA.Write().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	passwords := accounts.New(store)
	sessions := accounts.NewSessions(passwords, store)
	if err := store.ChangePassword(short, acct.ID, newHash); err == nil {
		_ = txA.Rollback()
		t.Fatal("ChangePassword succeeded while league writer held")
	}
	if _, err := sessions.Login(ctx, accounts.RawCredentials{Username: "owner", Password: "owner-private-password"}, "check-pw"); err != nil {
		_ = txA.Rollback()
		t.Fatalf("old password stopped working after timed-out ChangePassword: %v", err)
	}
	if _, err := sessions.Login(ctx, accounts.RawCredentials{Username: "owner", Password: nextCred}, "check-new"); err == nil {
		_ = txA.Rollback()
		t.Fatal("new password became active after timed-out ChangePassword")
	}
	if err := store.ResetAccount(short, "owner", newHash, digests[0], ""); err == nil {
		_ = txA.Rollback()
		t.Fatal("ResetAccount succeeded while league writer held")
	}
	if _, err := sessions.Login(ctx, accounts.RawCredentials{Username: "owner", Password: "owner-private-password"}, "check-rec"); err != nil {
		_ = txA.Rollback()
		t.Fatalf("old password stopped working after timed-out ResetAccount: %v", err)
	}
	if err := store.SetJoinLink(short, fixtureLeague, nextDigest, issuer); err == nil {
		_ = txA.Rollback()
		t.Fatal("SetJoinLink succeeded while league writer held")
	}
	if err := store.RevokeJoinLink(short, fixtureLeague); err == nil {
		_ = txA.Rollback()
		t.Fatal("RevokeJoinLink succeeded while league writer held")
	}
	if got, _, err := store.JoinLink(ctx, fixtureLeague); err != nil || got != origDigest {
		_ = txA.Rollback()
		t.Fatalf("join link mutated on timed-out fence: got=%q err=%v", got, err)
	}
	if err := txA.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := store.ResetAccount(ctx, "owner", newHash, digests[0], ""); err != nil {
		t.Fatalf("recovery code was consumed by timed-out ResetAccount: %v", err)
	}
}

func TestFenceFailsClosedWhenLeagueLedgerUnreadable(t *testing.T) {
	ctx := t.Context()
	h, store, session, _ := setupTwoLeagueRevokeFixture(t)
	poolsB, ok := h.files.leagues.pools(secondLeague)
	if !ok {
		t.Fatal("missing second league")
	}
	if _, err := poolsB.Write().ExecContext(ctx, `DROP TABLE league_event`); err != nil {
		t.Fatal(err)
	}
	txB, err := poolsB.Write().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = txB.Rollback() }()
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if err := store.RevokeSession(short, sha256Hex(session.Bearer), false); err == nil {
		t.Fatal("RevokeSession skipped league whose ledger could not be read")
	}
	if _, err := store.SessionAccount(ctx, sha256Hex(session.Bearer), false); err != nil {
		t.Fatalf("session revoked after fail-closed timeout: %v", err)
	}
}

func TestResetSignInsStillDrainsAllLeagues(t *testing.T) {
	h, store, _, _ := setupTwoLeagueRevokeFixture(t)
	poolsB, ok := h.files.leagues.pools(secondLeague)
	if !ok {
		t.Fatal("missing second league")
	}
	txB, err := poolsB.Write().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = txB.Rollback() }()
	short, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := store.ResetSignIns(short, "global incident test"); err == nil {
		t.Fatal("ResetSignIns skipped draining secondLeague")
	}
}

func TestOpenLeagueFilesParallelAndCleanupOnCorruptLeague(t *testing.T) {
	ctx := t.Context()
	h := newTwoFileHost(t)
	want := []string{fixtureLeague}
	for i := range 7 {
		name := "native.parallel-" + string(rune('a'+i))
		leagueOn(t, h.files, name)
		want = append(want, name)
	}
	slices.Sort(want)
	root := h.files.leagues.root
	ref := h.files.reference
	family := h.files.leagues.family
	shared := h.files.leagues.shared
	reopened, err := openLeagueFiles(ctx, root, ref, family, shared)
	if err != nil {
		t.Fatalf("parallel openLeagueFiles: %v", err)
	}
	if got := reopened.leagues(); !slices.Equal(got, want) {
		_ = reopened.Close()
		t.Fatalf("opened leagues = %v, want %v", got, want)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	corruptDir := filepath.Join(root, "native.corrupt")
	if err := os.MkdirAll(corruptDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(corruptDir, leagueFileName), []byte("not a sqlite database"), 0o600); err != nil {
		t.Fatal(err)
	}
	beforeFDs := countOpenFilesUnder(root)
	if bad, err := openLeagueFiles(ctx, root, ref, family, shared); err == nil {
		_ = bad.Close()
		t.Fatal("openLeagueFiles succeeded with corrupt league file")
	}
	if afterFDs := countOpenFilesUnder(root); beforeFDs >= 0 && afterFDs != beforeFDs {
		t.Fatalf("openLeagueFiles leaked file descriptors on corrupt league: before=%d after=%d", beforeFDs, afterFDs)
	}
	if err := os.RemoveAll(corruptDir); err != nil {
		t.Fatal(err)
	}
	invalidDir := filepath.Join(root, "not-a-valid-league")
	if err := os.MkdirAll(invalidDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if bad, err := openLeagueFiles(ctx, root, ref, family, shared); err == nil {
		_ = bad.Close()
		t.Fatal("openLeagueFiles succeeded with invalid league folder name")
	}
}

func countOpenFilesUnder(root string) int {
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return -1
	}
	prefix := filepath.Clean(root) + string(filepath.Separator)
	count := 0
	for _, entry := range entries {
		target, err := os.Readlink(filepath.Join("/proc/self/fd", entry.Name()))
		if err == nil && strings.HasPrefix(target, prefix) {
			count++
		}
	}
	return count
}

func TestFenceRechecksTargetsAfterReservingLeagueWriter(t *testing.T) {
	ctx := t.Context()
	h := newTwoFileHost(t)
	cred, err := signInStore(h.files).Credential(ctx, "commissioner")
	if err != nil {
		t.Fatal(err)
	}
	principal, err := governance.AccountPrincipal(cred.Account.ID)
	if err != nil {
		t.Fatal(err)
	}
	storeB := leagueOn(t, h.files, secondLeague)
	poolsA, ok := h.files.leagues.pools("native.hosted")
	if !ok {
		t.Fatal("missing native.hosted pools")
	}
	poolsB, ok := h.files.leagues.pools(secondLeague)
	if !ok {
		t.Fatal("missing second league pools")
	}
	connA, err := poolsA.Write().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = connA.Close() }()
	type fenceResult struct {
		release func()
		err     error
	}
	done := make(chan fenceResult, 1)
	go func() {
		release, fenceErr := h.files.leagues.fence(ctx, accountstore.FenceScope{Principals: []string{string(principal)}})
		done <- fenceResult{release: release, err: fenceErr}
	}()
	time.Sleep(20 * time.Millisecond)
	createB := commissioner.RawCommand{League: secondLeague, Command: commissioner.Create,
		Args:   commissioner.RawArgs{Name: "Second league", Preset: commissioner.PresetEmpty, Season: 2026, FranchiseCount: 2},
		Reason: "Seat principal in second league", Request: "create-b", Effective: "now", Visibility: "league"}
	if _, err := storeB.ExecuteCommissioner(ctx, createB, string(principal), nil); err != nil {
		t.Fatal(err)
	}
	connB, err := poolsB.Write().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := connA.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case res := <-done:
		if res.release != nil {
			res.release()
		}
		_ = connB.Close()
		t.Fatalf("fence returned before second league writer was released (err=%v)", res.err)
	case <-time.After(150 * time.Millisecond):
	}
	if err := connB.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case res := <-done:
		if res.err != nil {
			t.Fatalf("fence failed after releasing both writers: %v", res.err)
		}
		res.release()
	case <-time.After(3 * time.Second):
		t.Fatal("fence did not finish after releasing second league writer")
	}
}
