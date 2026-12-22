package mpvipc

import (
	"context"
	"encoding/json"
	"fmt"
)

// ExpandPath asks the connected mpv instance to expand an mpv path template (e.g. "~~/").
func (c *Client) ExpandPath(ctx context.Context, path string) (string, error) {
	resp, err := c.Command(ctx, []any{"expand-path", path})
	if err != nil {
		return "", err
	}
	var out string
	if err := json.Unmarshal(resp.Data, &out); err != nil {
		return "", fmt.Errorf("mpvipc: decode expand-path response: %w", err)
	}
	return out, nil
}

func (c *Client) GetPropertyString(ctx context.Context, name string) (string, error) {
	raw, err := c.GetPropertyRaw(ctx, name)
	if err != nil {
		return "", err
	}
	var v string
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", err
	}
	return v, nil
}

func (c *Client) GetPropertyBool(ctx context.Context, name string) (bool, error) {
	raw, err := c.GetPropertyRaw(ctx, name)
	if err != nil {
		return false, err
	}
	var v bool
	if err := json.Unmarshal(raw, &v); err != nil {
		return false, err
	}
	return v, nil
}

func (c *Client) GetPropertyFloat(ctx context.Context, name string) (float64, error) {
	raw, err := c.GetPropertyRaw(ctx, name)
	if err != nil {
		return 0, err
	}
	var v float64
	if err := json.Unmarshal(raw, &v); err != nil {
		return 0, err
	}
	return v, nil
}
