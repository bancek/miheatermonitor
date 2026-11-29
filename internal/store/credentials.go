package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/bancek/miheatermonitor/internal/credentials"
)

// LoadCredentials returns the decrypted credentials, or zero values when none
// have been saved yet.
func (s *Store) LoadCredentials(ctx context.Context, cipher *credentials.Cipher) (credentials.Credentials, error) {
	var blob []byte
	err := s.db.QueryRowContext(ctx,
		`SELECT encrypted_blob FROM xiaomi_credentials WHERE id = 1`,
	).Scan(&blob)
	if errors.Is(err, sql.ErrNoRows) {
		return credentials.Credentials{}, nil
	}
	if err != nil {
		return credentials.Credentials{}, fmt.Errorf("load credentials: %w", err)
	}
	return cipher.Decrypt(blob)
}

// SaveCredentials encrypts and upserts the single credential row.
func (s *Store) SaveCredentials(ctx context.Context, cipher *credentials.Cipher, value credentials.Credentials) error {
	blob, err := cipher.Encrypt(value)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO xiaomi_credentials (id, encrypted_blob, updated_at)
		VALUES (1, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			encrypted_blob = excluded.encrypted_blob,
			updated_at = excluded.updated_at`,
		blob, time.Now().UTC().Unix(),
	)
	if err != nil {
		return fmt.Errorf("save credentials: %w", err)
	}
	return nil
}
