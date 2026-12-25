// Package db owns SQLite access (only db and store may import database/sql). SQLite allows
// one writer, so the write pool is one connection with _txlock=immediate (writes never race
// into SQLITE_BUSY) and the read pool is many read-only connections, over one WAL file. The
// driver is modernc.org/sqlite: pure Go, so SQLite needs no C toolchain.
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

const (
	// busyTimeoutMS is a safety margin for WAL checkpoint contention; the single writer should
	// never hit it.
	busyTimeoutMS = 5000
	// walSizeLimitBytes caps retained WAL bytes after checkpoints.
	walSizeLimitBytes = 64 << 20
)

const connectionPragmas = "&_pragma=foreign_keys(ON)&_pragma=recursive_triggers(ON)&_pragma=synchronous(FULL)&_pragma=mmap_size(67108864)"

// Pools is the read/write pool pair for one database. Construct with Open.
type Pools struct {
	writeGuard       func() error
	read             *sql.DB
	write            *sql.DB
	path             string
	referencePools   *Pools
	reference        string // the attached reference file, or empty (OpenWithReference)
	scratchDir       string // set by OpenScratch; Close deletes it
	checkRunMu       sync.Mutex
	checkMu          sync.Mutex
	lastCheck        RoutineCheck
	migrationMu      sync.Mutex
	findings         Findings
	checkedVersion   int
	migrationChecked bool
	revisionMu       sync.Mutex
	revisionDB       *sql.DB
	revisionConn     *sql.Conn
	revisionClosed   bool
}

// Open refuses newer files before opening a writer. The optional version is the file's
// newest known migration; the default is MainVersion, so what-if and history files must pass theirs.
func Open(ctx context.Context, path string, versions ...int) (*Pools, error) {
	return open(ctx, path, "", versions...)
}

func open(ctx context.Context, path, reference string, versions ...int) (*Pools, error) {
	maxVersion := MainVersion()
	if len(versions) > 1 || (len(versions) == 1 && versions[0] < 0) {
		return nil, fmt.Errorf("db: expected one nonnegative schema version")
	}
	if len(versions) == 1 {
		maxVersion = versions[0]
	}
	if err := checkUserVersion(ctx, path, maxVersion); err != nil {
		return nil, err
	}
	if err := tightenOwned(path); err != nil {
		return nil, err
	}
	if err := createOwnerOnly(path); err != nil {
		return nil, err
	}
	writeDSN := fmt.Sprintf(
		"%s?_pragma=busy_timeout(%d)&_pragma=journal_mode(WAL)&_pragma=journal_size_limit(%d)&_txlock=immediate",
		fileURI(path), busyTimeoutMS, walSizeLimitBytes,
	) + connectionPragmas + attachParam(reference)
	write, err := sql.Open("sqlite", writeDSN)
	if err != nil {
		return nil, fmt.Errorf("db: open write pool: %w", err)
	}
	write.SetMaxOpenConns(1)
	write.SetMaxIdleConns(1)
	write.SetConnMaxLifetime(0)

	// This query creates the file and confirms WAL; a pragma that silently fails shows up only
	// as a deadlock under load. It must run before the read pool opens, because mode=ro fails on
	// a missing file.
	mode, err := journalMode(ctx, write)
	if err != nil {
		_ = write.Close()
		return nil, fmt.Errorf("db: verify journal mode: %w", err)
	}
	if mode != "wal" {
		_ = write.Close()
		return nil, fmt.Errorf("db: expected WAL journal mode, got %q — pragma did not apply", mode)
	}

	readDSN := fmt.Sprintf(
		"%s?_pragma=busy_timeout(%d)&mode=ro",
		fileURI(path), busyTimeoutMS,
	) + connectionPragmas + attachParam(reference)
	read, err := sql.Open("sqlite", readDSN)
	if err != nil {
		_ = write.Close()
		return nil, fmt.Errorf("db: open read pool: %w", err)
	}
	read.SetMaxOpenConns(10)
	read.SetMaxIdleConns(10)

	if err := read.PingContext(ctx); err != nil {
		_ = read.Close()
		_ = write.Close()
		return nil, fmt.Errorf("db: ping read pool: %w", err)
	}

	return &Pools{read: read, write: write, path: path, reference: reference}, nil
}

// createOwnerOnly creates a missing file empty and 0600 (an empty file is a valid empty
// database). SQLite would create it 0644, and it gives the WAL, shared-memory and journal
// files the main file's mode, so this keeps all of them owner-only. An existing file is
// left as it is.
func createOwnerOnly(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("db: create %q: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("db: create %q: %w", path, err)
	}
	return nil
}

// tightenOwned makes the database, its sidecars and its backups owner-only where an older build
// left them group- or other-readable. Only regular files under the database's own names are
// changed; a symlink is never followed, so nothing outside the data dir is touched.
func tightenOwned(path string) error {
	base := filepath.Base(path)
	entries, err := os.ReadDir(filepath.Dir(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("db: restrict %q: %w", path, err)
	}
	for _, e := range entries {
		name := e.Name()
		owned := name == base || name == base+"-wal" || name == base+"-shm" || name == base+"-journal" ||
			strings.HasPrefix(name, base+".premigration-") ||
			isMigrationBackup(name, base)
		if !owned || !e.Type().IsRegular() {
			continue
		}
		if err := tightenFile(filepath.Join(filepath.Dir(path), name)); err != nil {
			return err
		}
	}
	return nil
}

// tightenFile changes the mode through the opened file, and only when it is the regular file
// the directory listed: a file swapped for a symlink after the listing is left alone.
func tightenFile(path string) error {
	listed, err := os.Lstat(path)
	if err != nil || !listed.Mode().IsRegular() || listed.Mode().Perm()&0o077 == 0 {
		return nil // a file gone or replaced since the listing is not ours to change
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("db: restrict %q: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil {
		return fmt.Errorf("db: restrict %q: %w", path, err)
	}
	if !os.SameFile(listed, opened) {
		return nil
	}
	if err := f.Chmod(listed.Mode().Perm() &^ 0o077); err != nil {
		return fmt.Errorf("db: restrict %q: %w", path, err)
	}
	return nil
}

func checkUserVersion(ctx context.Context, path string, maxVersion int) (err error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("db: stat database: %w", err)
	}
	probe, err := sql.Open("sqlite", fileURI(path)+"?mode=ro")
	if err != nil {
		return fmt.Errorf("db: open version probe: %w", err)
	}
	defer func() {
		if closeErr := probe.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("db: close version probe: %w", closeErr))
		}
	}()
	var version int
	if err := probe.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("db: read user_version: %w", err)
	}
	return refuseNewer(version, maxVersion)
}

// Read returns the read-only pool.
func (p *Pools) Read() *sql.DB { return p.read }

// Write returns the single-connection write pool, for the stores' write paths.
func (p *Pools) Write() *sql.DB { return p.write }

// Revision changes after any commit on another connection, including this pool's writer.
// SQLite's data_version is connection-local, so this observer keeps its own single-connection
// read-only pool until Close without consuming a slot from p.read.
func (p *Pools) Revision(ctx context.Context) (int64, error) {
	p.revisionMu.Lock()
	defer p.revisionMu.Unlock()
	if p.revisionClosed {
		return 0, fmt.Errorf("db: revision observer is closed")
	}
	if p.revisionConn == nil {
		dsn := fmt.Sprintf("%s?_pragma=busy_timeout(%d)&mode=ro", fileURI(p.path), busyTimeoutMS)
		revDB, err := sql.Open("sqlite", dsn)
		if err != nil {
			return 0, fmt.Errorf("db: open revision observer pool: %w", err)
		}
		revDB.SetMaxOpenConns(1)
		revDB.SetMaxIdleConns(1)
		revDB.SetConnMaxLifetime(0)
		conn, err := revDB.Conn(ctx)
		if err != nil {
			_ = revDB.Close()
			return 0, fmt.Errorf("db: open revision observer: %w", err)
		}
		p.revisionDB = revDB
		p.revisionConn = conn
	}
	var revision int64
	if err := p.revisionConn.QueryRowContext(ctx, "PRAGMA data_version").Scan(&revision); err != nil {
		return 0, fmt.Errorf("db: read revision: %w", err)
	}
	return revision, nil
}

// Close releases both pools. Safe to call on a partially-open Pools.
func (p *Pools) Close() error {
	var errs []error
	p.revisionMu.Lock()
	p.revisionClosed = true
	if p.revisionConn != nil {
		if err := p.revisionConn.Close(); err != nil {
			errs = append(errs, fmt.Errorf("db: close revision observer: %w", err))
		}
		p.revisionConn = nil
	}
	if p.revisionDB != nil {
		if err := p.revisionDB.Close(); err != nil {
			errs = append(errs, fmt.Errorf("db: close revision observer pool: %w", err))
		}
		p.revisionDB = nil
	}
	p.revisionMu.Unlock()
	if p.read != nil {
		if err := p.read.Close(); err != nil {
			errs = append(errs, fmt.Errorf("db: close read pool: %w", err))
		}
	}
	if p.write != nil {
		if err := p.write.Close(); err != nil {
			errs = append(errs, fmt.Errorf("db: close write pool: %w", err))
		}
	}
	if p.scratchDir != "" {
		if err := os.RemoveAll(p.scratchDir); err != nil {
			errs = append(errs, fmt.Errorf("db: remove scratch: %w", err))
		}
	}
	return errors.Join(errs...)
}

// journalMode reads PRAGMA journal_mode from a pool. Executing it on the write
// connection both materializes the file and reports the effective mode.
func journalMode(ctx context.Context, pool *sql.DB) (string, error) {
	var mode string
	if err := pool.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		return "", fmt.Errorf("query journal_mode: %w", err)
	}
	return mode, nil
}

// fileURI makes a SQLite file: URI for path. SQLite reads ? and # as URI delimiters and %
// as an escape, so a folder named "Bob#2" would otherwise open a different file.
func fileURI(path string) string {
	return "file:" + strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(path)
}

// OpenScratch opens a throwaway database for one computation, so a projection never writes a real
// file. It lives in a private directory under the OS temp dir (tmpfs on most Linux systems) and
// Close deletes it. It is a normal WAL file rather than an in-memory one: SQLite's memdb has no
// WAL, and its readers block behind any open write, which the state store's reads inside its write
// transactions would deadlock on. A scratch file takes no pre-migration backup.
func OpenScratch(ctx context.Context) (*Pools, error) {
	dir, err := os.MkdirTemp("", "twr-scratch-")
	if err != nil {
		return nil, fmt.Errorf("db: scratch dir: %w", err)
	}
	pools, err := Open(ctx, filepath.Join(dir, "scratch.db"))
	if err != nil {
		return nil, errors.Join(err, os.RemoveAll(dir))
	}
	pools.scratchDir = dir
	return pools, nil
}

// OpenReadOnly opens an existing database without creating or migrating it.
func OpenReadOnly(ctx context.Context, path string, maxVersion int) (*Pools, error) {
	if err := checkUserVersion(ctx, path, maxVersion); err != nil {
		return nil, err
	}
	read, err := sql.Open("sqlite", fileURI(path)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("db: open read-only pool: %w", err)
	}
	if err := read.PingContext(ctx); err != nil {
		_ = read.Close()
		return nil, fmt.Errorf("db: read-only database: %w", err)
	}
	return &Pools{read: read, path: path}, nil
}
