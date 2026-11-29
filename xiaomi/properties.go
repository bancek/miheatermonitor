package xiaomi

import (
	"context"
	"maps"
)

// PropsRequest asks for a list of property keys for one device.
type PropsRequest struct {
	DID   string   `json:"did"`
	Props []string `json:"props"`
}

// BatchResult maps a DID to property key/value pairs. A nil value means the
// device reported no value for that property.
type BatchResult map[string]map[string]*string

// ReadBatch reads raw property strings through device/batchdevicedatas.
// The endpoint preserves decimals, unlike miotspec/prop/get.
func (c *Client) ReadBatch(ctx context.Context, requests []PropsRequest) (BatchResult, error) {
	result := BatchResult{}
	for start := 0; start < len(requests); start += 100 {
		end := min(start+100, len(requests))
		var chunk BatchResult
		if err := c.request(ctx, "device/batchdevicedatas", requests[start:end], &chunk); err != nil {
			return nil, err
		}
		for did, props := range chunk {
			if result[did] == nil {
				result[did] = map[string]*string{}
			}
			maps.Copy(result[did], props)
		}
	}
	return result, nil
}
