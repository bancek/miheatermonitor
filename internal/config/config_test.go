package config

import (
	"testing"
	"time"
)

func validConfig() Config {
	return Config{
		ListenAddr:            ":8080",
		LogLevel:              "info",
		PasswordHash:          "$2a$10$not-a-real-hash",
		SessionSecret:         "01234567890123456789012345678901",
		SessionTTL:            720 * time.Hour,
		CookieSecure:          true,
		LoginMaxAttempts:      5,
		LoginWindow:           5 * time.Minute,
		DBPath:                "./data/heater.db",
		DBEncryptionKey:       "key",
		DBBusyTimeout:         5 * time.Second,
		DBMaxOpenConns:        1,
		CollectorInterval:     time.Minute,
		XiaomiTimeout:         30 * time.Second,
		LogRetention:          7 * 24 * time.Hour,
		LogPruneInterval:      time.Hour,
		HTTPReadHeaderTimeout: 5 * time.Second,
		HTTPReadTimeout:       15 * time.Second,
		HTTPWriteTimeout:      30 * time.Second,
		HTTPIdleTimeout:       60 * time.Second,
		HTTPShutdownTimeout:   10 * time.Second,
	}
}

func TestValidate(t *testing.T) {
	if err := validConfig().Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidateRejectsMissingSecrets(t *testing.T) {
	cfg := validConfig()
	cfg.PasswordHash = ""
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected missing password hash error")
	}
	cfg = validConfig()
	cfg.SessionSecret = "short"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected short session secret error")
	}
	cfg = validConfig()
	cfg.DBEncryptionKey = ""
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected missing encryption key error")
	}
}

func TestTrimQuotes(t *testing.T) {
	cases := map[string]string{
		`$2a$10$hash`:      `$2a$10$hash`,
		`'$2a$10$hash'`:    `$2a$10$hash`,
		`"$2a$10$hash"`:    `$2a$10$hash`,
		`  '$2a$10$hash' `: `$2a$10$hash`,
	}
	for input, want := range cases {
		if got := trimQuotes(input); got != want {
			t.Fatalf("trimQuotes(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestValidateRejectsBadIntervals(t *testing.T) {
	cfg := validConfig()
	cfg.CollectorInterval = 0
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected collector interval error")
	}
	cfg = validConfig()
	cfg.LogRetention = 0
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected log retention error")
	}
}
