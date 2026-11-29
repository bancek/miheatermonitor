package xiaomi

import (
	"encoding/json"
	"testing"
)

func TestFlexTypes(t *testing.T) {
	var value struct {
		ID     flexString `json:"id"`
		Online flexBool   `json:"online"`
	}
	if err := json.Unmarshal([]byte(`{"id":123,"online":"true"}`), &value); err != nil {
		t.Fatal(err)
	}
	if string(value.ID) != "123" || !bool(value.Online) {
		t.Fatalf("unexpected values: %+v", value)
	}
	if err := json.Unmarshal([]byte(`{"id":"abc","online":0}`), &value); err != nil {
		t.Fatal(err)
	}
	if string(value.ID) != "abc" || bool(value.Online) {
		t.Fatalf("unexpected values: %+v", value)
	}
}

func TestAddDeviceKeepsMetadata(t *testing.T) {
	devices := map[string]Device{}
	addDevice(devices, Device{
		DID:      "did",
		Name:     "Heater",
		Model:    "test.model",
		Online:   true,
		HomeName: "Home",
		RoomName: "Room",
	})
	addDevice(devices, Device{
		DID:      "did",
		Online:   false,
		HomeName: "",
		RoomName: "",
	})
	device := devices["did"]
	if device.Name != "Heater" || device.Model != "test.model" {
		t.Fatalf("metadata was lost: %+v", device)
	}
	if !device.Online {
		t.Fatal("online state was lost")
	}
	if device.HomeName != "Home" || device.RoomName != "Room" {
		t.Fatalf("home metadata was lost: %+v", device)
	}
}
