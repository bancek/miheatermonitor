package collector

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/bancek/miheatermonitor/internal/store"
	"github.com/bancek/miheatermonitor/xiaomi"
	"github.com/bancek/miheatermonitor/xiaomi/heater"
)

type Source interface {
	Discover(ctx context.Context) ([]xiaomi.Device, error)
	ReadStates(ctx context.Context, dids []string) (map[string]heater.State, error)
	ReauthRequired() bool
}

type Store interface {
	Devices(ctx context.Context) ([]xiaomi.Device, error)
	ReplaceDevices(ctx context.Context, devices []xiaomi.Device) error
	InsertMeasurements(ctx context.Context, measurements []store.Measurement) error
	UpdateCollectorStatus(ctx context.Context, status store.CollectorStatus) error
	CollectorStatus(ctx context.Context) (store.CollectorStatus, error)
}

type ClientSource struct {
	client *xiaomi.Client
}

func NewClientSource(client *xiaomi.Client) *ClientSource {
	return &ClientSource{client: client}
}

func (s *ClientSource) Discover(ctx context.Context) ([]xiaomi.Device, error) {
	return s.client.ListDevices(ctx)
}

func (s *ClientSource) ReadStates(ctx context.Context, dids []string) (map[string]heater.State, error) {
	return heater.ReadStates(ctx, s.client, dids, heater.DefaultProps)
}

func (s *ClientSource) ReauthRequired() bool {
	return s.client.ReauthRequired()
}

type Collector struct {
	source   Source
	store    Store
	logger   *slog.Logger
	interval time.Duration
	refresh  chan struct{}
}

func New(source Source, store Store, logger *slog.Logger, interval time.Duration) *Collector {
	return &Collector{
		source:   source,
		store:    store,
		logger:   logger,
		interval: interval,
		refresh:  make(chan struct{}, 1),
	}
}

func (c *Collector) Trigger() {
	select {
	case c.refresh <- struct{}{}:
	default:
	}
}

func (c *Collector) Run(ctx context.Context) error {
	c.poll(ctx, true)

	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			c.poll(ctx, false)
		case <-c.refresh:
			c.poll(ctx, true)
		}
	}
}

func (c *Collector) poll(ctx context.Context, discover bool) {
	started := time.Now().UTC()
	now := started

	if c.source.ReauthRequired() {
		c.fail(ctx, now, "Xiaomi reauthentication required")
		return
	}

	if discover {
		if err := c.discover(ctx); err != nil {
			c.fail(ctx, now, authMessage(err))
			return
		}
	}

	devices, err := c.store.Devices(ctx)
	if err != nil {
		c.logger.Error("load devices", "error", err)
		c.fail(ctx, now, "load devices")
		return
	}
	heaters := heater.Filter(devices)
	if len(heaters) == 0 {
		if !discover {
			if err := c.discover(ctx); err != nil {
				c.fail(ctx, now, authMessage(err))
				return
			}
			devices, err = c.store.Devices(ctx)
			if err != nil {
				c.fail(ctx, now, "load devices")
				return
			}
			heaters = heater.Filter(devices)
		}
		if len(heaters) == 0 {
			c.fail(ctx, now, "no heaters found")
			return
		}
	}

	states, err := c.source.ReadStates(ctx, heater.DIDs(heaters))
	if err != nil {
		if errors.Is(err, xiaomi.ErrReauthRequired) {
			c.fail(ctx, now, "Xiaomi reauthentication required")
			return
		}
		c.logger.Error("read heater states", "error", err)
		c.fail(ctx, now, err.Error())
		return
	}

	measurements := make([]store.Measurement, 0, len(heaters))
	for _, device := range heaters {
		state := states[device.DID]
		measurement := store.Measurement{
			DID:       device.DID,
			TS:        now,
			Available: state.Available,
		}
		if state.Available {
			isOn := state.IsOn
			target := state.TargetTemperature
			current := state.CurrentTemperature
			measurement.IsOn = &isOn
			measurement.TargetTemperature = &target
			measurement.CurrentTemperature = &current
		}
		measurements = append(measurements, measurement)
	}
	if err := c.store.InsertMeasurements(ctx, measurements); err != nil {
		c.logger.Error("insert measurements", "error", err)
		c.fail(ctx, now, "insert measurements")
		return
	}

	status := store.CollectorStatus{
		LastPollAt:     &now,
		LastSuccessAt:  &now,
		CloudConnected: true,
		UpdatedAt:      now,
	}
	if err := c.store.UpdateCollectorStatus(ctx, status); err != nil {
		c.logger.Error("update collector status", "error", err)
		return
	}
	c.logger.Info("poll complete",
		"heaters", len(heaters),
		"duration_ms", time.Since(started).Milliseconds(),
	)
}

func (c *Collector) discover(ctx context.Context) error {
	devices, err := c.source.Discover(ctx)
	if err != nil {
		return err
	}
	if err := c.store.ReplaceDevices(ctx, devices); err != nil {
		return err
	}
	c.logger.Debug("device discovery complete", "devices", len(devices))
	return nil
}

func authMessage(err error) string {
	if errors.Is(err, xiaomi.ErrReauthRequired) {
		return "Xiaomi reauthentication required"
	}
	return err.Error()
}

func (c *Collector) fail(ctx context.Context, now time.Time, message string) {
	previous, _ := c.store.CollectorStatus(ctx)
	status := store.CollectorStatus{
		LastPollAt:     &now,
		LastSuccessAt:  previous.LastSuccessAt,
		LastError:      message,
		CloudConnected: false,
		UpdatedAt:      now,
	}
	if err := c.store.UpdateCollectorStatus(ctx, status); err != nil {
		c.logger.Error("update collector status", "error", err)
	}
	if previous.LastError == message {
		c.logger.Debug("poll failed", "error", message)
		return
	}
	c.logger.Warn("poll failed", "error", message)
}
