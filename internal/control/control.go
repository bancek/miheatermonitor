// Package control implements the heater target-temperature hold policy. It
// contains no I/O so the same state machine can be driven by the CLI and by
// the service.
package control

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/bancek/miheatermonitor/xiaomi/heater"
)

// Default offsets for the hold policy. The policy raises the target by
// BoostOffset when the room falls below Setpoint-LowOffset, and restores the
// static target when the room reaches Setpoint+HighOffset.
const (
	DefaultLowOffset   = 0.5
	DefaultBoostOffset = 2.0
	DefaultHighOffset  = 1.0
)

// Config describes one hold policy.
type Config struct {
	Setpoint    float64 // static target temperature
	LowOffset   float64 // boost below Setpoint-LowOffset
	BoostOffset float64 // boosted target is Setpoint+BoostOffset
	HighOffset  float64 // restore at Setpoint+HighOffset
}

// DefaultConfig returns the standard policy for a setpoint.
func DefaultConfig(setpoint float64) Config {
	return Config{
		Setpoint:    setpoint,
		LowOffset:   DefaultLowOffset,
		BoostOffset: DefaultBoostOffset,
		HighOffset:  DefaultHighOffset,
	}
}

// Validate reports whether the policy is usable.
func (c Config) Validate() error {
	if !isFinite(c.Setpoint) {
		return errors.New("control: setpoint is not a finite number")
	}
	if c.Setpoint < heater.MinTargetTemperature || c.Setpoint > heater.MaxTargetTemperature {
		return fmt.Errorf(
			"control: setpoint %.2f is outside %.1f..%.1f",
			c.Setpoint, heater.MinTargetTemperature, heater.MaxTargetTemperature,
		)
	}
	for _, offset := range []struct {
		name  string
		value float64
	}{
		{"low offset", c.LowOffset},
		{"boost offset", c.BoostOffset},
		{"high offset", c.HighOffset},
	} {
		if !isFinite(offset.value) || offset.value <= 0 {
			return fmt.Errorf("control: %s must be a positive finite number", offset.name)
		}
	}
	if c.LowOffset >= c.HighOffset {
		return fmt.Errorf(
			"control: low offset %.2f must be less than high offset %.2f",
			c.LowOffset, c.HighOffset,
		)
	}
	if c.HighOffset >= c.BoostOffset {
		return fmt.Errorf(
			"control: high offset %.2f must be less than boost offset %.2f",
			c.HighOffset, c.BoostOffset,
		)
	}
	return nil
}

// State is the persisted policy state.
type State struct {
	Boosted bool
}

// Reading is one heater sample used by the policy.
type Reading struct {
	Available bool
	On        bool
	Room      float64
}

// Decision is the policy result for one reading.
type Decision struct {
	State  State
	Target float64
}

// Evaluate applies the hold policy. It never asks for a target below the
// setpoint: the policy only boosts when the room is cold and returns to the
// static target when it has warmed up.
func Evaluate(cfg Config, state State, reading Reading) Decision {
	if !reading.Available || !reading.On {
		return Decision{State: State{}, Target: cfg.Setpoint}
	}

	switch {
	case !state.Boosted && reading.Room < cfg.Setpoint-cfg.LowOffset:
		return Decision{
			State:  State{Boosted: true},
			Target: clamp(cfg.Setpoint + cfg.BoostOffset),
		}
	case state.Boosted && reading.Room >= cfg.Setpoint+cfg.HighOffset:
		return Decision{State: State{}, Target: cfg.Setpoint}
	case state.Boosted:
		return Decision{State: state, Target: clamp(cfg.Setpoint + cfg.BoostOffset)}
	default:
		return Decision{State: state, Target: cfg.Setpoint}
	}
}

// Reader supplies the current heater state.
type Reader interface {
	ReadState(ctx context.Context, did string) (heater.State, error)
}

// Writer applies a target temperature to the heater.
type Writer interface {
	SetTargetTemperature(ctx context.Context, did string, value float64) error
}

// Event describes one controller step.
type Event struct {
	Reading        Reading
	State          State
	Target         float64
	PreviousTarget float64
	HadTarget      bool
	Wrote          bool
}

// Controller drives one heater through the hold policy. It keeps the policy
// state and the last commanded target across steps.
type Controller struct {
	config Config
	did    string
	reader Reader
	writer Writer

	state  State
	target float64
	known  bool
}

// New constructs a controller. The config and device ID are required.
func New(config Config, did string, reader Reader, writer Writer) (*Controller, error) {
	if did == "" {
		return nil, errors.New("control: did is required")
	}
	if reader == nil || writer == nil {
		return nil, errors.New("control: reader and writer are required")
	}
	if err := config.Validate(); err != nil {
		return nil, err
	}
	return &Controller{
		config: config,
		did:    did,
		reader: reader,
		writer: writer,
	}, nil
}

// State returns the current policy state so callers can persist it.
func (c *Controller) State() State {
	return c.state
}

// Restore seeds the policy state from persisted storage.
func (c *Controller) Restore(state State) {
	c.state = state
}

// Step reads the heater once, evaluates the policy, and writes the target when
// it changed. It never writes while the heater is off or unavailable.
func (c *Controller) Step(ctx context.Context) (Event, error) {
	current, err := c.reader.ReadState(ctx, c.did)
	if err != nil {
		return Event{}, err
	}

	reading := Reading{
		Available: current.Available,
		On:        current.IsOn,
		Room:      current.CurrentTemperature,
	}
	decision := Evaluate(c.config, c.state, reading)
	event := Event{
		Reading:        reading,
		State:          decision.State,
		Target:         decision.Target,
		PreviousTarget: c.target,
		HadTarget:      c.known,
	}
	c.state = decision.State

	if !reading.Available || !reading.On {
		return event, nil
	}
	if c.known && decision.Target == c.target {
		return event, nil
	}
	if err := c.writer.SetTargetTemperature(ctx, c.did, decision.Target); err != nil {
		return event, err
	}
	c.target = decision.Target
	c.known = true
	event.Wrote = true
	return event, nil
}

func clamp(value float64) float64 {
	return min(max(value, heater.MinTargetTemperature), heater.MaxTargetTemperature)
}

func isFinite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
