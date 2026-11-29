// Package config loads and validates all operational settings from environment
// variables.
package config

import (
	"fmt"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
)

// Config contains every tunable used by the monitor process. Defaults are
// applied by caarlos0/env; secrets have no defaults and must be supplied.
type Config struct {
	ListenAddr string `env:"APP_LISTEN_ADDR" envDefault:":8080"`
	LogLevel   string `env:"APP_LOG_LEVEL" envDefault:"info"`

	PasswordHash     string        `env:"APP_PASSWORD_HASH"`
	SessionSecret    string        `env:"SESSION_SECRET"`
	SessionTTL       time.Duration `env:"SESSION_TTL" envDefault:"720h"`
	CookieSecure     bool          `env:"COOKIE_SECURE" envDefault:"true"`
	LoginMaxAttempts int           `env:"LOGIN_MAX_ATTEMPTS" envDefault:"5"`
	LoginWindow      time.Duration `env:"LOGIN_WINDOW" envDefault:"5m"`

	DBPath          string        `env:"DB_PATH" envDefault:"./data/heater.db"`
	DBEncryptionKey string        `env:"DB_ENCRYPTION_KEY"`
	DBBusyTimeout   time.Duration `env:"DB_BUSY_TIMEOUT" envDefault:"5s"`
	DBMaxOpenConns  int           `env:"DB_MAX_OPEN_CONNS" envDefault:"1"`

	CollectorInterval time.Duration `env:"COLLECTOR_INTERVAL" envDefault:"60s"`
	XiaomiTimeout     time.Duration `env:"XIAOMI_TIMEOUT" envDefault:"30s"`

	LogRetention     time.Duration `env:"LOG_RETENTION" envDefault:"168h"`
	LogPruneInterval time.Duration `env:"LOG_PRUNE_INTERVAL" envDefault:"1h"`

	HTTPReadHeaderTimeout time.Duration `env:"HTTP_READ_HEADER_TIMEOUT" envDefault:"5s"`
	HTTPReadTimeout       time.Duration `env:"HTTP_READ_TIMEOUT" envDefault:"15s"`
	HTTPWriteTimeout      time.Duration `env:"HTTP_WRITE_TIMEOUT" envDefault:"30s"`
	HTTPIdleTimeout       time.Duration `env:"HTTP_IDLE_TIMEOUT" envDefault:"60s"`
	HTTPShutdownTimeout   time.Duration `env:"HTTP_SHUTDOWN_TIMEOUT" envDefault:"10s"`

	TrustForwardedFor bool   `env:"TRUST_FORWARDED_FOR" envDefault:"true"`
	RequestIDHeader   string `env:"REQUEST_ID_HEADER" envDefault:"X-Request-Id"`
}

// Load reads configuration from the environment, normalizes quoted secrets,
// and validates the result.
func Load() (Config, error) {
	var cfg Config
	if err := env.Parse(&cfg); err != nil {
		return Config{}, fmt.Errorf("parse environment: %w", err)
	}
	// godotenv strips quotes from .env values, while Docker's --env-file does
	// not. Accept either form for the secrets that commonly need quoting.
	cfg.PasswordHash = trimQuotes(cfg.PasswordHash)
	cfg.SessionSecret = trimQuotes(cfg.SessionSecret)
	cfg.DBEncryptionKey = trimQuotes(cfg.DBEncryptionKey)
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func trimQuotes(value string) string {
	value = strings.TrimSpace(value)
	if len(value) >= 2 {
		first, last := value[0], value[len(value)-1]
		if (first == '\'' && last == '\'') || (first == '"' && last == '"') {
			return value[1 : len(value)-1]
		}
	}
	return value
}

// Validate rejects missing secrets and non-positive durations or limits.
func (c Config) Validate() error {
	if strings.TrimSpace(c.ListenAddr) == "" {
		return fmt.Errorf("APP_LISTEN_ADDR is required")
	}
	switch strings.ToLower(strings.TrimSpace(c.LogLevel)) {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("APP_LOG_LEVEL must be debug, info, warn, or error")
	}
	if strings.TrimSpace(c.PasswordHash) == "" {
		return fmt.Errorf("APP_PASSWORD_HASH is required")
	}
	if len(c.SessionSecret) < 32 {
		return fmt.Errorf("SESSION_SECRET must be at least 32 characters")
	}
	if c.SessionTTL <= 0 {
		return fmt.Errorf("SESSION_TTL must be positive")
	}
	if c.LoginMaxAttempts < 1 {
		return fmt.Errorf("LOGIN_MAX_ATTEMPTS must be at least 1")
	}
	if c.LoginWindow <= 0 {
		return fmt.Errorf("LOGIN_WINDOW must be positive")
	}
	if strings.TrimSpace(c.DBPath) == "" {
		return fmt.Errorf("DB_PATH is required")
	}
	if strings.TrimSpace(c.DBEncryptionKey) == "" {
		return fmt.Errorf("DB_ENCRYPTION_KEY is required")
	}
	if c.DBBusyTimeout <= 0 {
		return fmt.Errorf("DB_BUSY_TIMEOUT must be positive")
	}
	if c.DBMaxOpenConns < 1 {
		return fmt.Errorf("DB_MAX_OPEN_CONNS must be at least 1")
	}
	if c.CollectorInterval <= 0 {
		return fmt.Errorf("COLLECTOR_INTERVAL must be positive")
	}
	if c.XiaomiTimeout <= 0 {
		return fmt.Errorf("XIAOMI_TIMEOUT must be positive")
	}
	if c.LogRetention <= 0 {
		return fmt.Errorf("LOG_RETENTION must be positive")
	}
	if c.LogPruneInterval <= 0 {
		return fmt.Errorf("LOG_PRUNE_INTERVAL must be positive")
	}
	if c.HTTPReadHeaderTimeout <= 0 ||
		c.HTTPReadTimeout <= 0 ||
		c.HTTPWriteTimeout <= 0 ||
		c.HTTPIdleTimeout <= 0 ||
		c.HTTPShutdownTimeout <= 0 {
		return fmt.Errorf("HTTP timeouts must be positive")
	}
	return nil
}
