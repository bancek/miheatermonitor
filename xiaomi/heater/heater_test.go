package heater

import (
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
