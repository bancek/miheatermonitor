// Package store owns the SQLite schema and all durable application queries.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	_ "modernc.org/sqlite"
)

// Store wraps the SQLite connection.
type Store struct {
	db *sql.DB
}

// Open creates the database directory if needed and opens SQLite with WAL,
// foreign keys, and the configured busy timeout.
func Open(path string, busyTimeout time.Duration, maxOpenConns int) (*Store, error) {
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create database directory: %w", err)
		}
	}
	dsn := fmt.Sprintf(
		"file:%s?_pragma=busy_timeout(%s)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)",
		path,
		strconv.FormatInt(busyTimeout.Milliseconds(), 10),
	)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(maxOpenConns)
	db.SetMaxIdleConns(maxOpenConns)
	if err := db.PingContext(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	return &Store{db: db}, nil
}

// Close closes the underlying database.
func (s *Store) Close() error {
	return s.db.Close()
}

// Ping checks database connectivity for the health endpoint.
func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

// Migrate creates the application tables and indexes. It is idempotent.
func (s *Store) Migrate(ctx context.Context) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS xiaomi_credentials (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			encrypted_blob BLOB NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS devices (
			did TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			model TEXT NOT NULL DEFAULT '',
			spec_type TEXT NOT NULL DEFAULT '',
			home_id TEXT NOT NULL DEFAULT '',
			home_name TEXT NOT NULL DEFAULT '',
			room_id TEXT NOT NULL DEFAULT '',
			room_name TEXT NOT NULL DEFAULT '',
			pid TEXT NOT NULL DEFAULT '',
			parent_id TEXT NOT NULL DEFAULT '',
			online INTEGER NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS measurements (
			id INTEGER PRIMARY KEY,
			did TEXT NOT NULL,
			ts INTEGER NOT NULL,
			available INTEGER NOT NULL,
			is_on INTEGER,
			target_temperature REAL,
			current_temperature REAL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_measurements_did_ts
			ON measurements(did, ts)`,
		`CREATE TABLE IF NOT EXISTS collector_status (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			last_poll_at INTEGER,
			last_success_at INTEGER,
			last_error TEXT NOT NULL DEFAULT '',
			cloud_connected INTEGER NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ts INTEGER NOT NULL,
			level TEXT NOT NULL,
			message TEXT NOT NULL,
			attrs TEXT NOT NULL DEFAULT '{}'
		)`,
		`CREATE INDEX IF NOT EXISTS idx_logs_ts ON logs(ts)`,
	}
	for _, statement := range statements {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	return nil
}

func unixOrNil(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.UTC().Unix()
}

func unixTime(value int64) time.Time {
	return time.Unix(value, 0).UTC()
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
