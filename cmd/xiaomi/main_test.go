package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bancek/miheatermonitor/xiaomi"
	"github.com/bancek/miheatermonitor/xiaomi/heater"
)

func TestSelectHeater(t *testing.T) {
	heaters := []xiaomi.Device{
		{DID: "a", Model: "zhimi.heater.mc2a"},
		{DID: "b", Model: "zhimi.heater.mc2a"},
	}

	device, err := selectHeater(heaters, "b")
	if err != nil {
		t.Fatal(err)
	}
	if device.DID != "b" {
		t.Fatalf("DID = %q, want b", device.DID)
	}
}

func TestSelectHeaterRequiresDID(t *testing.T) {
	_, err := selectHeater([]xiaomi.Device{{DID: "a"}}, "")
	if err == nil || !strings.Contains(err.Error(), "-did") {
		t.Fatalf("error = %v, want a -did error", err)
	}
}

func TestSelectHeaterUnknownDID(t *testing.T) {
	_, err := selectHeater([]xiaomi.Device{{DID: "a"}, {DID: "b"}}, "c")
	if err == nil || !strings.Contains(err.Error(), "a, b") {
		t.Fatalf("error = %v, want the available IDs listed", err)
	}
}

func TestSelectHeaterNoDevices(t *testing.T) {
	_, err := selectHeater(nil, "a")
	if err == nil || !strings.Contains(err.Error(), "no supported heaters") {
		t.Fatalf("error = %v, want a no-heaters error", err)
	}
}

func TestWriteObserved(t *testing.T) {
	on := true
	off := false
	target := 20.5

	cases := []struct {
		name   string
		state  heater.State
		power  *bool
		target *float64
		want   bool
	}{
		{
			name:  "unavailable",
			state: heater.State{Available: false, IsOn: true},
			power: &on,
			want:  false,
		},
		{
			name:  "power matches",
			state: heater.State{Available: true, IsOn: true},
			power: &on,
			want:  true,
		},
		{
			name:  "power differs",
			state: heater.State{Available: true, IsOn: true},
			power: &off,
			want:  false,
		},
		{
			name:   "target matches",
			state:  heater.State{Available: true, TargetTemperature: 20.5},
			target: &target,
			want:   true,
		},
		{
			name:   "target rounded",
			state:  heater.State{Available: true, TargetTemperature: 21},
			target: &target,
			want:   true,
		},
		{
			name:   "target differs",
			state:  heater.State{Available: true, TargetTemperature: 19.9},
			target: &target,
			want:   false,
		},
		{
			name:   "power and target match",
			state:  heater.State{Available: true, IsOn: true, TargetTemperature: 20.4},
			power:  &on,
			target: &target,
			want:   true,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := writeObserved(test.state, test.power, test.target); got != test.want {
				t.Fatalf("writeObserved() = %t, want %t", got, test.want)
			}
		})
	}
}

func TestWaitForWriteConfirms(t *testing.T) {
	on := true
	states := []heater.State{
		{Available: true, IsOn: false},
		{Available: true, IsOn: false},
		{Available: true, IsOn: true},
	}
	calls := 0
	read := func(context.Context, []string) (map[string]heater.State, error) {
		index := calls
		if index >= len(states) {
			index = len(states) - 1
		}
		calls++
		return map[string]heater.State{"did": states[index]}, nil
	}

	result := waitForWrite(context.Background(), read, "did", &on, nil, time.Millisecond, time.Second)
	if !result.Confirmed {
		t.Fatal("write was not confirmed")
	}
	if !result.HasState {
		t.Fatal("no observed state")
	}
	if calls != len(states) {
		t.Fatalf("reads = %d, want %d", calls, len(states))
	}
}

func TestWaitForWriteTimesOut(t *testing.T) {
	on := true
	read := func(context.Context, []string) (map[string]heater.State, error) {
		return map[string]heater.State{"did": {Available: true, IsOn: false}}, nil
	}

	result := waitForWrite(context.Background(), read, "did", &on, nil, time.Millisecond, 5*time.Millisecond)
	if result.Confirmed {
		t.Fatal("write was confirmed without matching state")
	}
	if !result.HasState {
		t.Fatal("no observed state")
	}
	if result.Waited <= 0 {
		t.Fatalf("waited = %s, want > 0", result.Waited)
	}
}

func TestWaitForWriteDisabled(t *testing.T) {
	on := true
	result := waitForWrite(context.Background(), nil, "did", &on, nil, time.Second, 0)
	if result.Confirmed || result.HasState || result.Waited != 0 {
		t.Fatalf("unexpected result: %+v", result)
	}
}
