package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/bancek/miheatermonitor/xiaomi"
	"github.com/bancek/miheatermonitor/xiaomi/heater"
)

type output struct {
	Devices []deviceOutput          `json:"devices,omitempty"`
	Heaters map[string]heaterOutput `json:"heaters,omitempty"`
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
	)
	flag.Parse()

	if !*list && !*data {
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
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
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

	result := output{}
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
	if *data {
		printHeaters(result.Heaters)
	}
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
