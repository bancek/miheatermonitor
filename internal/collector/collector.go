// Package collector discovers heaters and persists periodic measurements. All
// durable state is read from and written to the store; the collector keeps no
// application-level cache.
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

// Source is the Xiaomi-facing side of the collector.
type Source interface {
	Discover(ctx context.Context) ([]xiaomi.Device, error)
	ReadStates(ctx context.Context, dids []string) (map[string]heater.State, error)
	ReauthRequired() bool
}

// Store is the persistence side of the collector.
type Store interface {
	Devices(ctx context.Context) ([]xiaomi.Device, error)
	ReplaceDevices(ctx context.Context, devices []xiaomi.Device) error
	InsertMeasurements(ctx context.Context, measurements []store.Measurement) error
	UpdateCollectorStatus(ctx context.Context, status store.CollectorStatus) error
	CollectorStatus(ctx context.Context) (store.CollectorStatus, error)
}

// ClientSource adapts the Xiaomi client and heater package to Source.
type ClientSource struct {
	client *xiaomi.Client
}

// NewClientSource wraps a Xiaomi client.
func NewClientSource(client *xiaomi.Client) *ClientSource {
	return &ClientSource{client: client}
}

// Discover lists all devices for the authenticated account.
func (s *ClientSource) Discover(ctx context.Context) ([]xiaomi.Device, error) {
	return s.client.ListDevices(ctx)
}

// ReadStates reads the standard heater property set for the given DIDs.
func (s *ClientSource) ReadStates(ctx context.Context, dids []string) (map[string]heater.State, error) {
	return heater.ReadStates(ctx, s.client, dids, heater.DefaultProps)
}

// ReauthRequired forwards the client's credential state.
func (s *ClientSource) ReauthRequired() bool {
	return s.client.ReauthRequired()
}

// Collector polls heaters on an interval and can be woken for a credential
// change or manual refresh.
type Collector struct {
	source   Source
	store    Store
	logger   *slog.Logger
	interval time.Duration
	refresh  chan struct{}
}

// New creates a collector. The source and store are interfaces so collector
// behavior can be tested without Xiaomi or SQLite.
func New(source Source, store Store, logger *slog.Logger, interval time.Duration) *Collector {
	return &Collector{
		source:   source,
		store:    store,
		logger:   logger,
		interval: interval,
		refresh:  make(chan struct{}, 1),
	}
}

// Trigger requests an immediate discovery and poll. It never blocks.
func (c *Collector) Trigger() {
	select {
	case c.refresh <- struct{}{}:
	default:
	}
}

// Run polls immediately, then on the configured ticker or Trigger. It returns
// when ctx is canceled.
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

// poll performs one collection cycle. Failed API calls update status only;
// they never write fabricated off/zero measurements.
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
