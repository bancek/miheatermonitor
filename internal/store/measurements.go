package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Measurement is one heater sample. Nil optional fields represent values the
// device did not report.
type Measurement struct {
	DID                string
	TS                 time.Time
	Available          bool
	IsOn               *bool
	TargetTemperature  *float64
	CurrentTemperature *float64
}

// HistoryPoint is one raw or aggregated chart point.
type HistoryPoint struct {
	TS                 time.Time
	Available          bool
	IsOn               *bool
	TargetTemperature  *float64
	CurrentTemperature *float64
}

// InsertMeasurements writes one row per heater sample in a transaction.
func (s *Store) InsertMeasurements(ctx context.Context, measurements []Measurement) error {
	if len(measurements) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin measurements transaction: %w", err)
	}
	defer tx.Rollback()

	for _, measurement := range measurements {
		var isOn, target, current any
		if measurement.IsOn != nil {
			isOn = boolInt(*measurement.IsOn)
		}
		if measurement.TargetTemperature != nil {
			target = *measurement.TargetTemperature
		}
		if measurement.CurrentTemperature != nil {
			current = *measurement.CurrentTemperature
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO measurements (
				did, ts, available, is_on, target_temperature, current_temperature
			) VALUES (?, ?, ?, ?, ?, ?)`,
			measurement.DID,
			measurement.TS.UTC().Unix(),
			boolInt(measurement.Available),
			isOn,
			target,
			current,
		); err != nil {
			return fmt.Errorf("insert measurement for %s: %w", measurement.DID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit measurements: %w", err)
	}
	return nil
}

// LatestMeasurements returns the newest sample for every device.
func (s *Store) LatestMeasurements(ctx context.Context) (map[string]Measurement, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT m.did, m.ts, m.available, m.is_on, m.target_temperature, m.current_temperature
		FROM measurements m
		JOIN (
			SELECT did, MAX(ts) AS ts
			FROM measurements
			GROUP BY did
		) latest ON latest.did = m.did AND latest.ts = m.ts`)
	if err != nil {
		return nil, fmt.Errorf("query latest measurements: %w", err)
	}
	defer rows.Close()

	result := map[string]Measurement{}
	for rows.Next() {
		measurement, err := scanMeasurement(rows)
		if err != nil {
			return nil, err
		}
		result[measurement.DID] = measurement
	}
	return result, rows.Err()
}

func scanMeasurement(scanner interface{ Scan(...any) error }) (Measurement, error) {
	var measurement Measurement
	var ts int64
	var available int
	var isOn sql.NullInt64
	var target, current sql.NullFloat64
	if err := scanner.Scan(
		&measurement.DID, &ts, &available, &isOn, &target, &current,
	); err != nil {
		return Measurement{}, fmt.Errorf("scan measurement: %w", err)
	}
	measurement.TS = unixTime(ts)
	measurement.Available = available != 0
	if isOn.Valid {
		value := isOn.Int64 != 0
		measurement.IsOn = &value
	}
	if target.Valid {
		value := target.Float64
		measurement.TargetTemperature = &value
	}
	if current.Valid {
		value := current.Float64
		measurement.CurrentTemperature = &value
	}
	return measurement, nil
}

// History returns raw points when interval is zero, otherwise buckets the
// range. Temperatures are averaged per bucket and booleans take the max.
func (s *Store) History(
	ctx context.Context,
	did string,
	from, to time.Time,
	interval time.Duration,
) ([]HistoryPoint, error) {
	if interval <= 0 {
		return s.rawHistory(ctx, did, from, to)
	}
	bucket := int64(interval.Seconds())
	if bucket < 1 {
		bucket = 1
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT (ts / ?) * ? AS bucket_ts,
		       MAX(available), MAX(is_on),
		       AVG(target_temperature), AVG(current_temperature)
		FROM measurements
		WHERE did = ? AND ts >= ? AND ts <= ?
		GROUP BY bucket_ts
		ORDER BY bucket_ts`,
		bucket, bucket, did, from.UTC().Unix(), to.UTC().Unix(),
	)
	if err != nil {
		return nil, fmt.Errorf("query history: %w", err)
	}
	defer rows.Close()
	return scanHistory(rows)
}

func (s *Store) rawHistory(
	ctx context.Context,
	did string,
	from, to time.Time,
) ([]HistoryPoint, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT ts, available, is_on, target_temperature, current_temperature
		FROM measurements
		WHERE did = ? AND ts >= ? AND ts <= ?
		ORDER BY ts`,
		did, from.UTC().Unix(), to.UTC().Unix(),
	)
	if err != nil {
		return nil, fmt.Errorf("query raw history: %w", err)
	}
	defer rows.Close()
	return scanHistory(rows)
}

func scanHistory(rows *sql.Rows) ([]HistoryPoint, error) {
	var points []HistoryPoint
	for rows.Next() {
		var point HistoryPoint
		var ts int64
		var available int
		var isOn sql.NullInt64
		var target, current sql.NullFloat64
		if err := rows.Scan(&ts, &available, &isOn, &target, &current); err != nil {
			return nil, fmt.Errorf("scan history: %w", err)
		}
		point.TS = unixTime(ts)
		point.Available = available != 0
		if isOn.Valid {
			value := isOn.Int64 != 0
			point.IsOn = &value
		}
		if target.Valid {
			value := target.Float64
			point.TargetTemperature = &value
		}
		if current.Valid {
			value := current.Float64
			point.CurrentTemperature = &value
		}
		points = append(points, point)
	}
	return points, rows.Err()
}
