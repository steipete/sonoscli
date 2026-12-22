package sonos

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

func (c *Client) GetVolume(ctx context.Context) (int, error) {
	resp, err := c.soapCall(ctx, controlRenderingControl, urnRenderingControl, "GetVolume",
		soapArg{"InstanceID", "0"},
		soapArg{"Channel", "Master"})
	if err != nil {
		return 0, err
	}
	v, err := strconv.Atoi(resp["CurrentVolume"])
	if err != nil {
		return 0, fmt.Errorf("invalid CurrentVolume: %w", err)
	}
	return v, nil
}

func (c *Client) SetVolume(ctx context.Context, volume int) error {
	_, err := c.soapCall(ctx, controlRenderingControl, urnRenderingControl, "SetVolume",
		soapArg{"InstanceID", "0"},
		soapArg{"Channel", "Master"},
		soapArg{"DesiredVolume", desiredVolume(volume)})
	return err
}

func (c *Client) GetMute(ctx context.Context) (bool, error) {
	resp, err := c.soapCall(ctx, controlRenderingControl, urnRenderingControl, "GetMute",
		soapArg{"InstanceID", "0"},
		soapArg{"Channel", "Master"})
	if err != nil {
		return false, err
	}
	return parseCurrentMute(resp)
}

func parseCurrentMute(resp map[string]string) (bool, error) {
	mute := resp["CurrentMute"]
	if strings.TrimSpace(mute) == "" {
		return false, errors.New("missing CurrentMute in SOAP response")
	}
	return mute == "1", nil
}

func (c *Client) SetMute(ctx context.Context, mute bool) error {
	_, err := c.soapCall(ctx, controlRenderingControl, urnRenderingControl, "SetMute",
		soapArg{"InstanceID", "0"},
		soapArg{"Channel", "Master"},
		soapArg{"DesiredMute", soapBool(mute)})
	return err
}

func (c *Client) GetGroupVolume(ctx context.Context) (int, error) {
	resp, err := c.soapCall(ctx, controlGroupRendering, urnGroupRenderingControl, "GetGroupVolume",
		soapArg{"InstanceID", "0"})
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(resp["CurrentVolume"])
}

func (c *Client) SetGroupVolume(ctx context.Context, volume int) error {
	// SnapshotGroupVolume first (Sonos convention).
	_, _ = c.soapCall(ctx, controlGroupRendering, urnGroupRenderingControl, "SnapshotGroupVolume", soapArg{"InstanceID", "0"})
	_, err := c.soapCall(ctx, controlGroupRendering, urnGroupRenderingControl, "SetGroupVolume",
		soapArg{"InstanceID", "0"},
		soapArg{"DesiredVolume", desiredVolume(volume)})
	return err
}

func (c *Client) GetGroupMute(ctx context.Context) (bool, error) {
	resp, err := c.soapCall(ctx, controlGroupRendering, urnGroupRenderingControl, "GetGroupMute",
		soapArg{"InstanceID", "0"})
	if err != nil {
		return false, err
	}
	return parseCurrentMute(resp)
}

func (c *Client) SetGroupMute(ctx context.Context, mute bool) error {
	_, err := c.soapCall(ctx, controlGroupRendering, urnGroupRenderingControl, "SetGroupMute",
		soapArg{"InstanceID", "0"},
		soapArg{"DesiredMute", soapBool(mute)})
	return err
}

func desiredVolume(volume int) string {
	return strconv.Itoa(min(max(volume, 0), 100))
}
