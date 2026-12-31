//go:build cgo && integration

package livekit

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/livekit/server-sdk-go/v2/pkg/media"
	"github.com/pion/webrtc/v4"

	mediasdk "github.com/livekit/media-sdk"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/telephony"
)

// Integration test against a real livekit-server --dev on localhost.
// Run: LIVEKIT_INTEGRATION=1 go test -tags integration ./internal/livekit -run Integration -v
const (
	devURL    = "http://127.0.0.1:7880"
	devKey    = "devkey"
	devSecret = "secret"
)

func waitUntil(t *testing.T, d time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func tone(freq float64, ms int, rate int) mediasdk.PCM16Sample {
	n := rate * ms / 1000
	s := make(mediasdk.PCM16Sample, n)
	for i := range s {
		s[i] = int16(8000 * math.Sin(2*math.Pi*freq*float64(i)/float64(rate)))
	}
	return s
}

func energy(b []byte) float64 {
	if len(b) < 2 {
		return 0
	}
	var sum float64
	n := len(b) / 2
	for i := 0; i < n; i++ {
		v := float64(int16(binary.LittleEndian.Uint16(b[i*2:])))
		sum += v * v
	}
	return math.Sqrt(sum / float64(n))
}

type collector struct {
	mu  sync.Mutex
	buf []byte
}

func (c *collector) WriteSample(s mediasdk.PCM16Sample) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, v := range s {
		c.buf = append(c.buf, byte(uint16(v)), byte(uint16(v)>>8))
	}
	return nil
}
func (c *collector) Close() error { return nil }
func (c *collector) snapshot() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.buf...)
}

func participantToken(t *testing.T, room, identity string) string {
	at := auth.NewAccessToken(devKey, devSecret)
	at.SetIdentity(identity).SetValidFor(time.Hour)
	at.SetVideoGrant(&auth.VideoGrant{RoomJoin: true, Room: room})
	tok, err := at.ToJWT()
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestIntegrationLiveKitDevServer(t *testing.T) {
	if os.Getenv("LIVEKIT_INTEGRATION") == "" {
		t.Skip("set LIVEKIT_INTEGRATION=1 with livekit-server --dev running")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	roomName := "itest-" + time.Now().Format("150405")
	agentName := "receptionist-itest"

	// 1. worker registers and receives an explicit dispatch
	jobs := make(chan Job, 4)
	release := make(chan struct{})
	var relOnce sync.Once
	defer relOnce.Do(func() { close(release) })
	w := &Worker{URL: devURL, APIKey: devKey, APISecret: devSecret, AgentName: agentName,
		Handle: func(ctx context.Context, j Job) error {
			jobs <- j
			select {
			case <-release: // hold the job open like a live call
			case <-ctx.Done():
			}
			return nil
		}}
	wctx, wcancel := context.WithCancel(context.Background())
	defer wcancel()
	go func() { _ = w.Run(wctx) }()
	time.Sleep(1500 * time.Millisecond) // let the worker register

	rc := lksdk.NewRoomServiceClient(devURL, devKey, devSecret)
	if _, err := rc.CreateRoom(ctx, &livekit.CreateRoomRequest{Name: roomName, EmptyTimeout: 60}); err != nil {
		t.Fatal(err)
	}
	dc := lksdk.NewAgentDispatchServiceClient(devURL, devKey, devSecret)
	if _, err := dc.CreateDispatch(ctx, &livekit.CreateAgentDispatchRequest{Room: roomName, AgentName: agentName}); err != nil {
		t.Fatalf("create dispatch: %v", err)
	}
	var job Job
	select {
	case job = <-jobs:
	case <-time.After(15 * time.Second):
		t.Fatal("no job assigned")
	}
	if job.RoomName != roomName || job.Token == "" {
		t.Fatalf("job %+v", job)
	}
	t.Logf("job assigned: id=%s room=%s", job.ID, job.RoomName)

	// The job must stay running while the call is live (it used to be reported
	// finished as soon as the handler returned).
	time.Sleep(500 * time.Millisecond)
	if w.ActiveJobs() != 1 {
		t.Errorf("active jobs = %d, want 1 while the call is live", w.ActiveJobs())
	}

	// 2. agent joins the room
	agent := &RoomTransport{URL: devURL, Token: job.Token, RoomName: roomName, APIKey: devKey, APISecret: devSecret}
	if err := agent.Connect(ctx); err != nil {
		t.Fatalf("agent connect: %v", err)
	}
	defer agent.Close()
	parts, err := rc.ListParticipants(ctx, &livekit.ListParticipantsRequest{Room: roomName})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range parts.Participants {
		t.Logf("participant %s kind=%s", p.Identity, p.Kind)
		if p.Kind == livekit.ParticipantInfo_AGENT {
			found = true
		}
	}
	if !found {
		t.Error("agent participant not listed in room")
	}

	// 3. caller joins, publishes audio, subscribes to agent audio
	callerAudio := &collector{}
	ccb := lksdk.NewRoomCallback()
	ccb.ParticipantCallback.OnTrackSubscribed = func(track *webrtc.TrackRemote, pub *lksdk.RemoteTrackPublication, rp *lksdk.RemoteParticipant) {
		if track.Kind() == webrtc.RTPCodecTypeAudio {
			_, err := media.NewPCMRemoteTrack(track, callerAudio, media.WithTargetSampleRate(24000), media.WithTargetChannels(1))
			if err != nil {
				t.Errorf("caller remote track: %v", err)
			}
		}
	}
	caller, err := lksdk.ConnectToRoomWithToken(devURL, participantToken(t, roomName, "sip_+15551230000"), ccb)
	if err != nil {
		t.Fatalf("caller connect: %v", err)
	}
	callerTrack, err := media.NewPCMLocalTrack(24000, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := caller.LocalParticipant.PublishTrack(callerTrack, &lksdk.TrackPublicationOptions{Name: "caller-mic"}); err != nil {
		t.Fatal(err)
	}

	// caller -> agent
	stopTone := make(chan struct{})
	go func() {
		for {
			select {
			case <-stopTone:
				return
			default:
			}
			_ = callerTrack.WriteSample(tone(440, 100, 24000))
			time.Sleep(100 * time.Millisecond)
		}
	}()
	var got []byte
	waitUntil(t, 15*time.Second, "caller audio at agent", func() bool {
		select {
		case b := <-agent.AudioIn():
			got = append(got, b...)
		default:
		}
		return len(got) > 24000 && energy(got) > 500
	})
	close(stopTone)
	t.Logf("agent received %d bytes of caller audio, rms %.0f", len(got), energy(got))

	// agent -> caller
	agentTone := tone(880, 2000, 24000)
	ab := make([]byte, len(agentTone)*2)
	for i, v := range agentTone {
		binary.LittleEndian.PutUint16(ab[i*2:], uint16(v))
	}
	if err := agent.Play(ab); err != nil {
		t.Fatalf("agent play: %v", err)
	}
	waitUntil(t, 15*time.Second, "agent audio at caller", func() bool {
		b := callerAudio.snapshot()
		return len(b) > 24000 && energy(b) > 500
	})
	t.Logf("caller received %d bytes of agent audio, rms %.0f", len(callerAudio.snapshot()), energy(callerAudio.snapshot()))

	// 4. DTMF
	if err := caller.LocalParticipant.PublishDTMF(5, "5"); err != nil {
		t.Fatal(err)
	}
	var d telephony.DTMF
	select {
	case d = <-agent.DTMFIn():
	case <-time.After(10 * time.Second):
		t.Fatal("DTMF not received by agent")
	}
	if d.Digit != "5" {
		t.Errorf("dtmf %+v", d)
	}
	t.Logf("agent received DTMF %q from %q", d.Digit, d.Participant)

	// 5. caller disconnect ends the call
	caller.Disconnect()
	select {
	case <-agent.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("caller disconnect did not end the call")
	}
	t.Log("caller disconnect ended the call")

	// 6. hangup / room deletion
	if err := agent.Hangup(ctx); err != nil {
		t.Logf("hangup returned (caller already gone): %v", err)
	}
	rooms, err := rc.ListRooms(ctx, &livekit.ListRoomsRequest{Names: []string{roomName}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rooms.Rooms) != 0 {
		if _, err := rc.DeleteRoom(ctx, &livekit.DeleteRoomRequest{Room: roomName}); err != nil {
			t.Fatalf("delete room: %v", err)
		}
		rooms, _ = rc.ListRooms(ctx, &livekit.ListRoomsRequest{Names: []string{roomName}})
		if len(rooms.Rooms) != 0 {
			t.Fatal("room still exists after deletion")
		}
	}
	t.Log("room gone after hangup/deletion")

	// 7. job finishes and reports status once the handler returns
	relOnce.Do(func() { close(release) })
	waitUntil(t, 10*time.Second, "job to finish", func() bool { return w.ActiveJobs() == 0 })
	t.Log("job finished after handler returned")
}
