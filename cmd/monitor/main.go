package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/bancek/events/v2"
	"github.com/joho/godotenv"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/sync/errgroup"

	"github.com/bancek/miheatermonitor/internal/collector"
	"github.com/bancek/miheatermonitor/internal/config"
	"github.com/bancek/miheatermonitor/internal/credentials"
	"github.com/bancek/miheatermonitor/internal/logging"
	"github.com/bancek/miheatermonitor/internal/pruner"
	"github.com/bancek/miheatermonitor/internal/store"
	"github.com/bancek/miheatermonitor/internal/web"
	"github.com/bancek/miheatermonitor/xiaomi"
)

func main() {
	hashPassword := flag.String("hash-password", "", "print a bcrypt hash for APP_PASSWORD_HASH and exit")
	flag.Parse()

	if *hashPassword != "" {
		hash, err := bcrypt.GenerateFromPassword([]byte(*hashPassword), bcrypt.DefaultCost)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(string(hash))
		return
	}

	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("load .env: %w", err)
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	stderrLogger, err := logging.NewStderr(cfg.LogLevel, os.Stderr)
	if err != nil {
		return err
	}
	stderrLogger.Info("starting", "db_path", cfg.DBPath, "listen_addr", cfg.ListenAddr)

	db, err := store.Open(cfg.DBPath, cfg.DBBusyTimeout, cfg.DBMaxOpenConns)
	if err != nil {
		return err
	}
	defer db.Close()

	ctx := context.Background()
	if err := db.Migrate(ctx); err != nil {
		return err
	}

	logger, err := logging.New(cfg.LogLevel, os.Stderr, db)
	if err != nil {
		return err
	}

	cipher, err := credentials.NewCipher(cfg.DBEncryptionKey)
	if err != nil {
		return err
	}
	creds, err := db.LoadCredentials(ctx, cipher)
	if err != nil {
		return err
	}

	client := xiaomi.NewClient(
		xiaomi.Config{
			PassToken: creds.PassToken,
			UserID:    creds.UserID,
		},
		xiaomi.WithTimeout(cfg.XiaomiTimeout),
	)

	collectorService := collector.New(
		collector.NewClientSource(client),
		db,
		logger,
		cfg.CollectorInterval,
	)
	prunerService := pruner.New(db, logger, cfg.LogRetention, cfg.LogPruneInterval)

	webServer, err := web.New(web.Config{
		CookieSecure:     cfg.CookieSecure,
		SessionTTL:       cfg.SessionTTL,
		PasswordHash:     cfg.PasswordHash,
		SessionSecret:    cfg.SessionSecret,
		LoginMaxAttempts: cfg.LoginMaxAttempts,
		LoginWindow:      cfg.LoginWindow,
		TrustForwarded:   cfg.TrustForwardedFor,
		XiaomiTimeout:    cfg.XiaomiTimeout,
	}, db, client, collectorService.Trigger, cipher, logger)
	if err != nil {
		return err
	}

	eventsMiddleware := events.NewHTTPMiddleware(webServer.Handler(), logger)
	eventsMiddleware.TrustForwardedFor = cfg.TrustForwardedFor
	eventsMiddleware.RequestIDHeaderKey = cfg.RequestIDHeader

	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           eventsMiddleware,
		ReadHeaderTimeout: cfg.HTTPReadHeaderTimeout,
		ReadTimeout:       cfg.HTTPReadTimeout,
		WriteTimeout:      cfg.HTTPWriteTimeout,
		IdleTimeout:       cfg.HTTPIdleTimeout,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}

	ctx, stop := signal.NotifyContext(
		context.Background(), os.Interrupt, syscall.SIGTERM,
	)
	defer stop()

	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error { return collectorService.Run(groupCtx) })
	group.Go(func() error { return prunerService.Run(groupCtx) })
	group.Go(func() error {
		logger.Info("http server listening", "addr", cfg.ListenAddr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	})
	group.Go(func() error {
		<-groupCtx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.HTTPShutdownTimeout)
		defer cancel()
		return httpServer.Shutdown(shutdownCtx)
	})

	err = group.Wait()
	if err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	logger.Info("shutdown complete")
	return nil
}
