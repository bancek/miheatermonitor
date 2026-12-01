// Package heater contains the verified model and properties for
// zhimi.heater.mc2a.
package heater

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/bancek/miheatermonitor/xiaomi"
)

// Model is the Xiaomi model supported by this package.
const Model = "zhimi.heater.mc2a"

const (

	// Service 2: heater
	PropIsOn              = "prop.2.1"
	PropFault             = "prop.2.2"
	PropTargetTemperature = "prop.2.5"

	// Service 3: countdown
	PropCountdownTime = "prop.3.1"

	// Service 4: environment
	PropCurrentTemperature = "prop.4.7"

	// Service 5: physical controls locked
	PropPhysicalControlsLocked = "prop.5.1"

	// Service 6: alarm
	PropAlarm = "prop.6.1"

	// Service 7: indicator light
	PropIndicatorLightOn = "prop.7.1"

	// Service 8: private service
	PropButtonPressed = "prop.8.1" // notify only
	PropHwEnable      = "prop.8.8"
	PropUseTime       = "prop.8.9"
	PropCountryCode   = "prop.8.10"

	// Service 1: device information
	PropManufacturer     = "prop.1.1"
	PropModel            = "prop.1.2"
	PropSerialNumber     = "prop.1.3"
	PropFirmwareRevision = "prop.1.4"
	PropSerialNo         = "prop.1.5"
)

// DefaultProps is the minimal set the monitor reads. Other constants are
// available for future use but are not requested by default.
var DefaultProps = []string{
	PropIsOn,
	PropTargetTemperature,
	PropCurrentTemperature,
}

// Target temperature bounds from the MIoT spec. The spec advertises a step of
// 1 °C but the value format is float, so fractional values are sent as-is.
const (
	MinTargetTemperature = 18.0
	MaxTargetTemperature = 28.0

	siidHeater            = 2
	piidSwitch            = 1
	piidTargetTemperature = 5
)

// PropWriter is the write side of the Xiaomi client.
type PropWriter interface {
	SetProps(ctx context.Context, props []xiaomi.PropSet) ([]xiaomi.SetResult, error)
}

// TurnOn switches the heater on through prop.2.1.
func TurnOn(ctx context.Context, writer PropWriter, did string) error {
	on := true
	return Write(ctx, writer, did, &on, nil)
}

// TurnOff switches the heater off through prop.2.1.
func TurnOff(ctx context.Context, writer PropWriter, did string) error {
	on := false
	return Write(ctx, writer, did, &on, nil)
}

// SetTargetTemperature sets prop.2.5 after checking the spec bounds.
func SetTargetTemperature(ctx context.Context, writer PropWriter, did string, value float64) error {
	return Write(ctx, writer, did, nil, &value)
}

// Write sends the requested power and/or target temperature in one cloud call.
// Power is prop.2.1 and target temperature is prop.2.5.
func Write(ctx context.Context, writer PropWriter, did string, power *bool, target *float64) error {
	if did == "" {
		return errors.New("heater: did is required")
	}

	props := make([]xiaomi.PropSet, 0, 2)
	if power != nil {
		props = append(props, xiaomi.PropSet{
			DID:   did,
			SIID:  siidHeater,
			PIID:  piidSwitch,
			Value: *power,
		})
	}
	if target != nil {
		if err := validateTarget(*target); err != nil {
			return err
		}
		props = append(props, xiaomi.PropSet{
			DID:   did,
			SIID:  siidHeater,
			PIID:  piidTargetTemperature,
			Value: *target,
		})
	}
	if len(props) == 0 {
		return errors.New("heater: no properties to write")
	}

	_, err := writer.SetProps(ctx, props)
	return err
}

func validateTarget(value float64) error {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return fmt.Errorf("heater: target temperature %v is not a finite number", value)
	}
	if value < MinTargetTemperature || value > MaxTargetTemperature {
		return fmt.Errorf(
			"heater: target temperature %.2f is outside %.1f..%.1f",
			value, MinTargetTemperature, MaxTargetTemperature,
		)
	}
	return nil
}

// State is one heater reading. Available is false when the device did not
// report its power state; the temperature fields are then not meaningful.
type State struct {
	DID                string
	Available          bool
	IsOn               bool
	TargetTemperature  float64
	CurrentTemperature float64
	Raw                map[string]string
}

// IsHeater reports whether the device is the supported heater model.
func IsHeater(device xiaomi.Device) bool {
	return device.Model == Model
}

// Filter returns only supported heater devices.
func Filter(devices []xiaomi.Device) []xiaomi.Device {
	heaters := make([]xiaomi.Device, 0, len(devices))
	for _, device := range devices {
		if IsHeater(device) {
			heaters = append(heaters, device)
		}
	}
	return heaters
}

// DIDs returns the device IDs for the given devices.
func DIDs(devices []xiaomi.Device) []string {
	dids := make([]string, 0, len(devices))
	for _, device := range devices {
		dids = append(dids, device.DID)
	}
	return dids
}

// ReadStates reads the requested heater properties in one batch. Pass
// DefaultProps for the standard monitor set, or a custom list for extra
// properties.
func ReadStates(ctx context.Context, client *xiaomi.Client, dids []string, props []string) (map[string]State, error) {
	requests := make([]xiaomi.PropsRequest, 0, len(dids))
	for _, did := range dids {
		requests = append(requests, xiaomi.PropsRequest{DID: did, Props: props})
	}
	batch, err := client.ReadBatch(ctx, requests)
	if err != nil {
		return nil, err
	}

	states := make(map[string]State, len(dids))
	for _, did := range dids {
		state, err := stateFromBatch(did, batch[did])
		if err != nil {
			return nil, err
		}
		states[did] = state
	}
	return states, nil
}

func stateFromBatch(did string, values map[string]*string) (State, error) {
	state := State{DID: did, Raw: map[string]string{}}
	for key, value := range values {
		if value != nil {
			state.Raw[key] = *value
		}
	}

	isOn := values[PropIsOn]
	if isOn == nil {
		state.Available = false
		return state, nil
	}
	state.Available = true
	state.IsOn = parseBool(*isOn)

	if value := values[PropTargetTemperature]; value != nil {
		parsed, err := strconv.ParseFloat(strings.TrimSpace(*value), 64)
		if err != nil {
			return state, fmt.Errorf("%s: parse target temperature: %w", did, err)
		}
		state.TargetTemperature = parsed
	}
	if value := values[PropCurrentTemperature]; value != nil {
		parsed, err := strconv.ParseFloat(strings.TrimSpace(*value), 64)
		if err != nil {
			return state, fmt.Errorf("%s: parse current temperature: %w", did, err)
		}
		state.CurrentTemperature = parsed
	}
	return state, nil
}

func parseBool(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "1", "yes", "on":
		return true
	default:
		return false
	}
}
