package xiaomi

import (
	"context"
	"log"
	"sort"
)

// Device is the cloud device metadata used by the monitor.
type Device struct {
	DID      string
	UID      string
	Name     string
	Model    string
	SpecType string
	Online   bool
	HomeID   string
	HomeName string
	RoomID   string
	RoomName string
	PID      string
	ParentID string
}

type deviceJSON struct {
	DID      string     `json:"did"`
	UID      flexString `json:"uid"`
	Name     string     `json:"name"`
	Model    string     `json:"model"`
	SpecType string     `json:"spec_type"`
	Online   flexBool   `json:"isOnline"`
	HomeID   flexString `json:"home_id"`
	HomeName string     `json:"home_name"`
	RoomID   flexString `json:"room_id"`
	RoomName string     `json:"room_name"`
	PID      flexString `json:"pid"`
	ParentID flexString `json:"parent_id"`
}

func (d deviceJSON) device() Device {
	return Device{
		DID:      d.DID,
		UID:      string(d.UID),
		Name:     d.Name,
		Model:    d.Model,
		SpecType: d.SpecType,
		Online:   bool(d.Online),
		HomeID:   string(d.HomeID),
		HomeName: d.HomeName,
		RoomID:   string(d.RoomID),
		RoomName: d.RoomName,
		PID:      string(d.PID),
		ParentID: string(d.ParentID),
	}
}

type deviceListResult struct {
	List []deviceJSON `json:"list"`
}

type home struct {
	ID       flexString `json:"id"`
	UID      flexString `json:"uid"`
	Name     string     `json:"name"`
	RoomList []room     `json:"roomlist"`
}

type room struct {
	ID   flexString `json:"id"`
	Name string     `json:"name"`
	DIDs []string   `json:"dids"`
}

type homesResult struct {
	HomeList []home     `json:"homelist"`
	HasMore  flexBool   `json:"has_more"`
	MaxID    flexString `json:"max_id"`
}

type homeDevicesResult struct {
	DeviceInfo []deviceJSON `json:"device_info"`
	HasMore    flexBool     `json:"has_more"`
	MaxID      flexString   `json:"max_did"`
}

type roomMeta struct {
	homeID   string
	homeName string
	roomID   string
	roomName string
}

// ListDevices discovers devices through the legacy list, homes, and rooms.
// Legacy results are merged with home-device results by DID and decorated with
// home and room names.
func (c *Client) ListDevices(ctx context.Context) ([]Device, error) {
	devices := map[string]Device{}

	var legacy deviceListResult
	if err := c.request(ctx, "home/device_list", map[string]any{
		"getVirtualModel":    true,
		"getHuamiDevices":    1,
		"get_split_device":   false,
		"support_smart_home": true,
	}, &legacy); err != nil {
		if c.debug {
			log.Printf("[xiaomi] home/device_list failed: %v", err)
		}
	} else {
		for _, item := range legacy.List {
			addDevice(devices, item.device())
		}
	}

	var homes homesResult
	homesErr := c.request(ctx, "v2/homeroom/gethome_merged", map[string]any{
		"fg":              true,
		"fetch_share":     true,
		"fetch_share_dev": true,
		"fetch_cariot":    true,
		"limit":           300,
		"app_ver":         7,
		"plat_form":       0,
	}, &homes)
	if homesErr != nil {
		if c.debug {
			log.Printf("[xiaomi] gethome_merged failed: %v", homesErr)
		}
		if len(devices) > 0 {
			return sortedDevices(devices), nil
		}
		return nil, homesErr
	}

	meta := map[string]roomMeta{}
	for _, home := range homes.HomeList {
		for _, room := range home.RoomList {
			for _, did := range room.DIDs {
				meta[did] = roomMeta{
					homeID:   string(home.ID),
					homeName: home.Name,
					roomID:   string(room.ID),
					roomName: room.Name,
				}
			}
		}
	}

	var lastHomeDeviceErr error
	for _, home := range homes.HomeList {
		homeID := string(home.ID)
		if homeID == "" {
			continue
		}
		homeOwner := string(home.UID)
		if homeOwner == "" {
			homeOwner = c.tokens().userID
		}
		startDID := ""
		for range 100 {
			var pageResult homeDevicesResult
			err := c.request(ctx, "v2/home/home_device_list", map[string]any{
				"home_owner":         homeOwner,
				"home_id":            homeID,
				"limit":              300,
				"start_did":          startDID,
				"get_split_device":   false,
				"support_smart_home": true,
				"get_cariot_device":  true,
				"get_third_device":   true,
			}, &pageResult)
			if err != nil {
				lastHomeDeviceErr = err
				break
			}
			for _, item := range pageResult.DeviceInfo {
				device := item.device()
				if device.HomeID == "" {
					device.HomeID = homeID
				}
				if device.HomeName == "" {
					device.HomeName = home.Name
				}
				addDevice(devices, device)
			}
			next := string(pageResult.MaxID)
			if !bool(pageResult.HasMore) || next == "" || next == startDID {
				break
			}
			startDID = next
		}
	}

	for did, item := range meta {
		device, ok := devices[did]
		if !ok {
			continue
		}
		if device.HomeID == "" {
			device.HomeID = item.homeID
		}
		if device.HomeName == "" {
			device.HomeName = item.homeName
		}
		if device.RoomID == "" {
			device.RoomID = item.roomID
		}
		if device.RoomName == "" {
			device.RoomName = item.roomName
		}
		devices[did] = device
	}

	if len(devices) == 0 && lastHomeDeviceErr != nil {
		return nil, lastHomeDeviceErr
	}
	return sortedDevices(devices), nil
}

func addDevice(devices map[string]Device, device Device) {
	if device.DID == "" {
		return
	}
	if current, ok := devices[device.DID]; ok {
		if device.Name == "" {
			device.Name = current.Name
		}
		if device.Model == "" {
			device.Model = current.Model
		}
		if device.SpecType == "" {
			device.SpecType = current.SpecType
		}
		if !device.Online {
			device.Online = current.Online
		}
		if device.HomeID == "" {
			device.HomeID = current.HomeID
		}
		if device.HomeName == "" {
			device.HomeName = current.HomeName
		}
		if device.RoomID == "" {
			device.RoomID = current.RoomID
		}
		if device.RoomName == "" {
			device.RoomName = current.RoomName
		}
	}
	devices[device.DID] = device
}

func sortedDevices(devices map[string]Device) []Device {
	list := make([]Device, 0, len(devices))
	for _, device := range devices {
		list = append(list, device)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].HomeName != list[j].HomeName {
			return list[i].HomeName < list[j].HomeName
		}
		if list[i].RoomName != list[j].RoomName {
			return list[i].RoomName < list[j].RoomName
		}
		if list[i].Name != list[j].Name {
			return list[i].Name < list[j].Name
		}
		return list[i].DID < list[j].DID
	})
	return list
}
