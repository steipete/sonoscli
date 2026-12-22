package sonos

import (
	"context"
	"errors"
)

// JoinGroup makes this speaker join the group coordinated by coordinatorUUID.
// This is typically done by sending AVTransport.SetAVTransportURI to the joining speaker with:
//
//	CurrentURI = x-rincon:<COORDINATOR_UUID>
func (c *Client) JoinGroup(ctx context.Context, coordinatorUUID string) error {
	if coordinatorUUID == "" {
		return errors.New("coordinator UUID is required")
	}
	return c.SetAVTransportURI(ctx, "x-rincon:"+coordinatorUUID, "")
}

// LeaveGroup ungroups this speaker, making it the coordinator of a standalone group.
func (c *Client) LeaveGroup(ctx context.Context) error {
	return c.transportAction(ctx, "BecomeCoordinatorOfStandaloneGroup")
}
