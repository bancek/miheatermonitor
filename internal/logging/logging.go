// Package logging fans slog records out to stderr and the SQLite log table.
package logging

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"
)

// Entry is one persisted log record.
type Entry struct {
	ID      int64           `json:"id"`
	Time    time.Time       `json:"time"`
	Level   string          `json:"level"`
	Message string          `json:"message"`
	Attrs   json.RawMessage `json:"attrs,omitempty"`
}

// Sink persists log entries. The SQLite store implements it.
type Sink interface {
	InsertLog(ctx context.Context, entry Entry) error
}

// ParseLevel parses debug, info, warn, or error.
func ParseLevel(value string) (slog.Level, error) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(strings.ToLower(strings.TrimSpace(value)))); err != nil {
		return 0, fmt.Errorf("invalid log level %q: %w", value, err)
	}
	return level, nil
}

// NewStderr is used during startup, before the database log sink exists.
func NewStderr(levelValue string, stderr io.Writer) (*slog.Logger, error) {
	level, err := ParseLevel(levelValue)
	if err != nil {
		return nil, err
	}
	return slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: level})), nil
}

// New builds a logger that writes to stderr and, when sink is non-nil, to the
// SQLite log table.
func New(levelValue string, stderr io.Writer, sink Sink) (*slog.Logger, error) {
	level, err := ParseLevel(levelValue)
	if err != nil {
		return nil, err
	}
	stderrHandler := slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: level})
	if sink == nil {
		return slog.New(stderrHandler), nil
	}
	dbHandler := &sqliteHandler{
		level:    level,
		sink:     sink,
		fallback: stderr,
	}
	return slog.New(&fanoutHandler{
		handlers: []slog.Handler{stderrHandler, dbHandler},
	}), nil
}

type fanoutHandler struct {
	handlers []slog.Handler
}

func (h *fanoutHandler) Enabled(ctx context.Context, level slog.Level) bool {
	for _, handler := range h.handlers {
		if handler.Enabled(ctx, level) {
			return true
		}
	}
	return false
}

func (h *fanoutHandler) Handle(ctx context.Context, record slog.Record) error {
	var firstErr error
	for _, handler := range h.handlers {
		if err := handler.Handle(ctx, record); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (h *fanoutHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	handlers := make([]slog.Handler, len(h.handlers))
	for i, handler := range h.handlers {
		handlers[i] = handler.WithAttrs(attrs)
	}
	return &fanoutHandler{handlers: handlers}
}

func (h *fanoutHandler) WithGroup(name string) slog.Handler {
	handlers := make([]slog.Handler, len(h.handlers))
	for i, handler := range h.handlers {
		handlers[i] = handler.WithGroup(name)
	}
	return &fanoutHandler{handlers: handlers}
}

type sqliteHandler struct {
	level    slog.Level
	sink     Sink
	fallback io.Writer
	attrs    []slog.Attr
	groups   []string
}

func (h *sqliteHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level
}

func (h *sqliteHandler) Handle(ctx context.Context, record slog.Record) error {
	values := map[string]any{}
	for _, attr := range h.attrs {
		values[attr.Key] = attrValue(attr.Value)
	}
	record.Attrs(func(attr slog.Attr) bool {
		values[attr.Key] = attrValue(attr.Value)
		return true
	})
	for i := len(h.groups) - 1; i >= 0; i-- {
		values = map[string]any{h.groups[i]: values}
	}
	attrs, err := json.Marshal(values)
	if err != nil {
		attrs = []byte(`{}`)
	}
	entry := Entry{
		Time:    record.Time,
		Level:   record.Level.String(),
		Message: record.Message,
		Attrs:   attrs,
	}
	// The HTTP event middleware logs after the response, when the request
	// context may already be canceled. Persist against a non-canceled context.
	if err := h.sink.InsertLog(context.WithoutCancel(ctx), entry); err != nil && h.fallback != nil {
		fmt.Fprintf(h.fallback, "log insert failed: %v\n", err)
	}
	return nil
}

func (h *sqliteHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	clone := *h
	clone.attrs = append(append([]slog.Attr{}, h.attrs...), attrs...)
	return &clone
}

func (h *sqliteHandler) WithGroup(name string) slog.Handler {
	clone := *h
	clone.groups = append(append([]string{}, h.groups...), name)
	return &clone
}

func attrValue(value slog.Value) any {
	value = value.Resolve()
	switch value.Kind() {
	case slog.KindGroup:
		group := map[string]any{}
		for _, attr := range value.Group() {
			group[attr.Key] = attrValue(attr.Value)
		}
		return group
	case slog.KindTime:
		return value.Time().UTC()
	default:
		return value.Any()
	}
}
