package db

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

type Store struct {
	writer *sql.DB
	reader *sql.DB
}

func Open(dbPath string, maxSizeMB int) (*Store, error) {
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		if dir := filepath.Dir(dbPath); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o750); err != nil {
				return nil, fmt.Errorf("create db dir: %w", err)
			}
		}
	}

	// Calculate SQLite max_page_count assuming default 4096-byte page size.
	maxPages := (maxSizeMB * 1024 * 1024) / 4096
	if maxPages < 4096 {
		maxPages = 4096
	}

	writerDSN := buildDSN(dbPath, false)
	writer, err := sql.Open("sqlite", writerDSN)
	if err != nil {
		return nil, fmt.Errorf("open writer db: %w", err)
	}
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)

	pragmas := []string{
		"PRAGMA journal_mode = WAL;",
		"PRAGMA busy_timeout = 5000;",
		"PRAGMA synchronous = NORMAL;",
		"PRAGMA foreign_keys = ON;",
		"PRAGMA temp_store = MEMORY;",
		fmt.Sprintf("PRAGMA max_page_count = %d;", maxPages),
	}
	for _, p := range pragmas {
		if _, err := writer.Exec(p); err != nil {
			_ = writer.Close()
			return nil, fmt.Errorf("apply pragma %q: %w", p, err)
		}
	}

	var reader *sql.DB
	if dbPath == ":memory:" {
		reader = writer
	} else {
		readerDSN := buildDSN(dbPath, true)
		reader, err = sql.Open("sqlite", readerDSN)
		if err != nil {
			_ = writer.Close()
			return nil, fmt.Errorf("open reader db: %w", err)
		}
		reader.SetMaxOpenConns(4)
		reader.SetMaxIdleConns(2)
		for _, p := range []string{
			"PRAGMA busy_timeout = 5000;",
			"PRAGMA query_only = ON;",
			"PRAGMA foreign_keys = ON;",
		} {
			if _, err := reader.Exec(p); err != nil {
				_ = reader.Close()
				_ = writer.Close()
				return nil, fmt.Errorf("apply reader pragma %q: %w", p, err)
			}
		}
	}

	s := &Store{writer: writer, reader: reader}
	if err := s.migrate(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

func buildDSN(dbPath string, readOnly bool) string {
	if dbPath == ":memory:" {
		return ":memory:"
	}
	if strings.HasPrefix(dbPath, "file:") {
		return dbPath
	}
	mode := "rwc"
	if readOnly {
		mode = "ro"
	}
	return fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&mode=%s", dbPath, mode)
}

func (s *Store) Close() error {
	var firstErr error
	if s.reader != nil && s.reader != s.writer {
		if err := s.reader.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if s.writer != nil {
		if err := s.writer.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (s *Store) Ping(ctx context.Context) error {
	var one int
	return s.reader.QueryRowContext(ctx, "SELECT 1").Scan(&one)
}

// Backup performs a consistent online SQLite backup via VACUUM INTO without stopping traffic.
func (s *Store) Backup(ctx context.Context, dstPath string) error {
	if dstPath == "" {
		return fmt.Errorf("backup destination path is required")
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o750); err != nil {
		return err
	}
	_ = os.Remove(dstPath)
	_, err := s.writer.ExecContext(ctx, "VACUUM INTO ?", dstPath)
	return err
}
