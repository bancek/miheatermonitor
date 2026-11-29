package pruner

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"
)

type fakeStore struct {
	before  time.Time
	deleted int64
}

func (f *fakeStore) PruneLogs(_ context.Context, before time.Time) (int64, error) {
	f.before = before
	return f.deleted, nil
}

func TestPruneUsesRetention(t *testing.T) {
	store := &fakeStore{deleted: 3}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	pruner := New(store, logger, 7*24*time.Hour, time.Hour)

	beforeCall := time.Now().UTC()
	pruner.prune(context.Background())
	afterCall := time.Now().UTC()

	wantMin := beforeCall.Add(-7 * 24 * time.Hour)
	wantMax := afterCall.Add(-7 * 24 * time.Hour)
	if store.before.Before(wantMin) || store.before.After(wantMax) {
		t.Fatalf("prune cutoff = %s, want between %s and %s", store.before, wantMin, wantMax)
	}
}
