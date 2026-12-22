package sonos

import (
	"context"
	"errors"
	"strconv"
)

func (c *Client) ListQueue(ctx context.Context, start, count int) (ContentPage, error) {
	return c.listContent(ctx, "Q:0", start, count)
}

func (c *Client) ClearQueue(ctx context.Context) error {
	return c.RemoveAllTracksFromQueue(ctx)
}

func (c *Client) RemoveQueuePosition(ctx context.Context, position int) error {
	if position <= 0 {
		return errors.New("position must be >= 1")
	}
	_, err := c.soapCall(ctx, controlAVTransport, urnAVTransport, "RemoveTrackFromQueue",
		soapArg{"InstanceID", "0"},
		soapArg{"ObjectID", "Q:0/" + strconv.Itoa(position)},
		soapArg{"UpdateID", "0"})
	return err
}

func (c *Client) PlayQueuePosition(ctx context.Context, position int) error {
	if position <= 0 {
		return errors.New("position must be >= 1")
	}
	return c.PlayFromQueueTrack(ctx, position)
}

type EnqueueOptions struct {
	Title    string
	AsNext   bool
	PlayNow  bool
	Position int // 0 = append
}

func (c *Client) finishEnqueue(ctx context.Context, firstTrack int, playNow bool) (int, error) {
	if !playNow {
		return firstTrack, nil
	}
	if firstTrack <= 0 {
		// The queue was not cleared, so track 1 can be an older item.
		return firstTrack, errors.New("playback was not started because the speaker did not report the new queue position; the track is already on the queue. Run sonos queue list, then sonos queue play <pos> for this speaker. Do not enqueue the track again")
	}
	return firstTrack, c.PlayFromQueueTrack(ctx, firstTrack)
}

func (c *Client) PlayFromQueueTrack(ctx context.Context, oneBasedTrackNumber int) error {
	dd, err := c.GetDeviceDescription(ctx)
	if err != nil {
		return err
	}
	if dd.UDN == "" {
		return errors.New("missing device UDN")
	}
	queueURI := "x-rincon-queue:" + dd.UDN + "#0"
	if err := c.SetAVTransportURI(ctx, queueURI, ""); err != nil {
		return err
	}
	if err := c.seek(ctx, "TRACK_NR", strconv.Itoa(oneBasedTrackNumber)); err != nil {
		return err
	}
	return c.Play(ctx)
}
