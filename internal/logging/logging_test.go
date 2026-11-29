package logging

import (
	"context"
	"io"
	"testing"
)

type fakeSink struct {
	entries []Entry
}

func (f *fakeSink) InsertLog(_ context.Context, entry Entry) error {
	f.entries = append(f.entries, entry)
	return nil
}

func TestFanoutStoresEntry(t *testing.T) {
	sink := &fakeSink{}
	logger, err := New("debug", io.Discard, sink)
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("hello", "count", 2)
	if len(sink.entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(sink.entries))
	}
	entry := sink.entries[0]
	if entry.Message != "hello" || entry.Level != "INFO" {
		t.Fatalf("unexpected entry: %+v", entry)
	}
	if string(entry.Attrs) != `{"count":2}` {
		t.Fatalf("attrs = %s", entry.Attrs)
	}
}

func TestLevelFiltering(t *testing.T) {
	sink := &fakeSink{}
	logger, err := New("warn", io.Discard, sink)
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("hidden")
	logger.Warn("shown")
	if len(sink.entries) != 1 || sink.entries[0].Message != "shown" {
		t.Fatalf("entries = %+v", sink.entries)
	}
}
