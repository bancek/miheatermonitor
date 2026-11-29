package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/bancek/miheatermonitor/internal/logging"
)

func (s *Store) InsertLog(ctx context.Context, entry logging.Entry) error {
	attrs := entry.Attrs
	if len(attrs) == 0 {
		attrs = json.RawMessage(`{}`)
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO logs (ts, level, message, attrs)
		VALUES (?, ?, ?, ?)`,
		entry.Time.UTC().Unix(),
		entry.Level,
		entry.Message,
		string(attrs),
	)
	if err != nil {
		return fmt.Errorf("insert log: %w", err)
	}
	return nil
}

func (s *Store) LogsAfter(ctx context.Context, after int64, limit int) ([]logging.Entry, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, ts, level, message, attrs
		FROM logs
		WHERE id > ?
		ORDER BY id
		LIMIT ?`,
		after, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("query logs: %w", err)
	}
	defer rows.Close()
	return scanLogs(rows)
}

func (s *Store) LogsLatest(ctx context.Context, limit int) ([]logging.Entry, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, ts, level, message, attrs
		FROM logs
		ORDER BY id DESC
		LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("query latest logs: %w", err)
	}
	defer rows.Close()
	return scanLogs(rows)
}

func scanLogs(rows *sql.Rows) ([]logging.Entry, error) {
	var entries []logging.Entry
	for rows.Next() {
		var entry logging.Entry
		var ts int64
		var attrs string
		if err := rows.Scan(&entry.ID, &ts, &entry.Level, &entry.Message, &attrs); err != nil {
			return nil, fmt.Errorf("scan log: %w", err)
		}
		entry.Time = unixTime(ts)
		entry.Attrs = json.RawMessage(attrs)
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

func (s *Store) PruneLogs(ctx context.Context, before time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx, `DELETE FROM logs WHERE ts < ?`, before.UTC().Unix())
	if err != nil {
		return 0, fmt.Errorf("prune logs: %w", err)
	}
	return result.RowsAffected()
}
