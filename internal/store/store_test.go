package store

import (
	"context"
	"encoding/base64"
	"path/filepath"
	"testing"
	"time"

	"github.com/bancek/miheatermonitor/internal/credentials"
	"github.com/bancek/miheatermonitor/internal/logging"
	"github.com/bancek/miheatermonitor/xiaomi"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	store, err := Open(path, 5*time.Second, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return store
}

func testCipher(t *testing.T) *credentials.Cipher {
	t.Helper()
	key := make([]byte, 32)
	cipher, err := credentials.NewCipher(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	return cipher
}

func TestCredentialsRoundTrip(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	cipher := testCipher(t)

	empty, err := store.LoadCredentials(ctx, cipher)
	if err != nil {
		t.Fatal(err)
	}
	if empty.PassToken != "" || empty.UserID != "" {
		t.Fatalf("expected empty credentials, got %+v", empty)
	}

	want := credentials.Credentials{PassToken: "pass", UserID: "user"}
	if err := store.SaveCredentials(ctx, cipher, want); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadCredentials(ctx, cipher)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestDevicesAndMeasurements(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)

	devices := []xiaomi.Device{
		{DID: "a", Name: "Heater A", Model: "zhimi.heater.mc2a", Online: true},
		{DID: "b", Name: "Heater B", Model: "zhimi.heater.mc2a"},
	}
	if err := store.ReplaceDevices(ctx, devices); err != nil {
		t.Fatal(err)
	}
	gotDevices, err := store.Devices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotDevices) != 2 {
		t.Fatalf("devices = %d, want 2", len(gotDevices))
	}

	now := time.Now().UTC().Truncate(time.Second)
	on := true
	target := 21.5
	current := 18.75
	if err := store.InsertMeasurements(ctx, []Measurement{{
		DID:                "a",
		TS:                 now,
		Available:          true,
		IsOn:               &on,
		TargetTemperature:  &target,
		CurrentTemperature: &current,
	}}); err != nil {
		t.Fatal(err)
	}
	latest, err := store.LatestMeasurements(ctx)
	if err != nil {
		t.Fatal(err)
	}
	measurement := latest["a"]
	if !measurement.Available || measurement.IsOn == nil || !*measurement.IsOn {
		t.Fatalf("unexpected latest measurement: %+v", measurement)
	}
	if measurement.TargetTemperature == nil || *measurement.TargetTemperature != target {
		t.Fatalf("target = %v", measurement.TargetTemperature)
	}

	history, err := store.History(ctx, "a", now.Add(-time.Minute), now.Add(time.Minute), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 {
		t.Fatalf("history points = %d, want 1", len(history))
	}
}

func TestStatusAndLogs(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)

	now := time.Now().UTC().Truncate(time.Second)
	if err := store.UpdateCollectorStatus(ctx, CollectorStatus{
		LastPollAt:     &now,
		LastSuccessAt:  &now,
		CloudConnected: true,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatal(err)
	}
	status, err := store.CollectorStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !status.CloudConnected || status.LastPollAt == nil {
		t.Fatalf("unexpected status: %+v", status)
	}

	entry := logging.Entry{
		Time:    now,
		Level:   "INFO",
		Message: "test",
		Attrs:   []byte(`{"a":1}`),
	}
	if err := store.InsertLog(ctx, entry); err != nil {
		t.Fatal(err)
	}
	entry.Message = "second"
	if err := store.InsertLog(ctx, entry); err != nil {
		t.Fatal(err)
	}
	entries, err := store.LogsAfter(ctx, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Message != "test" || entries[1].Message != "second" {
		t.Fatalf("entries = %+v", entries)
	}
	latest, err := store.LogsLatest(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(latest) != 2 || latest[0].Message != "second" {
		t.Fatalf("latest entries = %+v", latest)
	}

	if _, err := store.PruneLogs(ctx, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	entries, err = store.LogsAfter(ctx, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("entries after prune = %d, want 0", len(entries))
	}
}
