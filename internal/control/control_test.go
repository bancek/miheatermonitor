package control

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/bancek/miheatermonitor/xiaomi/heater"
)

func TestEvaluate(t *testing.T) {
	config := DefaultConfig(20)
	cases := []struct {
		name       string
		state      State
		reading    Reading
		wantState  State
		wantTarget float64
	}{
		{
			name:       "off resets boost",
			state:      State{Boosted: true},
			reading:    Reading{Available: true, Room: 19},
			wantState:  State{},
			wantTarget: 20,
		},
		{
			name:       "unavailable resets boost",
			state:      State{Boosted: true},
			reading:    Reading{On: true, Room: 19},
			wantState:  State{},
			wantTarget: 20,
		},
		{
			name:       "cold triggers boost",
			state:      State{},
			reading:    Reading{Available: true, On: true, Room: 19.4},
			wantState:  State{Boosted: true},
			wantTarget: 22,
		},
		{
			name:       "low threshold is strict",
			state:      State{},
			reading:    Reading{Available: true, On: true, Room: 19.5},
			wantState:  State{},
			wantTarget: 20,
		},
		{
			name:       "warm inside band stays static",
			state:      State{},
			reading:    Reading{Available: true, On: true, Room: 20.2},
			wantState:  State{},
			wantTarget: 20,
		},
		{
			name:       "boosted below exit stays boosted",
			state:      State{Boosted: true},
			reading:    Reading{Available: true, On: true, Room: 20.9},
			wantState:  State{Boosted: true},
			wantTarget: 22,
		},
		{
			name:       "boosted at exit restores static",
			state:      State{Boosted: true},
			reading:    Reading{Available: true, On: true, Room: 21},
			wantState:  State{},
			wantTarget: 20,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			decision := Evaluate(config, test.state, test.reading)
			if decision.State != test.wantState {
				t.Fatalf("state = %+v, want %+v", decision.State, test.wantState)
			}
			if decision.Target != test.wantTarget {
				t.Fatalf("target = %.2f, want %.2f", decision.Target, test.wantTarget)
			}
		})
	}

	t.Run("boost is clamped to the maximum", func(t *testing.T) {
		decision := Evaluate(DefaultConfig(27), State{}, Reading{Available: true, On: true, Room: 26})
		if decision.Target != 28 {
			t.Fatalf("target = %.2f, want 28", decision.Target)
		}
	})
}

func TestConfigValidate(t *testing.T) {
	cases := []struct {
		name    string
		config  Config
		wantErr bool
	}{
		{"default", DefaultConfig(20), false},
		{"minimum setpoint", DefaultConfig(18), false},
		{"maximum setpoint", DefaultConfig(28), false},
		{"NaN setpoint", Config{Setpoint: math.NaN(), LowOffset: 0.5, BoostOffset: 2, HighOffset: 1}, true},
		{"low setpoint", DefaultConfig(17.9), true},
		{"high setpoint", DefaultConfig(28.1), true},
		{"zero low offset", Config{Setpoint: 20, LowOffset: 0, BoostOffset: 2, HighOffset: 1}, true},
		{"low above high", Config{Setpoint: 20, LowOffset: 1.5, BoostOffset: 2, HighOffset: 1}, true},
		{"high equals boost", Config{Setpoint: 20, LowOffset: 0.5, BoostOffset: 1, HighOffset: 1}, true},
		{"infinite boost", Config{Setpoint: 20, LowOffset: 0.5, BoostOffset: math.Inf(1), HighOffset: 1}, true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			err := test.config.Validate()
			if test.wantErr && err == nil {
				t.Fatal("expected an error")
			}
			if !test.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

type fakeReader struct {
	states []heater.State
	err    error
	index  int
}

func (f *fakeReader) ReadState(context.Context, string) (heater.State, error) {
	if f.err != nil {
		return heater.State{}, f.err
	}
	if f.index >= len(f.states) {
		return f.states[len(f.states)-1], nil
	}
	state := f.states[f.index]
	f.index++
	return state, nil
}

type fakeWriter struct {
	targets []float64
	err     error
}

func (f *fakeWriter) SetTargetTemperature(_ context.Context, _ string, value float64) error {
	if f.err != nil {
		return f.err
	}
	f.targets = append(f.targets, value)
	return nil
}

func heaterState(on bool, room float64) heater.State {
	return heater.State{
		Available:          true,
		IsOn:               on,
		CurrentTemperature: room,
	}
}

func TestControllerStep(t *testing.T) {
	reader := &fakeReader{states: []heater.State{
		heaterState(true, 20.0),  // first step writes the static target
		heaterState(true, 20.0),  // steady, no write
		heaterState(true, 19.4),  // boost
		heaterState(true, 20.5),  // still boosted, no write
		heaterState(true, 21.0),  // restore
		heaterState(false, 22.0), // off, no write and reset
		heaterState(true, 19.0),  // boost again
	}}
	writer := &fakeWriter{}

	controller, err := New(DefaultConfig(20), "did", reader, writer)
	if err != nil {
		t.Fatal(err)
	}

	var events []Event
	for range 7 {
		event, err := controller.Step(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}

	wantTargets := []float64{20, 22, 20, 22}
	if len(writer.targets) != len(wantTargets) {
		t.Fatalf("writes = %v, want %v", writer.targets, wantTargets)
	}
	for i, want := range wantTargets {
		if writer.targets[i] != want {
			t.Fatalf("write %d = %.2f, want %.2f", i, writer.targets[i], want)
		}
	}

	if !events[0].Wrote || events[0].HadTarget {
		t.Fatalf("first event = %+v", events[0])
	}
	if !events[2].Wrote || !events[2].State.Boosted {
		t.Fatalf("boost event = %+v", events[2])
	}
	if !events[4].Wrote || events[4].State.Boosted {
		t.Fatalf("restore event = %+v", events[4])
	}
	if events[5].Wrote || events[5].State.Boosted {
		t.Fatalf("off event = %+v", events[5])
	}
	if !controller.State().Boosted {
		t.Fatal("controller state was not boosted after the final step")
	}
}

func TestControllerWriterErrorRetries(t *testing.T) {
	reader := &fakeReader{states: []heater.State{heaterState(true, 19.4)}}
	writer := &fakeWriter{err: errors.New("write failed")}

	controller, err := New(DefaultConfig(20), "did", reader, writer)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := controller.Step(context.Background()); err == nil {
		t.Fatal("expected the writer error")
	}

	writer.err = nil
	event, err := controller.Step(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !event.Wrote {
		t.Fatal("retry did not write")
	}
	if len(writer.targets) != 1 || writer.targets[0] != 22 {
		t.Fatalf("targets = %v, want [22]", writer.targets)
	}
}

func TestControllerReaderError(t *testing.T) {
	reader := &fakeReader{err: errors.New("read failed")}
	controller, err := New(DefaultConfig(20), "did", reader, &fakeWriter{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := controller.Step(context.Background()); err == nil {
		t.Fatal("expected the reader error")
	}
}

func TestNewValidation(t *testing.T) {
	reader := &fakeReader{states: []heater.State{heaterState(true, 20)}}
	writer := &fakeWriter{}

	if _, err := New(DefaultConfig(20), "", reader, writer); err == nil {
		t.Fatal("empty did was accepted")
	}
	if _, err := New(DefaultConfig(20), "did", nil, writer); err == nil {
		t.Fatal("nil reader was accepted")
	}
	if _, err := New(DefaultConfig(20), "did", reader, nil); err == nil {
		t.Fatal("nil writer was accepted")
	}
	if _, err := New(DefaultConfig(17), "did", reader, writer); err == nil {
		t.Fatal("invalid config was accepted")
	}
}

func TestRestore(t *testing.T) {
	controller, err := New(DefaultConfig(20), "did", &fakeReader{}, &fakeWriter{})
	if err != nil {
		t.Fatal(err)
	}
	controller.Restore(State{Boosted: true})
	if !controller.State().Boosted {
		t.Fatal("Boosted was not restored")
	}
}
