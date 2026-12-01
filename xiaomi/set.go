package xiaomi

import (
	"context"
	"fmt"
)

// PropSet is one property write for miotspec/prop/set.
type PropSet struct {
	DID   string `json:"did"`
	SIID  int    `json:"siid"`
	PIID  int    `json:"piid"`
	Value any    `json:"value"`
}

// SetResult is one acknowledgement returned by miotspec/prop/set. Code is nil
// when the device acknowledges the write without echoing a code.
type SetResult struct {
	DID   string `json:"did"`
	SIID  int    `json:"siid"`
	PIID  int    `json:"piid"`
	Code  *int   `json:"code,omitempty"`
	Value any    `json:"value,omitempty"`
}

// PropError reports a property write that Xiaomi acknowledged with a non-zero
// code. Envelope failures are reported as APIError instead.
type PropError struct {
	DID  string
	SIID int
	PIID int
	Code int
}

func (e *PropError) Error() string {
	prop := fmt.Sprintf("prop.%d.%d", e.SIID, e.PIID)
	if e.DID != "" {
		return fmt.Sprintf("Xiaomi rejected %s for device %s (code %d)", prop, e.DID, e.Code)
	}
	return fmt.Sprintf("Xiaomi rejected %s (code %d)", prop, e.Code)
}

// SetProps writes properties through miotspec/prop/set. It returns a non-nil
// error if the envelope fails or any property acknowledgement carries a
// non-zero code. An empty result set is not treated as an error because some
// firmware acknowledges writes without returning items.
func (c *Client) SetProps(ctx context.Context, props []PropSet) ([]SetResult, error) {
	if len(props) == 0 {
		return nil, nil
	}

	var results []SetResult
	if err := c.request(ctx, "miotspec/prop/set", map[string]any{"params": props}, &results); err != nil {
		return nil, err
	}
	if err := validateSetResults(props, results); err != nil {
		return results, err
	}
	return results, nil
}

func validateSetResults(props []PropSet, results []SetResult) error {
	for _, result := range results {
		if result.Code == nil || *result.Code == 0 {
			continue
		}
		did := result.DID
		if did == "" {
			did = requestDID(props, result.SIID, result.PIID)
		}
		return &PropError{
			DID:  did,
			SIID: result.SIID,
			PIID: result.PIID,
			Code: *result.Code,
		}
	}
	return nil
}

func requestDID(props []PropSet, siid, piid int) string {
	for _, prop := range props {
		if prop.SIID == siid && prop.PIID == piid {
			return prop.DID
		}
	}
	return ""
}
