//go:build !cgo

package livekit

import (
	"log/slog"

	"context"
	"errors"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/telephony"
)

// ErrNoCGO is returned when the binary was built without cgo (Opus needs it).
var ErrNoCGO = errors.New("LiveKit audio requires a cgo build with libopus; rebuild with CGO_ENABLED=1")

// RoomTransport stub for non-cgo builds.
type RoomTransport struct {
	URL, Token, RoomName, APIKey, APISecret string
	Logger                                  *slog.Logger
}

func (t *RoomTransport) Connect(context.Context) error          { return ErrNoCGO }
func (t *RoomTransport) CallerPhone() string                    { return "" }
func (t *RoomTransport) CallerIdentity() string                 { return "" }
func (t *RoomTransport) AudioIn() <-chan []byte                 { return nil }
func (t *RoomTransport) DTMFIn() <-chan telephony.DTMF          { return nil }
func (t *RoomTransport) Play([]byte) error                      { return ErrNoCGO }
func (t *RoomTransport) ClearPlayback()                         {}
func (t *RoomTransport) WaitPlayout(context.Context)            {}
func (t *RoomTransport) QueuedDuration() time.Duration          { return 0 }
func (t *RoomTransport) Transfer(context.Context, string) error { return ErrNoCGO }
func (t *RoomTransport) Hangup(context.Context) error           { return ErrNoCGO }
func (t *RoomTransport) Close()                                 {}
func (t *RoomTransport) Done() <-chan struct{}                  { return nil }

// PhoneFromParticipant resolves the caller phone like upstream.
func PhoneFromParticipant(identity string, attrs map[string]string) string {
	return attrs["sip.phoneNumber"]
}
