package sonos

import (
	"context"
	"errors"
	"strings"
)

func (c *Client) GetHouseholdID(ctx context.Context) (string, error) {
	resp, err := c.soapCall(ctx, controlDeviceProperties, urnDeviceProperties, "GetHouseholdID")
	if err != nil {
		return "", err
	}
	hh := strings.TrimSpace(resp["CurrentHouseholdID"])
	if hh == "" {
		return "", errors.New("missing CurrentHouseholdID in response")
	}
	return hh, nil
}

func (c *Client) GetString(ctx context.Context, variableName string) (string, error) {
	variableName = strings.TrimSpace(variableName)
	if variableName == "" {
		return "", errors.New("variableName is required")
	}
	resp, err := c.soapCall(ctx, controlSystemProperties, urnSystemProperties, "GetString",
		soapArg{"VariableName", variableName})
	if err != nil {
		return "", err
	}
	v := strings.TrimSpace(resp["StringValue"])
	return v, nil
}
