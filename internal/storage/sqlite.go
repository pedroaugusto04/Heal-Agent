package storage

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"

	_ "modernc.org/sqlite"
)

//go:embed migrations/001_init.sql
var initialSchema string

//go:embed migrations/002_workflow_jobs.sql
var migrationV2 string

const schemaVersion = 2

type SQLite struct {
	db *sql.DB
}

func Open(ctx context.Context, path string) (*SQLite, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}
	const pragmas = "_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)"
	uri := url.URL{Scheme: "file", Path: path, RawQuery: pragmas}
	// SQLite must reserve auto-vacuum pages before switching a new database file into WAL mode.
	if err := initialize(ctx, uri.String()); err != nil {
		return nil, fmt.Errorf("initialize SQLite: %w", err)
	}
	uri.RawQuery += "&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, fmt.Errorf("open SQLite: %w", err)
	}
	db.SetMaxOpenConns(1)
	var mode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		return nil, fmt.Errorf("read SQLite journal mode: %w", closeAfterError(db, err))
	}
	if mode != "wal" {
		return nil, closeAfterError(db, fmt.Errorf("SQLite returned journal mode %q", mode))
	}
	return &SQLite{db: db}, nil
}

func (s *SQLite) Close() error {
	return s.db.Close()
}

func initialize(ctx context.Context, dsn string) error {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	return closeAfterError(db, transaction(ctx, db, func(tx *sql.Tx) error {
		return initializeSchema(ctx, tx)
	}))
}

func initializeSchema(ctx context.Context, tx *sql.Tx) error {
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == 0 {
		var hasSchema bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema)").Scan(&hasSchema); err != nil {
			return err
		}
		if hasSchema {
			return requireSchemaVersion(version)
		}
		if _, err := tx.ExecContext(ctx, initialSchema); err != nil {
			return fmt.Errorf("create heal-agent schema: %w", err)
		}
		if _, err := tx.ExecContext(ctx, migrationV2); err != nil {
			return fmt.Errorf("apply migration v2: %w", err)
		}
		_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", schemaVersion))
		return err
	}
	if version == 1 {
		if _, err := tx.ExecContext(ctx, migrationV2); err != nil {
			return fmt.Errorf("apply migration v2: %w", err)
		}
		_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", schemaVersion))
		return err
	}
	return requireSchemaVersion(version)
}

func requireSchemaVersion(version int) error {
	if version == schemaVersion {
		return nil
	}
	return fmt.Errorf("unsupported heal-agent schema version %d (expected %d); point HEAL_AGENT_DB_PATH to a new database", version, schemaVersion)
}

func transaction(ctx context.Context, db *sql.DB, work func(*sql.Tx) error) (err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if rollback := tx.Rollback(); !errors.Is(rollback, sql.ErrTxDone) {
			err = errors.Join(err, rollback)
		}
	}()
	if err := work(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func closeAfterError(db *sql.DB, err error) error {
	if err == nil {
		return db.Close()
	}
	return errors.Join(err, db.Close())
}
