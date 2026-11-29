package collector

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/bancek/miheatermonitor/internal/store"
	"github.com/bancek/miheatermonitor/xiaomi"
	"github.com/bancek/miheatermonitor/xiaomi/heater"
)

type fakeSource struct {
	devices []xiaomi.Device
	states  map[string]heater.State
	reauth  bool
	err     error
}

func (f *fakeSource) Discover(context.Context) ([]xiaomi.Device, error) {
	return f.devices, nil
}

func (f *fakeSource) ReadStates(context.Context, []string) (map[string]heater.State, error) {
	return f.states, f.err
}

func (f *fakeSource) ReauthRequired() bool { return f.reauth }

type fakeStore struct {
	devices      []xiaomi.Device
	measurements []store.Measurement
	status       store.CollectorStatus
}

func (f *fakeStore) Devices(context.Context) ([]xiaomi.Device, error) {
	return f.devices, nil
}

func (f *fakeStore) ReplaceDevices(_ context.Context, devices []xiaomi.Device) error {
	f.devices = devices
	return nil
}

func (f *fakeStore) InsertMeasurements(_ context.Context, measurements []store.Measurement) error {
	f.measurements = append(f.measurements, measurements...)
	return nil
}

func (f *fakeStore) UpdateCollectorStatus(_ context.Context, status store.CollectorStatus) error {
	f.status = status
	return nil
}

func (f *fakeStore) CollectorStatus(context.Context) (store.CollectorStatus, error) {
	return f.status, nil
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestPollWritesMeasurement(t *testing.T) {
	source := &fakeSource{
		devices: []xiaomi.Device{{DID: "a", Model: heater.Model}},
		states: map[string]heater.State{
			"a": {DID: "a", Available: true, IsOn: true, TargetTemperature: 20, CurrentTemperature: 19.5, Raw: map[string]string{}},
		},
	}
	repository := &fakeStore{devices: source.devices}
	collector := New(source, repository, testLogger(), time.Minute)

	collector.poll(context.Background(), false)

	if len(repository.measurements) != 1 {
		t.Fatalf("measurements = %d, want 1", len(repository.measurements))
	}
	if !repository.measurements[0].Available || repository.measurements[0].IsOn == nil || !*repository.measurements[0].IsOn {
		t.Fatalf("unexpected measurement: %+v", repository.measurements[0])
	}
	if !repository.status.CloudConnected || repository.status.LastSuccessAt == nil {
		t.Fatalf("unexpected status: %+v", repository.status)
	}
}

func TestPollStopsWhenReauthRequired(t *testing.T) {
	source := &fakeSource{reauth: true}
	repository := &fakeStore{}
	collector := New(source, repository, testLogger(), time.Minute)

	collector.poll(context.Background(), false)

	if len(repository.measurements) != 0 {
		t.Fatalf("measurements = %d, want 0", len(repository.measurements))
	}
	if repository.status.CloudConnected {
		t.Fatal("cloud connected = true, want false")
	}
	if repository.status.LastError == "" {
		t.Fatal("expected an error status")
	}
}
