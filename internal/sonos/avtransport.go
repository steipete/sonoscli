package sonos

import (
	"cmp"
	"context"
	"errors"
	"strconv"
)

func (c *Client) transportAction(ctx context.Context, action string) error {
	_, err := c.soapCall(ctx, controlAVTransport, urnAVTransport, action, soapArg{"InstanceID", "0"})
	return err
}

func (c *Client) Play(ctx context.Context) error {
	_, err := c.soapCall(ctx, controlAVTransport, urnAVTransport, "Play", soapArg{"InstanceID", "0"}, soapArg{"Speed", "1"})
	return err
}

func (c *Client) Pause(ctx context.Context) error {
	return c.transportAction(ctx, "Pause")
}

func (c *Client) Stop(ctx context.Context) error {
	return c.transportAction(ctx, "Stop")
}

// StopOrNoop attempts to stop playback. Some sources (e.g. TV input via
// x-sonos-htastream) reject Stop with UPnP error 701 (Transition not available).
// In that case, this is treated as a successful no-op.
func (c *Client) StopOrNoop(ctx context.Context) error {
	err := c.Stop(ctx)
	if upnpErr, ok := errors.AsType[*UPnPError](err); ok && upnpErr.Code == "701" {
		return nil
	}
	return err
}

func (c *Client) Next(ctx context.Context) error {
	return c.transportAction(ctx, "Next")
}

func (c *Client) Previous(ctx context.Context) error {
	return c.transportAction(ctx, "Previous")
}

// PreviousOrRestart attempts to go to the previous track. If the device
// rejects the transition (common for some streaming sources), it falls back
// to restarting the current track by seeking to 0:00:00.
func (c *Client) PreviousOrRestart(ctx context.Context) error {
	err := c.Previous(ctx)
	if upnpErr, ok := errors.AsType[*UPnPError](err); ok {
		// Observed on some sources (e.g. Spotify): Previous returns a UPnP error
		// instead of restarting the current track like the Sonos controller does.
		// 701 = Transition not available
		// 711 = Illegal seek target (some devices misuse this for Previous)
		if upnpErr.Code == "701" || upnpErr.Code == "711" {
			return c.seek(ctx, "REL_TIME", "0:00:00")
		}
	}
	return err
}

func (c *Client) seek(ctx context.Context, unit, target string) error {
	_, err := c.soapCall(ctx, controlAVTransport, urnAVTransport, "Seek",
		soapArg{"InstanceID", "0"}, soapArg{"Unit", unit}, soapArg{"Target", target})
	return err
}

func (c *Client) SetAVTransportURI(ctx context.Context, uri, meta string) error {
	_, err := c.soapCall(ctx, controlAVTransport, urnAVTransport, "SetAVTransportURI",
		soapArg{"InstanceID", "0"},
		soapArg{"CurrentURI", uri},
		soapArg{"CurrentURIMetaData", meta})
	return err
}

func (c *Client) RemoveAllTracksFromQueue(ctx context.Context) error {
	return c.transportAction(ctx, "RemoveAllTracksFromQueue")
}

func (c *Client) AddURIToQueue(ctx context.Context, enqueuedURI, enqueuedMeta string, desiredFirstTrackNumber int, enqueueAsNext bool) (firstTrackNumber int, err error) {
	resp, err := c.soapCall(ctx, controlAVTransport, urnAVTransport, "AddURIToQueue",
		soapArg{"InstanceID", "0"},
		soapArg{"EnqueuedURI", enqueuedURI},
		soapArg{"EnqueuedURIMetaData", enqueuedMeta},
		soapArg{"DesiredFirstTrackNumberEnqueued", strconv.Itoa(desiredFirstTrackNumber)},
		soapArg{"EnqueueAsNext", soapBool(enqueueAsNext)})
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(cmp.Or(resp["FirstTrackNumberEnqueued"], "0"))
}

type PositionInfo struct {
	Track         string
	TrackURI      string
	TrackMeta     string
	TrackDuration string
	RelTime       string
}

func (c *Client) GetPositionInfo(ctx context.Context) (PositionInfo, error) {
	resp, err := c.soapCall(ctx, controlAVTransport, urnAVTransport, "GetPositionInfo",
		soapArg{"InstanceID", "0"})
	if err != nil {
		return PositionInfo{}, err
	}
	return PositionInfo{
		Track:         resp["Track"],
		TrackURI:      resp["TrackURI"],
		TrackMeta:     resp["TrackMetaData"],
		TrackDuration: resp["TrackDuration"],
		RelTime:       resp["RelTime"],
	}, nil
}

type TransportInfo struct {
	State  string
	Status string
	Speed  string
}

func (c *Client) GetTransportInfo(ctx context.Context) (TransportInfo, error) {
	resp, err := c.soapCall(ctx, controlAVTransport, urnAVTransport, "GetTransportInfo",
		soapArg{"InstanceID", "0"})
	if err != nil {
		return TransportInfo{}, err
	}
	return TransportInfo{
		State:  resp["CurrentTransportState"],
		Status: resp["CurrentTransportStatus"],
		Speed:  resp["CurrentSpeed"],
	}, nil
}
