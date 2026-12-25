package db

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// tempPools opens a Pools against a fresh database file in a temp dir and
// registers cleanup.
func tempPools(t *testing.T) *Pools {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	pools, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	return pools
}

func TestRevisionObservesOwnAndExternalCommitsButNotRollback(t *testing.T) {
	t.Parallel()
	pools := tempPools(t)
	ctx := t.Context()
	first, err := pools.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pools.Write().ExecContext(ctx, `CREATE TABLE revision_test (n INTEGER)`); err != nil {
		t.Fatal(err)
	}
	second, err := pools.Revision(ctx)
	if err != nil || second == first {
		t.Fatalf("own commit: %d -> %d, %v", first, second, err)
	}
	tx, err := pools.Write().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO revision_test VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	unchanged, err := pools.Revision(ctx)
	if err != nil || unchanged != second {
		t.Fatalf("rollback changed revision: %d, %v", unchanged, err)
	}
	external, err := Open(ctx, pools.path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := external.Close(); err != nil {
			t.Error(err)
		}
	}()
	if _, err := external.Write().ExecContext(ctx, `INSERT INTO revision_test VALUES (2)`); err != nil {
		t.Fatal(err)
	}
	third, err := pools.Revision(ctx)
	if err != nil || third == second {
		t.Fatalf("external commit: %d -> %d, %v", second, third, err)
	}
	for range 20 {
		got, err := pools.Revision(ctx)
		if err != nil || got != third {
			t.Fatalf("unstable observer: %d, %v", got, err)
		}
	}
	if err := pools.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := pools.Revision(ctx); err == nil {
		t.Fatal("closed observer reopened")
	}
}

func TestRevisionDoesNotConsumeReadPoolSlot(t *testing.T) {
	t.Parallel()
	pools := tempPools(t)
	pools.Read().SetMaxOpenConns(2)
	pools.Read().SetMaxIdleConns(2)
	ctx := t.Context()
	if _, err := pools.Revision(ctx); err != nil {
		t.Fatal(err)
	}
	tx1, err := pools.Read().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx1.Rollback() }()
	short, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	tx2, err := pools.Read().BeginTx(short, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("second reader blocked by Revision observer: %v", err)
	}
	defer func() { _ = tx2.Rollback() }()
	if _, err := pools.Revision(short); err != nil {
		t.Fatalf("Revision blocked while read pool saturated: %v", err)
	}
}

func TestRevisionCancelledFirstCallerDoesNotLeakOrWedge(t *testing.T) {
	t.Parallel()
	pools := tempPools(t)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := pools.Revision(cancelled); err == nil {
		t.Fatal("cancelled Revision succeeded")
	}
	if _, err := pools.Revision(t.Context()); err != nil {
		t.Fatalf("next Revision after cancelled first caller failed: %v", err)
	}
}

func TestJournalSizeLimitTruncatesWAL(t *testing.T) {
	t.Parallel()
	pools := tempPools(t)
	ctx := t.Context()
	const testLimit = 65536
	if _, err := pools.Write().ExecContext(ctx, `PRAGMA journal_size_limit = 65536`); err != nil {
		t.Fatal(err)
	}
	if _, err := pools.Write().ExecContext(ctx, `CREATE TABLE wal_test (id INTEGER PRIMARY KEY, body TEXT)`); err != nil {
		t.Fatal(err)
	}
	payload := strings.Repeat("a", 4096)
	tx, err := pools.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 256 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO wal_test VALUES (?, ?)`, i, payload); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(pools.path + "-wal")
	if err != nil || before.Size() < 500_000 {
		t.Fatalf("expected large WAL before checkpoint: stat=%v err=%v", before, err)
	}
	var busy, logFrames, ckptFrames int
	if err := pools.Write().QueryRowContext(ctx, `PRAGMA wal_checkpoint(PASSIVE)`).Scan(&busy, &logFrames, &ckptFrames); err != nil {
		t.Fatal(err)
	}
	if busy != 0 {
		t.Fatalf("wal_checkpoint busy = %d", busy)
	}
	if _, err := pools.Write().ExecContext(ctx, `INSERT INTO wal_test VALUES (999, 'after-checkpoint')`); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(pools.path + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() > testLimit {
		t.Fatalf("WAL size after PASSIVE checkpoint + write = %d, exceeds limit %d (was %d)", after.Size(), testLimit, before.Size())
	}
}

func TestOpenEnablesWAL(t *testing.T) {
	t.Parallel()
	pools := tempPools(t)

	mode, err := journalMode(context.Background(), pools.Read())
	if err != nil {
		t.Fatalf("journalMode: %v", err)
	}
	if mode != "wal" {
		t.Errorf("journal mode seen by the read pool = %q, want %q", mode, "wal")
	}
}

// TestConcurrentReadersWithWriter exercises the split-pool design under load:
// many concurrent readers against the read pool while the single writer runs
// transactions. With WAL + a one-connection write pool this must complete with
// zero SQLITE_BUSY errors. This is the concurrency check the Go overlay README
// insists on before the split-pool pattern is blessed (Section 3.4 caveat).
func TestConcurrentReadersWithWriter(t *testing.T) {
	t.Parallel()
	pools := tempPools(t)
	ctx := context.Background()

	if _, err := pools.Write().ExecContext(ctx,
		`CREATE TABLE counter (id INTEGER PRIMARY KEY, n INTEGER NOT NULL)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := pools.Write().ExecContext(ctx,
		`INSERT INTO counter (id, n) VALUES (1, 0)`); err != nil {
		t.Fatalf("seed row: %v", err)
	}

	const writes = 50
	const readers = 16
	var wg sync.WaitGroup

	// Single writer: serialized through the one-connection write pool.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < writes; i++ {
			if _, err := pools.Write().ExecContext(ctx,
				`UPDATE counter SET n = n + 1 WHERE id = 1`); err != nil {
				t.Errorf("write %d: %v", i, err)
				return
			}
		}
	}()

	// Many concurrent readers against the read pool.
	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < writes; i++ {
				var n int
				if err := pools.Read().QueryRowContext(ctx,
					`SELECT n FROM counter WHERE id = 1`).Scan(&n); err != nil {
					t.Errorf("read: %v", err)
					return
				}
			}
		}()
	}

	wg.Wait()

	var final int
	if err := pools.Read().QueryRowContext(ctx,
		`SELECT n FROM counter WHERE id = 1`).Scan(&final); err != nil {
		t.Fatalf("final read: %v", err)
	}
	if final != writes {
		t.Errorf("counter = %d, want %d (writes lost or not serialized)", final, writes)
	}
}

func TestEveryPooledConnectionEnforcesPragmas(t *testing.T) {
	t.Parallel()
	pools := tempPools(t)
	for _, pool := range []struct {
		name string
		db   *sql.DB
	}{{"read", pools.Read()}, {"write", pools.Write()}} {
		t.Run(pool.name, func(t *testing.T) {
			// Force replacement of the connection Open already checked.
			pool.db.SetMaxIdleConns(0)
			pool.db.SetMaxIdleConns(10)
			count := 1
			if pool.name == "read" {
				count = 3
			}
			for range count {
				conn, err := pool.db.Conn(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = conn.Close() })
				for _, pragma := range []struct {
					query string
					want  int
				}{{"PRAGMA foreign_keys", 1}, {"PRAGMA recursive_triggers", 1}, {"PRAGMA synchronous", 2}, {"PRAGMA mmap_size", 64 << 20}} {
					var got int
					if err := conn.QueryRowContext(t.Context(), pragma.query).Scan(&got); err != nil {
						t.Fatal(err)
					}
					if got != pragma.want {
						t.Errorf("%s = %d, want %d", pragma.query, got, pragma.want)
					}
				}
				if pool.name == "write" {
					var got int
					if err := conn.QueryRowContext(t.Context(), "PRAGMA journal_size_limit").Scan(&got); err != nil {
						t.Fatal(err)
					}
					if got != walSizeLimitBytes {
						t.Errorf("PRAGMA journal_size_limit = %d, want %d", got, walSizeLimitBytes)
					}
				}
			}
		})
	}
}

func TestOpenRefusesNewerVersionWithoutWriting(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"thewarroom.db", "history.db", "whatif.db"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			fixture, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fixture.ExecContext(t.Context(), `PRAGMA user_version=99; CREATE TABLE future_only (id TEXT); INSERT INTO future_only VALUES ('retained')`); err != nil {
				t.Fatal(err)
			}
			if err := fixture.Close(); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			pools, err := Open(t.Context(), path)
			if pools != nil {
				_ = pools.Close()
			}
			if err == nil || !strings.Contains(err.Error(), "NEWER version") {
				t.Fatalf("Open downgrade refusal = %v", err)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Fatal("newer database changed on refusal")
			}
			for _, suffix := range []string{"-wal", "-shm"} {
				if _, err := os.Stat(path + suffix); !os.IsNotExist(err) {
					t.Fatalf("unexpected sidecar %s: %v", suffix, err)
				}
			}
		})
	}
}

// The database, its WAL and shared-memory files, and a pre-migration backup hold the league
// ledger: other local users must not read them.
func TestOpenCreatesOwnerOnlyFiles(t *testing.T) {
	t.Parallel()
	pools := tempPools(t)
	ctx := context.Background()
	if _, err := pools.Write().ExecContext(ctx, "CREATE TABLE t (x INTEGER)"); err != nil {
		t.Fatalf("create table: %v", err)
	}
	backup, err := pools.backupMigration(ctx, 1)
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	for _, path := range []string{pools.path, pools.path + "-wal", pools.path + "-shm", backup} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Errorf("%s mode = %v, want 0600", filepath.Base(path), mode)
		}
	}
}

// A database an older build left 0644, with its sidecars and backups, is tightened on open;
// a symlink is never followed out of the data dir.
func TestOpenTightensExistingFiles(t *testing.T) {
	t.Parallel()
	dir, outside := t.TempDir(), filepath.Join(t.TempDir(), "elsewhere")
	path := filepath.Join(dir, "thewarroom.db")
	fixture, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.ExecContext(t.Context(), "CREATE TABLE t (x INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if err := fixture.Close(); err != nil {
		t.Fatal(err)
	}
	owned := []string{path, path + "-wal", path + "-shm", path + ".premigration-20261001T000000Z", path + ".pre-v0.bak", path + ".pre-v3-123456789.bak"}
	for _, p := range append(owned[1:], outside) {
		if err := os.WriteFile(p, nil, 0o644); err != nil { //nolint:gosec // the older build's mode under test
			t.Fatal(err)
		}
	}
	for _, p := range append(owned, outside) {
		if err := os.Chmod(p, 0o644); err != nil { //nolint:gosec // the older build's mode under test
			t.Fatal(err)
		}
	}
	for _, link := range []string{path + ".premigration-link", path + ".pre-v99-123.bak"} {
		if err := os.Symlink(outside, link); err != nil {
			t.Fatal(err)
		}
	}
	pools, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pools.Close() }()
	for _, p := range owned {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Errorf("%s mode = %v, want 0600", filepath.Base(p), mode)
		}
	}
	info, err := os.Stat(outside)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o644 {
		t.Errorf("followed a symlink out of the data dir: %v", mode)
	}
}
