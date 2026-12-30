package realtime

import (
	"context"
	"sync"
)

// Sent records something the session sent to the mock model.
type Sent struct {
	Kind    string // audio, tool_result, speak, create_response, cancel
	Audio   []byte
	CallID  string
	Text    string
	AudioMs int // for truncate
}

// MockSession is a scriptable in-memory model session.
type MockSession struct {
	Cfg     SessionConfig
	events  chan Event
	mu      sync.Mutex
	SentLog []Sent
	closed  bool
	notify  chan struct{}
}

// NewMockSession creates a mock session.
func NewMockSession(cfg SessionConfig) *MockSession {
	return &MockSession{Cfg: cfg, events: make(chan Event, 256), notify: make(chan struct{}, 1)}
}

// Emit pushes an event to the consumer.
func (m *MockSession) Emit(e Event) {
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return
	}
	m.events <- e
}

func (m *MockSession) record(s Sent) {
	m.mu.Lock()
	m.SentLog = append(m.SentLog, s)
	m.mu.Unlock()
	select {
	case m.notify <- struct{}{}:
	default:
	}
}

// Sent returns a copy of the log.
func (m *MockSession) Sent() []Sent {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Sent(nil), m.SentLog...)
}

// Notify signals when something was sent.
func (m *MockSession) Notify() <-chan struct{} { return m.notify }

func (m *MockSession) SendAudio(_ context.Context, pcm []byte) error {
	m.record(Sent{Kind: "audio", Audio: pcm})
	return nil
}
func (m *MockSession) SendToolResult(_ context.Context, id, out string) error {
	m.record(Sent{Kind: "tool_result", CallID: id, Text: out})
	return nil
}
func (m *MockSession) Speak(_ context.Context, text string) error {
	m.record(Sent{Kind: "speak", Text: text})
	return nil
}
func (m *MockSession) CreateResponse(context.Context) error {
	m.record(Sent{Kind: "create_response"})
	return nil
}
func (m *MockSession) CancelResponse(context.Context) error {
	m.record(Sent{Kind: "cancel"})
	return nil
}

// Truncate implements Session.
func (m *MockSession) Truncate(_ context.Context, itemID string, audioEndMs int) error {
	m.record(Sent{Kind: "truncate", CallID: itemID, AudioMs: audioEndMs})
	return nil
}

func (m *MockSession) Events() <-chan Event { return m.events }
func (m *MockSession) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.closed {
		m.closed = true
		close(m.events)
	}
	return nil
}

// MockDialer hands out MockSessions and keeps references to them.
type MockDialer struct {
	mu       sync.Mutex
	Sessions []*MockSession
	OnDial   func(*MockSession)
	created  chan *MockSession
}

// Dial implements Dialer.
func (d *MockDialer) Dial(_ context.Context, cfg SessionConfig) (Session, error) {
	s := NewMockSession(cfg)
	d.mu.Lock()
	d.Sessions = append(d.Sessions, s)
	d.mu.Unlock()
	if d.OnDial != nil {
		d.OnDial(s)
	}
	return s, nil
}

// Count returns the number of sessions dialed.
func (d *MockDialer) Count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.Sessions)
}

// Session returns the i-th session dialed.
func (d *MockDialer) Session(i int) *MockSession {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.Sessions[i]
}
