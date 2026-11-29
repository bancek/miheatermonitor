package pruner

import (
	"context"
	"log/slog"
	"time"
)

type LogStore interface {
	PruneLogs(ctx context.Context, before time.Time) (int64, error)
}

type Pruner struct {
	store     LogStore
	logger    *slog.Logger
	retention time.Duration
	interval  time.Duration
}

func New(store LogStore, logger *slog.Logger, retention, interval time.Duration) *Pruner {
	return &Pruner{
		store:     store,
		logger:    logger,
		retention: retention,
		interval:  interval,
	}
}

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
