package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/bancek/miheatermonitor/internal/control"
	"github.com/bancek/miheatermonitor/xiaomi"
	"github.com/bancek/miheatermonitor/xiaomi/heater"
)

type output struct {
	Devices []deviceOutput          `json:"devices,omitempty"`
	Heaters map[string]heaterOutput `json:"heaters,omitempty"`
	Writes  []writeOutput           `json:"writes,omitempty"`
}

type writeOutput struct {
	DID       string          `json:"did"`
	On        *bool           `json:"on,omitempty"`
	Target    *float64        `json:"target,omitempty"`
	Confirmed bool            `json:"confirmed"`
	WaitedMS  int64           `json:"waited_ms,omitempty"`
	Observed  *observedOutput `json:"observed,omitempty"`
}

type observedOutput struct {
	Available          bool    `json:"available"`
	IsOn               bool    `json:"is_on"`
	TargetTemperature  float64 `json:"target_temperature"`
	CurrentTemperature float64 `json:"current_temperature"`
}

type deviceOutput struct {
	DID      string `json:"did"`
	Name     string `json:"name"`
	Model    string `json:"model"`
	Online   bool   `json:"online"`
	HomeName string `json:"home_name,omitempty"`
	RoomName string `json:"room_name,omitempty"`
}

type heaterOutput struct {
	DID                string            `json:"did"`
	Name               string            `json:"name"`
	Available          bool              `json:"available"`
	IsOn               bool              `json:"is_on"`
	TargetTemperature  float64           `json:"target_temperature"`
	CurrentTemperature float64           `json:"current_temperature"`
	Raw                map[string]string `json:"raw,omitempty"`
}

func main() {
	var (
		authPath = flag.String("auth", "auth.json", "path to auth.json")
		list     = flag.Bool("devices", false, "list devices")
		data     = flag.Bool("data", false, "read heater data")
		jsonOut  = flag.Bool("json", false, "print JSON")
		debug    = flag.Bool("debug", false, "print diagnostics")
		model    = flag.String("model", "", "only include this device model")
		did      = flag.String("did", "", "heater device ID (required when writing or holding)")
		powerOn  = flag.Bool("on", false, "turn the heater on")
		powerOff = flag.Bool("off", false, "turn the heater off")
		target   = flag.Float64("target", math.NaN(), "set target temperature (18-28)")
		wait     = flag.Duration("wait", 15*time.Second, "how long to wait for a write to be reflected (0 disables)")
		interval = flag.Duration("wait-interval", 2*time.Second, "poll interval while waiting for a write")
		hold     = flag.Float64("hold", math.NaN(), "hold setpoint; runs the target policy until interrupted")
		holdLow  = flag.Float64("hold-low", control.DefaultLowOffset, "hold: boost below setpoint minus this offset")
		holdHigh = flag.Float64("hold-high", control.DefaultHighOffset, "hold: restore target at setpoint plus this offset")
		holdUp   = flag.Float64("hold-boost", control.DefaultBoostOffset, "hold: target boost above the setpoint")
		holdTick = flag.Duration("hold-interval", 30*time.Second, "hold: poll interval")
	)
	flag.Parse()

	holdMode := !math.IsNaN(*hold)
	if *powerOn && *powerOff {
		fatal(fmt.Errorf("-on and -off cannot be used together"))
	}
	writeRequested := *powerOn || *powerOff || !math.IsNaN(*target)
	if holdMode && writeRequested {
		fatal(fmt.Errorf("-hold cannot be combined with -on, -off, or -target"))
	}
	if (writeRequested || holdMode) && *did == "" {
		fatal(fmt.Errorf("-did is required when writing or holding; use -devices to list heater IDs"))
	}
	if holdMode {
		config := control.Config{
			Setpoint:    *hold,
			LowOffset:   *holdLow,
			BoostOffset: *holdUp,
			HighOffset:  *holdHigh,
		}
		if err := config.Validate(); err != nil {
			fatal(err)
		}
	}
	dataExplicit := *data

	if !*list && !*data && !writeRequested && !holdMode {
		*list = true
		*data = true
	}

	auth, err := loadAuthFile(*authPath)
	if err != nil {
		fatal(err)
	}
	config := xiaomi.Config{
		PassToken: auth.PassToken,
		UserID:    auth.UserID,
	}

	client := xiaomi.NewClient(config, xiaomi.WithDebug(*debug))
	var ctx context.Context
	var cancel context.CancelFunc
	if holdMode {
		ctx, cancel = signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	} else {
		ctx, cancel = context.WithTimeout(context.Background(), 90*time.Second)
	}
	defer cancel()

	if err := client.Authenticate(ctx); err != nil {
		fatal(err)
	}

	devices, err := client.ListDevices(ctx)
	if err != nil {
		fatal(err)
	}
	if *model != "" {
		devices = filterModel(devices, *model)
	}

	if holdMode {
		device, err := selectHeater(heater.Filter(devices), *did)
		if err != nil {
			fatal(err)
		}
		err = runHold(ctx, client, device.DID, holdOptions{
			Setpoint:    *hold,
			LowOffset:   *holdLow,
			BoostOffset: *holdUp,
			HighOffset:  *holdHigh,
			Interval:    *holdTick,
		})
		if err != nil {
			fatal(err)
		}
		return
	}

	result := output{}
	if writeRequested {
		device, err := selectHeater(heater.Filter(devices), *did)
		if err != nil {
			fatal(err)
		}

		var power *bool
		if *powerOn {
			on := true
			power = &on
		} else if *powerOff {
			on := false
			power = &on
		}
		var targetValue *float64
		if !math.IsNaN(*target) {
			value := *target
			targetValue = &value
		}

		if err := heater.Write(ctx, client, device.DID, power, targetValue); err != nil {
			fatal(err)
		}

		write := writeOutput{DID: device.DID, On: power, Target: targetValue}
		if *wait > 0 {
			read := func(ctx context.Context, dids []string) (map[string]heater.State, error) {
				return heater.ReadStates(ctx, client, dids, heater.DefaultProps)
			}
			observed := waitForWrite(ctx, read, device.DID, power, targetValue, *interval, *wait)
			write.Confirmed = observed.Confirmed
			write.WaitedMS = observed.Waited.Milliseconds()
			if observed.HasState {
				write.Observed = &observedOutput{
					Available:          observed.State.Available,
					IsOn:               observed.State.IsOn,
					TargetTemperature:  observed.State.TargetTemperature,
					CurrentTemperature: observed.State.CurrentTemperature,
				}
			}
		}
		result.Writes = append(result.Writes, write)

		// The cloud can acknowledge a write without applying it. Always read
		// the resulting state back so the caller sees the actual effect.
		*data = true
	}

	if *list {
		result.Devices = make([]deviceOutput, 0, len(devices))
		for _, device := range devices {
			result.Devices = append(result.Devices, deviceOutput{
				DID:      device.DID,
				Name:     device.Name,
				Model:    device.Model,
				Online:   device.Online,
				HomeName: device.HomeName,
				RoomName: device.RoomName,
			})
		}
	}

	if *data {
		heaters := heater.Filter(devices)
		if len(heaters) > 0 {
			states, err := heater.ReadStates(ctx, client, heater.DIDs(heaters), heater.DefaultProps)
			if err != nil {
				fatal(err)
			}
			result.Heaters = make(map[string]heaterOutput, len(states))
			for _, device := range heaters {
				state, ok := states[device.DID]
				if !ok {
					continue
				}
				result.Heaters[device.DID] = heaterOutput{
					DID:                device.DID,
					Name:               device.Name,
					Available:          state.Available,
					IsOn:               state.IsOn,
					TargetTemperature:  state.TargetTemperature,
					CurrentTemperature: state.CurrentTemperature,
					Raw:                state.Raw,
				}
			}
		}
	}

	if *jsonOut {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(result); err != nil {
			fatal(err)
		}
		return
	}

	if *list {
		printDevices(devices)
	}
	if len(result.Writes) > 0 {
		if *list {
			fmt.Println()
		}
		for _, write := range result.Writes {
			printWrite(write)
		}
	}
	if *data {
		heaters := result.Heaters
		if len(result.Writes) > 0 && !dataExplicit {
			did := result.Writes[0].DID
			heaters = map[string]heaterOutput{}
			if item, ok := result.Heaters[did]; ok {
				heaters[did] = item
			}
		}
		printHeaters(heaters)
	}
}

func selectHeater(heaters []xiaomi.Device, did string) (xiaomi.Device, error) {
	if did == "" {
		return xiaomi.Device{}, fmt.Errorf("-did is required when writing")
	}
	available := make([]string, 0, len(heaters))
	for _, device := range heaters {
		if device.DID == did {
			return device, nil
		}
		available = append(available, device.DID)
	}
	if len(available) == 0 {
		return xiaomi.Device{}, fmt.Errorf("no supported heaters found")
	}
	return xiaomi.Device{}, fmt.Errorf("heater %s not found; available: %s", did, strings.Join(available, ", "))
}

func printWrite(write writeOutput) {
	parts := []string{"accepted did=" + write.DID}
	if write.On != nil {
		parts = append(parts, fmt.Sprintf("on=%t", *write.On))
	}
	if write.Target != nil {
		parts = append(parts, fmt.Sprintf("target=%.2f", *write.Target))
	}
	fmt.Println(strings.Join(parts, " "))

	switch {
	case write.Confirmed:
		fmt.Printf("confirmed after %s\n", time.Duration(write.WaitedMS)*time.Millisecond)
	case write.WaitedMS > 0:
		fmt.Printf("not reflected after %s\n", time.Duration(write.WaitedMS)*time.Millisecond)
	}
}

type stateReader func(ctx context.Context, dids []string) (map[string]heater.State, error)

type waitResult struct {
	State     heater.State
	HasState  bool
	Waited    time.Duration
	Confirmed bool
}

// waitForWrite polls the device until the requested properties are reported or
// the timeout expires. The cloud caches reads briefly after a write, so the
// first read can still return the previous state.
func waitForWrite(ctx context.Context, read stateReader, did string, power *bool, target *float64, interval, timeout time.Duration) waitResult {
	result := waitResult{}
	if timeout <= 0 {
		return result
	}
	if interval <= 0 {
		interval = time.Second
	}

	start := time.Now()
	for {
		states, err := read(ctx, []string{did})
		if err == nil {
			if state, ok := states[did]; ok {
				result.State = state
				result.HasState = true
				if writeObserved(state, power, target) {
					result.Confirmed = true
					result.Waited = time.Since(start)
					return result
				}
			}
		}

		remaining := timeout - time.Since(start)
		if remaining <= 0 {
			result.Waited = time.Since(start)
			return result
		}
		if remaining < interval {
			interval = remaining
		}
		select {
		case <-ctx.Done():
			result.Waited = time.Since(start)
			return result
		case <-time.After(interval):
		}
	}
}

// writeObserved reports whether a state reflects the requested write. The
// target tolerance covers devices that round fractional temperatures.
func writeObserved(state heater.State, power *bool, target *float64) bool {
	if !state.Available {
		return false
	}
	if power != nil && state.IsOn != *power {
		return false
	}
	if target != nil && math.Abs(state.TargetTemperature-*target) > 0.5 {
		return false
	}
	return true
}

func filterModel(devices []xiaomi.Device, model string) []xiaomi.Device {
	filtered := make([]xiaomi.Device, 0, len(devices))
	for _, device := range devices {
		if device.Model == model {
			filtered = append(filtered, device)
		}
	}
	return filtered
}

func printDevices(devices []xiaomi.Device) {
	if len(devices) == 0 {
		fmt.Println("No devices found.")
		return
	}
	fmt.Printf("%-20s %-28s %-7s %-20s %-20s %s\n", "DID", "MODEL", "ONLINE", "HOME", "ROOM", "NAME")
	for _, device := range devices {
		fmt.Printf("%-20s %-28s %-7t %-20s %-20s %s\n",
			device.DID,
			device.Model,
			device.Online,
			truncate(device.HomeName, 20),
			truncate(device.RoomName, 20),
			device.Name,
		)
	}
}

func printHeaters(heaters map[string]heaterOutput) {
	if len(heaters) == 0 {
		fmt.Println("No heaters found.")
		return
	}
	fmt.Println()
	fmt.Printf("%-20s %-10s %-8s %-10s %-10s %s\n", "DID", "AVAILABLE", "ON", "TARGET", "CURRENT", "NAME")
	for _, heater := range heaters {
		target := "-"
		current := "-"
		if heater.Available {
			target = fmt.Sprintf("%.2f", heater.TargetTemperature)
			current = fmt.Sprintf("%.2f", heater.CurrentTemperature)
		}
		fmt.Printf("%-20s %-10t %-8t %-10s %-10s %s\n",
			heater.DID,
			heater.Available,
			heater.IsOn,
			target,
			current,
			heater.Name,
		)
	}
}

func truncate(value string, max int) string {
	if len(value) <= max {
		return value
	}
	if max <= 1 {
		return value[:max]
	}
	return strings.TrimSpace(value[:max-1]) + "…"
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "xiaomi:", err)
	os.Exit(1)
}

type authFile struct {
	PassToken string `json:"pass_token"`
	UserID    string `json:"user_id"`
}

func loadAuthFile(path string) (authFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return authFile{}, fmt.Errorf("read auth file: %w", err)
	}

	var file authFile
	if err := json.Unmarshal(data, &file); err != nil {
		return authFile{}, fmt.Errorf("parse auth file: %w", err)
	}
	file.PassToken = strings.TrimSpace(file.PassToken)
	file.UserID = strings.TrimSpace(file.UserID)
	if file.PassToken == "" || file.UserID == "" {
		return authFile{}, fmt.Errorf("auth file must contain pass_token and user_id")
	}
	return file, nil
}
