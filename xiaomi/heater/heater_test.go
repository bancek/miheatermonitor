package heater

import (
	"context"
	"math"
	"testing"

	"github.com/bancek/miheatermonitor/xiaomi"
)

func ptr(value string) *string { return &value }

func TestStateFromBatch(t *testing.T) {
	state, err := stateFromBatch("did", map[string]*string{
		PropIsOn:               ptr("true"),
		PropTargetTemperature:  ptr("19.0"),
		PropCurrentTemperature: ptr("18.72"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !state.Available || !state.IsOn {
		t.Fatalf("unexpected availability/on state: %+v", state)
	}
	if state.TargetTemperature != 19.0 || state.CurrentTemperature != 18.72 {
		t.Fatalf("unexpected temperatures: %+v", state)
	}
	if state.Raw[PropCurrentTemperature] != "18.72" {
		t.Fatalf("raw value = %q", state.Raw[PropCurrentTemperature])
	}
}

func TestStateOffline(t *testing.T) {
	state, err := stateFromBatch("did", map[string]*string{
		PropIsOn:               nil,
		PropTargetTemperature:  nil,
		PropCurrentTemperature: nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	if state.Available {
		t.Fatal("Available = true, want false")
	}
}

func TestStateRejectsInvalidFloat(t *testing.T) {
	_, err := stateFromBatch("did", map[string]*string{
		PropIsOn:               ptr("true"),
		PropTargetTemperature:  ptr("not-a-number"),
		PropCurrentTemperature: ptr("18.72"),
	})
	if err == nil {
		t.Fatal("expected a parse error")
	}
}

func TestParseBool(t *testing.T) {
	for _, value := range []string{"true", "1", "yes", "on", " TRUE "} {
		if !parseBool(value) {
			t.Fatalf("parseBool(%q) = false", value)
		}
	}
	for _, value := range []string{"false", "0", "no", "off", ""} {
		if parseBool(value) {
			t.Fatalf("parseBool(%q) = true", value)
		}
	}
}

func TestFilterAndDIDs(t *testing.T) {
	devices := []xiaomi.Device{
		{DID: "a", Model: Model},
		{DID: "b", Model: "other"},
		{DID: "c", Model: Model},
	}
	heaters := Filter(devices)
	if len(heaters) != 2 {
		t.Fatalf("Filter returned %d devices, want 2", len(heaters))
	}
	dids := DIDs(heaters)
	if len(dids) != 2 || dids[0] != "a" || dids[1] != "c" {
		t.Fatalf("DIDs = %v", dids)
	}
}

type fakeWriter struct {
	calls [][]xiaomi.PropSet
	err   error
}

func (f *fakeWriter) SetProps(_ context.Context, props []xiaomi.PropSet) ([]xiaomi.SetResult, error) {
	f.calls = append(f.calls, props)
	return nil, f.err
}

func TestWritePower(t *testing.T) {
	writer := &fakeWriter{}
	ctx := context.Background()

	if err := TurnOn(ctx, writer, "did"); err != nil {
		t.Fatal(err)
	}
	if err := TurnOff(ctx, writer, "did"); err != nil {
		t.Fatal(err)
	}
	if len(writer.calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(writer.calls))
	}
	assertProp(t, writer.calls[0], 1, true)
	assertProp(t, writer.calls[1], 1, false)
}

func TestWriteTargetTemperature(t *testing.T) {
	writer := &fakeWriter{}
	if err := SetTargetTemperature(context.Background(), writer, "did", 20.5); err != nil {
		t.Fatal(err)
	}
	if len(writer.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(writer.calls))
	}
	assertProp(t, writer.calls[0], 5, 20.5)
}

func TestWriteTargetTemperatureBounds(t *testing.T) {
	for _, value := range []float64{17.9, 28.1, math.NaN(), math.Inf(1)} {
		writer := &fakeWriter{}
		if err := SetTargetTemperature(context.Background(), writer, "did", value); err == nil {
			t.Fatalf("SetTargetTemperature(%v) accepted an out-of-range value", value)
		}
		if len(writer.calls) != 0 {
			t.Fatalf("SetTargetTemperature(%v) wrote %d calls", value, len(writer.calls))
		}
	}
}

func TestWriteCombined(t *testing.T) {
	writer := &fakeWriter{}
	power := true
	target := 22.0

	if err := Write(context.Background(), writer, "did", &power, &target); err != nil {
		t.Fatal(err)
	}
	if len(writer.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(writer.calls))
	}
	if len(writer.calls[0]) != 2 {
		t.Fatalf("props = %d, want 2", len(writer.calls[0]))
	}
	assertProp(t, writer.calls[0], 1, true)
	assertProp(t, writer.calls[0], 5, 22.0)
}

func TestWriteRequiresDeviceAndProperties(t *testing.T) {
	if err := Write(context.Background(), &fakeWriter{}, "", nil, nil); err == nil {
		t.Fatal("Write accepted an empty did")
	}
	if err := Write(context.Background(), &fakeWriter{}, "did", nil, nil); err == nil {
		t.Fatal("Write accepted no properties")
	}
}

func assertProp(t *testing.T, props []xiaomi.PropSet, piid int, value any) {
	t.Helper()
	for _, prop := range props {
		if prop.SIID == 2 && prop.PIID == piid {
			if prop.Value != value {
				t.Fatalf("prop.2.%d value = %v, want %v", piid, prop.Value, value)
			}
			return
		}
	}
	t.Fatalf("prop.2.%d not found in %+v", piid, props)
}
