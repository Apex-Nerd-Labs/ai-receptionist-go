// Package telephony defines the call transport abstraction and a mock
// transport for offline runs and tests.
package telephony

import (
	"context"
	"sync"
	"time"
)

// DTMF is a keypad press from a participant.
type DTMF struct {
	Digit       string
	Participant string
}

// Transport is one live call's media and control plane. Audio is PCM16
// 24 kHz mono in both directions.
type Transport interface {
	// CallerPhone returns the caller's number if known.
	CallerPhone() string
	// CallerIdentity returns the SIP participant identity.
	CallerIdentity() string
	// AudioIn yields caller audio frames.
	AudioIn() <-chan []byte
	// DTMFIn yields keypad presses.
	DTMFIn() <-chan DTMF
	// Play queues agent audio for playback to the caller.
	Play(pcm []byte) error
	// ClearPlayback drops queued agent audio (caller barge-in).
	ClearPlayback()
	// WaitPlayout blocks until queued audio has played.
	WaitPlayout(ctx context.Context)
	// QueuedDuration is how much queued agent audio has not been played yet.
	QueuedDuration() time.Duration
	// Transfer performs a SIP REFER of the caller to uri.
	Transfer(ctx context.Context, uri string) error
	// Hangup ends the call for everyone.
	Hangup(ctx context.Context) error
	// Done is closed when the caller disconnects or the room closes.
	Done() <-chan struct{}
}

// Recorder starts and stops call recording.
type Recorder interface {
	Start(ctx context.Context, callID string) error
	// Stop returns the artifact location (path or URL).
	Stop(ctx context.Context) (string, error)
}

// MockTransport is an in-memory transport.
type MockTransport struct {
	Phone    string
	Identity string

	audio chan []byte
	dtmf  chan DTMF
	done  chan struct{}
	once  sync.Once

	mu          sync.Mutex
	Played      []byte
	Transfers   []string
	HungUp      bool
	Cleared     int
	TransferErr error
	queue       *PlayQueue
}

// NewMockTransport creates a mock transport.
func NewMockTransport(phone string) *MockTransport {
	return &MockTransport{Phone: phone, Identity: "sip_" + phone, audio: make(chan []byte, 64), dtmf: make(chan DTMF, 16), done: make(chan struct{})}
}

func (m *MockTransport) CallerPhone() string    { return m.Phone }
func (m *MockTransport) CallerIdentity() string { return m.Identity }
func (m *MockTransport) AudioIn() <-chan []byte { return m.audio }
func (m *MockTransport) DTMFIn() <-chan DTMF    { return m.dtmf }

// PushAudio simulates caller audio.
func (m *MockTransport) PushAudio(pcm []byte) { m.audio <- pcm }

// Press simulates a keypad press by the caller.
func (m *MockTransport) Press(digit string) { m.dtmf <- DTMF{Digit: digit, Participant: m.Identity} }

// Disconnect simulates the caller hanging up.
func (m *MockTransport) Disconnect() { m.once.Do(func() { close(m.done) }) }

func (m *MockTransport) Play(pcm []byte) error {
	m.mu.Lock()
	m.Played = append(m.Played, pcm...)
	q := m.queue
	m.mu.Unlock()
	if q != nil {
		q.Add(len(pcm))
	}
	return nil
}

// QueuedDuration estimates unplayed audio (PCM16 24 kHz mono).
func (m *MockTransport) QueuedDuration() time.Duration {
	m.mu.Lock()
	if m.queue == nil {
		m.queue = NewPlayQueue(48000)
	}
	q := m.queue
	m.mu.Unlock()
	return q.Remaining()
}

// PlayedBytes returns how much audio was played.
func (m *MockTransport) PlayedBytes() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.Played)
}

func (m *MockTransport) ClearPlayback() {
	m.mu.Lock()
	q := m.queue
	if q != nil {
		q.Clear()
	}
	m.Cleared++
	m.mu.Unlock()
}
func (m *MockTransport) WaitPlayout(context.Context) {}

func (m *MockTransport) Transfer(_ context.Context, uri string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.TransferErr != nil {
		return m.TransferErr
	}
	m.Transfers = append(m.Transfers, uri)
	return nil
}

func (m *MockTransport) Hangup(context.Context) error {
	m.mu.Lock()
	m.HungUp = true
	m.mu.Unlock()
	m.Disconnect()
	return nil
}

func (m *MockTransport) Done() <-chan struct{} { return m.done }

// IsHungUp reports whether Hangup was called.
func (m *MockTransport) IsHungUp() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.HungUp
}

// MockRecorder records start/stop calls and writes a placeholder file.
type MockRecorder struct {
	mu      sync.Mutex
	Started bool
	Stopped bool
	Path    string
	Err     error
}

func (r *MockRecorder) Start(context.Context, string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Started = true
	return r.Err
}

func (r *MockRecorder) Stop(context.Context) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Stopped = true
	return r.Path, r.Err
}

// TransferList returns a copy of transfer URIs.
func (m *MockTransport) TransferList() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.Transfers...)
}
