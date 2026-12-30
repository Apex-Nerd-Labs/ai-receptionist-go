//go:build cgo

package livekit

import (
	"context"
	"errors"

	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
)

// Hangup disconnects the SIP caller (SIP BYE via RemoveParticipant) and falls
// back to deleting the room.
func (t *RoomTransport) Hangup(ctx context.Context) error {
	rc := lksdk.NewRoomServiceClient(t.URL, t.APIKey, t.APISecret)
	var err error
	if id := t.CallerIdentity(); id != "" {
		_, err = rc.RemoveParticipant(ctx, &livekit.RoomParticipantIdentity{Room: t.RoomName, Identity: id})
	} else {
		err = errors.New("no caller")
	}
	if err != nil {
		_, err = rc.DeleteRoom(ctx, &livekit.DeleteRoomRequest{Room: t.RoomName})
	}
	t.closeDone()
	return err
}

// Close leaves the room.
func (t *RoomTransport) Close() {
	t.mu.Lock()
	tr := t.track
	t.mu.Unlock()
	if tr != nil {
		tr.Close()
	}
	if t.local != nil {
		_ = t.local.Close()
	}
	if t.room != nil {
		t.room.Disconnect()
	}
}
