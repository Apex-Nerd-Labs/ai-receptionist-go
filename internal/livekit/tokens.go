// Package livekit implements the LiveKit agent worker protocol and the
// per-call room transport (audio bridge, DTMF, SIP transfer, recording).
package livekit

import (
	"time"

	"github.com/livekit/protocol/auth"
)

// WorkerToken signs a token with the agent grant used to register a worker.
func WorkerToken(apiKey, apiSecret string) (string, error) {
	at := auth.NewAccessToken(apiKey, apiSecret)
	at.SetIdentity("aireceptionist-worker").SetValidFor(6 * time.Hour)
	at.SetVideoGrant(&auth.VideoGrant{Agent: true})
	return at.ToJWT()
}

// RoomAdminToken signs a token for room administration (remove participant,
// delete room) in one room.
func RoomAdminToken(apiKey, apiSecret, room string) (string, error) {
	at := auth.NewAccessToken(apiKey, apiSecret)
	at.SetValidFor(10 * time.Minute).SetVideoGrant(&auth.VideoGrant{RoomAdmin: true, Room: room})
	return at.ToJWT()
}
