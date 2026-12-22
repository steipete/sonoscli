package sonos

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"strings"
)

type Device struct {
	IP       string `json:"ip"`
	Name     string `json:"name"`
	UDN      string `json:"udn"`
	Location string `json:"location"`
}

type deviceDescription struct {
	Device struct {
		DeviceType   string `xml:"deviceType"`
		RoomName     string `xml:"roomName"`
		Manufacturer string `xml:"manufacturer"`
		UDN          string `xml:"UDN"`
	} `xml:"device"`
}

func (c *Client) GetDeviceDescription(ctx context.Context) (Device, error) {
	return c.fetchDeviceDescription(ctx, c.baseURL()+"/xml/device_description.xml")
}

func (c *Client) fetchDeviceDescription(ctx context.Context, location string) (Device, error) {
	b, err := getBytes(ctx, location, "device description", 2<<20, func(req *http.Request) (*http.Response, error) {
		return c.doRequest(req, true)
	})
	if err != nil {
		return Device{}, err
	}
	var dd deviceDescription
	if err := xml.Unmarshal(b, &dd); err != nil {
		return Device{}, err
	}

	// Filter out non-Sonos UPnP devices that might respond to our SSDP search.
	deviceType := strings.TrimSpace(dd.Device.DeviceType)
	manufacturer := strings.TrimSpace(dd.Device.Manufacturer)
	if deviceType != "urn:schemas-upnp-org:device:ZonePlayer:1" && !strings.Contains(strings.ToLower(manufacturer), "sonos") {
		return Device{}, fmt.Errorf("not a sonos ZonePlayer (deviceType=%q manufacturer=%q)", deviceType, manufacturer)
	}

	name := strings.TrimSpace(dd.Device.RoomName)
	udn := strings.TrimPrefix(strings.TrimSpace(dd.Device.UDN), "uuid:")

	ip, err := hostToIP(location)
	if err != nil {
		return Device{}, err
	}
	return Device{IP: ip, Name: name, UDN: udn, Location: location}, nil
}
