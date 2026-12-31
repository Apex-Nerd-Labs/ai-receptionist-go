//go:build cgo

package livekit

import (
	"context"
	"encoding/binary"
	"errors"
	"log/slog"
	"regexp"
	"sync"
	"time"

	mediasdk "github.com/livekit/media-sdk"
	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/livekit/server-sdk-go/v2/pkg/media"
	"github.com/pion/webrtc/v4"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/telephony"
)

const sampleRate = 24000

// RoomTransport is a telephony.Transport backed by a LiveKit room.
type RoomTransport struct {
	URL       string
	Token     string
	RoomName  string
	APIKey    string
	APISecret string
	Logger    *slog.Logger

	room  *lksdk.Room
	local *media.PCMLocalTrack

	audio chan []byte
	dtmf  chan telephony.DTMF
	done  chan struct{}
	once  sync.Once

	mu       sync.Mutex
	caller   *lksdk.RemoteParticipant
	phone    string
	identity string
	track    *media.PCMRemoteTrack
	pq       *telephony.PlayQueue
}

var (
	sipPhoneRe = regexp.MustCompile(`^\+?\d{7,15}$`)
	sipURIRe   = regexp.MustCompile(`sips?:\+?(\d{7,15})`)
	identRe    = regexp.MustCompile(`^sip_\+?(\d{7,15})`)
)

func normalizePhone(v string) string {
	if v == "" {
		return ""
	}
	if sipPhoneRe.MatchString(v) {
		if v[0] != '+' {
			return "+" + v
		}
		return v
	}
	if m := sipURIRe.FindStringSubmatch(v); m != nil {
		return "+" + m[1]
	}
	return ""
}

// PhoneFromParticipant resolves the caller phone like upstream.
func PhoneFromParticipant(identity string, attrs map[string]string) string {
	if p := attrs["sip.phoneNumber"]; p != "" {
		return p
	}
	for _, k := range []string{"sip.fromUser", "sip.from"} {
		if p := normalizePhone(attrs[k]); p != "" {
			return p
		}
	}
	if m := identRe.FindStringSubmatch(identity); m != nil {
		return "+" + m[1]
	}
	return ""
}

type pcmWriter struct{ t *RoomTransport }

func (w pcmWriter) WriteSample(s mediasdk.PCM16Sample) error {
	b := make([]byte, len(s)*2)
	for i, v := range s {
		binary.LittleEndian.PutUint16(b[i*2:], uint16(v))
	}
	select {
	case w.t.audio <- b:
	default: // drop if the consumer is behind
	}
	return nil
}
func (w pcmWriter) Close() error { return nil }

// Connect joins the room and publishes the agent audio track.
func (t *RoomTransport) Connect(ctx context.Context) error {
	t.audio = make(chan []byte, 128)
	t.dtmf = make(chan telephony.DTMF, 16)
	t.done = make(chan struct{})

	cb := lksdk.NewRoomCallback()
	cb.OnDisconnected = func() { t.closeDone() }
	cb.OnParticipantConnected = func(rp *lksdk.RemoteParticipant) { t.noteCaller(rp) }
	cb.OnParticipantDisconnected = func(rp *lksdk.RemoteParticipant) {
		t.mu.Lock()
		isCaller := t.identity != "" && rp.Identity() == t.identity
		t.mu.Unlock()
		if isCaller {
			t.closeDone()
		}
	}
	cb.OnDataPacket = func(data lksdk.DataPacket, params lksdk.DataReceiveParams) {
		if d, ok := data.(*livekit.SipDTMF); ok {
			id := ""
			if params.Sender != nil {
				id = params.Sender.Identity()
			}
			select {
			case t.dtmf <- telephony.DTMF{Digit: d.Digit, Participant: id}:
			default:
			}
		}
	}
	cb.ParticipantCallback.OnTrackSubscribed = func(track *webrtc.TrackRemote, pub *lksdk.RemoteTrackPublication, rp *lksdk.RemoteParticipant) {
		if track.Kind() != webrtc.RTPCodecTypeAudio {
			return
		}
		t.noteCaller(rp)
		rt, err := media.NewPCMRemoteTrack(track, pcmWriter{t}, media.WithTargetSampleRate(sampleRate), media.WithTargetChannels(1))
		if err != nil {
			t.log().Error("pcm remote track", "err", err)
			return
		}
		t.mu.Lock()
		t.track = rt
		t.mu.Unlock()
	}
	room, err := lksdk.ConnectToRoomWithToken(t.URL, t.Token, cb)
	if err != nil {
		return err
	}
	t.room = room
	for _, rp := range room.GetRemoteParticipants() {
		t.noteCaller(rp)
	}
	local, err := media.NewPCMLocalTrack(sampleRate, 1, nil)
	if err != nil {
		room.Disconnect()
		return err
	}
	if _, err := room.LocalParticipant.PublishTrack(local, &lksdk.TrackPublicationOptions{Name: "agent-voice"}); err != nil {
		room.Disconnect()
		return err
	}
	t.local = local
	return nil
}

func (t *RoomTransport) log() *slog.Logger {
	if t.Logger != nil {
		return t.Logger
	}
	return slog.Default()
}

func (t *RoomTransport) closeDone() {
	t.once.Do(func() {
		if t.done != nil {
			close(t.done)
		}
	})
}

func (t *RoomTransport) noteCaller(rp *lksdk.RemoteParticipant) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.caller != nil {
		return
	}
	t.caller = rp
	t.identity = rp.Identity()
	t.phone = PhoneFromParticipant(rp.Identity(), rp.Attributes())
}

func (t *RoomTransport) CallerPhone() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.phone
}

func (t *RoomTransport) CallerIdentity() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.identity
}

func (t *RoomTransport) AudioIn() <-chan []byte        { return t.audio }
func (t *RoomTransport) DTMFIn() <-chan telephony.DTMF { return t.dtmf }
func (t *RoomTransport) Done() <-chan struct{}         { return t.done }

// Play queues PCM16 audio for the caller.
func (t *RoomTransport) Play(pcm []byte) error {
	if t.local == nil {
		return errors.New("not connected")
	}
	s := make(mediasdk.PCM16Sample, len(pcm)/2)
	for i := range s {
		s[i] = int16(binary.LittleEndian.Uint16(pcm[i*2:]))
	}
	err := t.local.WriteSample(s)
	t.playQ().Add(len(pcm) / 2 * 2)
	return err
}

func (t *RoomTransport) playQ() *telephony.PlayQueue {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pq == nil {
		t.pq = telephony.NewPlayQueue(sampleRate * 2)
	}
	return t.pq
}

// QueuedDuration estimates agent audio queued but not yet played.
func (t *RoomTransport) QueuedDuration() time.Duration { return t.playQ().Remaining() }

func (t *RoomTransport) ClearPlayback() {
	if t.local != nil {
		t.local.ClearQueue()
	}
	t.playQ().Clear()
}

func (t *RoomTransport) WaitPlayout(ctx context.Context) {
	if t.local == nil {
		return
	}
	done := make(chan struct{})
	go func() { t.local.WaitForPlayout(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// Transfer performs a SIP REFER.
func (t *RoomTransport) Transfer(ctx context.Context, uri string) error {
	id := t.CallerIdentity()
	if id == "" {
		return errors.New("no caller participant to transfer")
	}
	c := lksdk.NewSIPClient(t.URL, t.APIKey, t.APISecret)
	_, err := c.TransferSIPParticipant(ctx, &livekit.TransferSIPParticipantRequest{ParticipantIdentity: id, RoomName: t.RoomName, TransferTo: uri})
	return err
}
