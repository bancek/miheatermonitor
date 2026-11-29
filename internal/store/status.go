package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// CollectorStatus is the single-row operational status shown on the dashboard.
type CollectorStatus struct {
	LastPollAt     *time.Time
	LastSuccessAt  *time.Time
	LastError      string
	CloudConnected bool
	UpdatedAt      time.Time
}

// UpdateCollectorStatus upserts the single status row.
func (s *Store) UpdateCollectorStatus(ctx context.Context, status CollectorStatus) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO collector_status (
			id, last_poll_at, last_success_at, last_error, cloud_connected, updated_at
		) VALUES (1, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			last_poll_at = excluded.last_poll_at,
			last_success_at = excluded.last_success_at,
			last_error = excluded.last_error,
			cloud_connected = excluded.cloud_connected,
			updated_at = excluded.updated_at`,
		unixOrNil(status.LastPollAt),
		unixOrNil(status.LastSuccessAt),
		status.LastError,
		boolInt(status.CloudConnected),
		status.UpdatedAt.UTC().Unix(),
	)
	if err != nil {
		return fmt.Errorf("update collector status: %w", err)
	}
	return nil
}

// CollectorStatus returns the current status, or a zero value if no poll has
// run yet.
func (s *Store) CollectorStatus(ctx context.Context) (CollectorStatus, error) {
	var status CollectorStatus
	var lastPoll, lastSuccess sql.NullInt64
	var cloudConnected int
	var updated int64
	err := s.db.QueryRowContext(ctx, `
		SELECT last_poll_at, last_success_at, last_error, cloud_connected, updated_at
		FROM collector_status WHERE id = 1`,
	).Scan(&lastPoll, &lastSuccess, &status.LastError, &cloudConnected, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return CollectorStatus{}, nil
	}
	if err != nil {
		return CollectorStatus{}, fmt.Errorf("load collector status: %w", err)
	}
	if lastPoll.Valid {
		value := unixTime(lastPoll.Int64)
		status.LastPollAt = &value
	}
	if lastSuccess.Valid {
		value := unixTime(lastSuccess.Int64)
		status.LastSuccessAt = &value
	}
	status.CloudConnected = cloudConnected != 0
	status.UpdatedAt = unixTime(updated)
	return status, nil
}
