package db

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	modernsqlite "modernc.org/sqlite"
)

type onlineBackuper interface {
	NewBackup(string) (*modernsqlite.Backup, error)
}

// BackupFile creates an atomic, transactionally consistent SQLite backup. It
// uses SQLite's online backup API: the same mechanism behind sqlite3 .backup,
// so it is safe while Valet is serving requests.
func BackupFile(ctx context.Context, source *sql.DB, destination string) (retErr error) {
	if destination == "" {
		return fmt.Errorf("backup destination is required")
	}
	dir := filepath.Dir(destination)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create backup directory: %w", err)
	}

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(destination)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temporary backup: %w", err)
	}
	tmpPath := tmp.Name()
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("close temporary backup: %w", err)
	}
	defer func() {
		if retErr != nil {
			os.Remove(tmpPath)
		}
	}()

	conn, err := source.Conn(ctx)
	if err != nil {
		return fmt.Errorf("reserve source connection: %w", err)
	}
	defer conn.Close()

	err = conn.Raw(func(driverConn any) error {
		backuper, ok := driverConn.(onlineBackuper)
		if !ok {
			return fmt.Errorf("sqlite driver does not support online backups")
		}
		backup, err := backuper.NewBackup(tmpPath)
		if err != nil {
			return err
		}
		for more := true; more; {
			more, err = backup.Step(-1)
			if err != nil {
				backup.Finish()
				return err
			}
		}
		return backup.Finish()
	})
	if err != nil {
		return fmt.Errorf("copy database: %w", err)
	}
	if err := CheckIntegrity(ctx, tmpPath); err != nil {
		return fmt.Errorf("verify new backup: %w", err)
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		return fmt.Errorf("protect new backup: %w", err)
	}
	if err := os.Rename(tmpPath, destination); err != nil {
		return fmt.Errorf("publish backup: %w", err)
	}
	return nil
}

// RestoreFile verifies a backup, copies it atomically into place, and refuses
// to replace an existing database unless overwrite is explicit.
func RestoreFile(ctx context.Context, backupPath, destination string, overwrite bool) error {
	if backupPath == "" || destination == "" {
		return fmt.Errorf("backup source and restore destination are required")
	}
	if same, err := sameFilePath(backupPath, destination); err != nil {
		return err
	} else if same {
		return fmt.Errorf("backup and restore destination are the same file")
	}
	if err := CheckIntegrity(ctx, backupPath); err != nil {
		return fmt.Errorf("verify backup before restore: %w", err)
	}
	if _, err := os.Stat(destination); err == nil && !overwrite {
		return fmt.Errorf("%s already exists; pass --force to replace it", destination)
	} else if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("inspect restore destination: %w", err)
	}

	source, err := sql.Open("sqlite", "file:"+backupPath+"?mode=ro")
	if err != nil {
		return fmt.Errorf("open backup for restore: %w", err)
	}
	defer source.Close()
	return BackupFile(ctx, source, destination)
}

// CheckIntegrity runs SQLite's full integrity check and verifies that the core
// wear-history table exists.
func CheckIntegrity(ctx context.Context, path string) error {
	conn, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer conn.Close()

	var result string
	if err := conn.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&result); err != nil {
		return fmt.Errorf("run integrity check: %w", err)
	}
	if result != "ok" {
		return fmt.Errorf("integrity check returned %q", result)
	}
	var outfits int
	if err := conn.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='outfits'`).Scan(&outfits); err != nil {
		return fmt.Errorf("inspect schema: %w", err)
	}
	if outfits != 1 {
		return fmt.Errorf("not a Valet database: outfits table is missing")
	}
	return nil
}

func sameFilePath(a, b string) (bool, error) {
	aa, err := filepath.Abs(a)
	if err != nil {
		return false, fmt.Errorf("resolve backup path: %w", err)
	}
	bb, err := filepath.Abs(b)
	if err != nil {
		return false, fmt.Errorf("resolve restore path: %w", err)
	}
	return filepath.Clean(aa) == filepath.Clean(bb), nil
}
