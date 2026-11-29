package xiaomi

import (
	"encoding/json"
	"strings"
)

// flexString accepts the string or numeric IDs used across Xiaomi responses.
type flexString string

func (s *flexString) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || string(data) == "null" {
		*s = ""
		return nil
	}
	if data[0] == '"' {
		var value string
		if err := json.Unmarshal(data, &value); err != nil {
			return err
		}
		*s = flexString(value)
		return nil
	}
	var number json.Number
	if err := json.Unmarshal(data, &number); err == nil {
		*s = flexString(number.String())
		return nil
	}
	*s = flexString(strings.Trim(string(data), `" `))
	return nil
}

// flexBool accepts true/false, 1/0, and the same values as strings.
type flexBool bool

func (b *flexBool) UnmarshalJSON(data []byte) error {
	value := strings.ToLower(strings.Trim(string(data), `" `))
	switch value {
	case "true", "1", "yes", "on":
		*b = true
	default:
		*b = false
	}
	return nil
}
