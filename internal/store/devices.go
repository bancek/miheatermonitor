package store

import (
	"context"
	"fmt"
	"time"

	"github.com/bancek/miheatermonitor/xiaomi"
)

// Devices returns all discovered devices ordered by home, room, and name.
func (s *Store) Devices(ctx context.Context) ([]xiaomi.Device, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT did, name, model, spec_type, home_id, home_name,
		       room_id, room_name, pid, parent_id, online
		FROM devices
		ORDER BY home_name, room_name, name, did`)
	if err != nil {
		return nil, fmt.Errorf("query devices: %w", err)
	}
	defer rows.Close()

	var devices []xiaomi.Device
	for rows.Next() {
		var device xiaomi.Device
		var online int
		if err := rows.Scan(
			&device.DID,
			&device.Name,
			&device.Model,
			&device.SpecType,
			&device.HomeID,
			&device.HomeName,
			&device.RoomID,
			&device.RoomName,
			&device.PID,
			&device.ParentID,
			&online,
		); err != nil {
			return nil, fmt.Errorf("scan device: %w", err)
		}
		device.Online = online != 0
		devices = append(devices, device)
	}
	return devices, rows.Err()
}

// ReplaceDevices atomically replaces the device inventory. Measurements for
// removed devices are retained.
func (s *Store) ReplaceDevices(ctx context.Context, devices []xiaomi.Device) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin device transaction: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM devices`); err != nil {
		return fmt.Errorf("clear devices: %w", err)
	}
	now := time.Now().UTC().Unix()
	for _, device := range devices {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO devices (
				did, name, model, spec_type, home_id, home_name,
				room_id, room_name, pid, parent_id, online, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			device.DID,
			device.Name,
			device.Model,
			device.SpecType,
			device.HomeID,
			device.HomeName,
			device.RoomID,
			device.RoomName,
			device.PID,
			device.ParentID,
			boolInt(device.Online),
			now,
		); err != nil {
			return fmt.Errorf("upsert device %s: %w", device.DID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit devices: %w", err)
	}
	return nil
}
