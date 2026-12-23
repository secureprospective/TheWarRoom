package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"os"
)

type RawBackupEntry struct {
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	UserVersion int    `json:"user_version"`
}

func probeVersion(ctx context.Context, path, options string) (int, error) {
	p, err := sql.Open("sqlite", fileURI(path)+options)
	if err != nil {
		return 0, fmt.Errorf("db: open backup probe: %w", err)
	}
	defer func() { _ = p.Close() }()
	var version int
	if err := p.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return 0, fmt.Errorf("db: backup version: %w", err)
	}
	return version, nil
}

func backupEntry(ctx context.Context, path, name string) (RawBackupEntry, error) {
	entry := RawBackupEntry{Name: name}
	info, err := os.Lstat(path)
	if err != nil {
		return entry, fmt.Errorf("db: stat backup: %w", err)
	}
	if !info.Mode().IsRegular() {
		return entry, fmt.Errorf("db: backup is not a regular file: %s", name)
	}
	f, err := os.Open(path)
	if err != nil {
		return entry, fmt.Errorf("db: read backup: %w", err)
	}
	defer func() { _ = f.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return entry, fmt.Errorf("db: hash backup: %w", err)
	}
	entry.Size, entry.SHA256 = info.Size(), hex.EncodeToString(hash.Sum(nil))
	entry.UserVersion, err = probeVersion(ctx, path, "?mode=ro&immutable=1")
	return entry, err
}

func syncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("db: open directory: %w", err)
	}
	defer func() { _ = f.Close() }()
	if err := f.Sync(); err != nil {
		return fmt.Errorf("db: sync directory: %w", err)
	}
	return nil
}

func syncFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("db: open for sync: %w", err)
	}
	defer func() { _ = f.Close() }()
	if err := f.Sync(); err != nil {
		return fmt.Errorf("db: sync file: %w", err)
	}
	return nil
}
