// Package pruner periodically deletes log rows older than the retention period.
package pruner

import (
	"context"
	"log/slog"
	"time"
)

// LogStore deletes log entries older than a cutoff.
type LogStore interface {
	PruneLogs(ctx context.Context, before time.Time) (int64, error)
}

// Pruner owns the log-retention goroutine.
type Pruner struct {
	store     LogStore
	logger    *slog.Logger
	retention time.Duration
	interval  time.Duration
}

// New creates a pruner with the configured retention and prune interval.
func New(store LogStore, logger *slog.Logger, retention, interval time.Duration) *Pruner {
	return &Pruner{
		store:     store,
		logger:    logger,
		retention: retention,
		interval:  interval,
	}
}

// Run prunes immediately, then on the configured interval until ctx is done.
func (p *Pruner) Run(ctx context.Context) error {
	p.prune(ctx)

	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			p.prune(ctx)
		}
	}
}

func (p *Pruner) prune(ctx context.Context) {
	before := time.Now().UTC().Add(-p.retention)
	deleted, err := p.store.PruneLogs(ctx, before)
	if err != nil {
		p.logger.Error("prune logs", "error", err)
		return
	}
	if deleted > 0 {
		p.logger.Info("pruned logs", "deleted", deleted)
	}
}
