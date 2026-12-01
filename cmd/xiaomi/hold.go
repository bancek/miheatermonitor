package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/bancek/miheatermonitor/internal/control"
	"github.com/bancek/miheatermonitor/xiaomi"
	"github.com/bancek/miheatermonitor/xiaomi/heater"
)

const holdStatusInterval = 10 * time.Minute

type holdOptions struct {
	Setpoint    float64
	LowOffset   float64
	BoostOffset float64
	HighOffset  float64
	Interval    time.Duration
}

func runHold(ctx context.Context, client *xiaomi.Client, did string, opts holdOptions) error {
	config := control.Config{
		Setpoint:    opts.Setpoint,
		LowOffset:   opts.LowOffset,
		BoostOffset: opts.BoostOffset,
		HighOffset:  opts.HighOffset,
	}
	controller, err := control.New(config, did, heaterReader{client: client}, heaterWriter{client: client})
	if err != nil {
		return err
	}

	logger := log.New(os.Stdout, "", log.LstdFlags)
	logger.Printf(
		"hold: did=%s setpoint=%.2f low=%.2f boost=%.2f high=%.2f interval=%s",
		did, config.Setpoint, config.LowOffset, config.BoostOffset, config.HighOffset, opts.Interval,
	)

	ticker := time.NewTicker(opts.Interval)
	defer ticker.Stop()
	var lastLog time.Time
	var lastErr string
	var lastErrAt time.Time

	for {
		event, err := controller.Step(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			message := err.Error()
			if message != lastErr || time.Since(lastErrAt) >= holdStatusInterval {
				logHoldError(logger, err)
				lastErr = message
				lastErrAt = time.Now()
			}
		} else {
			lastErr = ""
			if event.Wrote {
				logHoldWrite(logger, event)
				lastLog = time.Now()
			} else if time.Since(lastLog) >= holdStatusInterval {
				logger.Printf(
					"hold: room=%.2f target=%.2f boosted=%t on=%t available=%t",
					event.Reading.Room, event.Target, event.State.Boosted,
					event.Reading.On, event.Reading.Available,
				)
				lastLog = time.Now()
			}
		}

		select {
		case <-ctx.Done():
			logger.Printf("hold: stopping")
			return nil
		case <-ticker.C:
		}
	}
}

func logHoldWrite(logger *log.Logger, event control.Event) {
	switch {
	case !event.HadTarget:
		logger.Printf("target set to %.2f (room %.2f)", event.Target, event.Reading.Room)
	case event.State.Boosted:
		logger.Printf(
			"boost on: target %.2f -> %.2f (room %.2f)",
			event.PreviousTarget, event.Target, event.Reading.Room,
		)
	default:
		logger.Printf(
			"boost off: target %.2f -> %.2f (room %.2f)",
			event.PreviousTarget, event.Target, event.Reading.Room,
		)
	}
}

func logHoldError(logger *log.Logger, err error) {
	if errors.Is(err, xiaomi.ErrReauthRequired) {
		logger.Printf("hold: Xiaomi reauthentication required; refresh credentials and restart: %v", err)
		return
	}
	logger.Printf("hold: error: %v", err)
}

type heaterReader struct {
	client *xiaomi.Client
}

func (r heaterReader) ReadState(ctx context.Context, did string) (heater.State, error) {
	states, err := heater.ReadStates(ctx, r.client, []string{did}, heater.DefaultProps)
	if err != nil {
		return heater.State{}, err
	}
	state, ok := states[did]
	if !ok {
		return heater.State{}, fmt.Errorf("no state returned for heater %s", did)
	}
	return state, nil
}

type heaterWriter struct {
	client *xiaomi.Client
}

func (w heaterWriter) SetTargetTemperature(ctx context.Context, did string, value float64) error {
	return heater.SetTargetTemperature(ctx, w.client, did, value)
}
