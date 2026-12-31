package livekit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/livekit/protocol/livekit"
	"google.golang.org/protobuf/proto"
)

// heartbeatServer is a fake LiveKit agent endpoint that answers registration
// only when register is true.
func heartbeatServer(register bool) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		for {
			_, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			var m livekit.WorkerMessage
			if proto.Unmarshal(data, &m) != nil {
				continue
			}
			if m.GetRegister() != nil && register {
				b, _ := proto.Marshal(&livekit.ServerMessage{Message: &livekit.ServerMessage_Register{Register: &livekit.RegisterWorkerResponse{WorkerId: "w1"}}})
				_ = c.Write(ctx, websocket.MessageBinary, b)
			}
		}
	}))
}

func runHeartbeatWorker(t *testing.T, url string, wait time.Duration) int32 {
	t.Helper()
	var beats atomic.Int32
	w := &Worker{URL: url, APIKey: "APIkey", APISecret: "secretsecretsecretsecretsecret12", AgentName: "receptionist",
		Heartbeat: func() { beats.Add(1) }}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = w.Run(ctx); close(done) }()
	deadline := time.Now().Add(wait)
	for beats.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	return beats.Load()
}

func TestWorkerHeartbeatOnlyWhileRegistered(t *testing.T) {
	quiet := heartbeatServer(false)
	defer quiet.Close()
	if n := runHeartbeatWorker(t, quiet.URL, 500*time.Millisecond); n != 0 {
		t.Errorf("heartbeat called %d times without registration", n)
	}

	ok := heartbeatServer(true)
	defer ok.Close()
	if n := runHeartbeatWorker(t, ok.URL, 5*time.Second); n == 0 {
		t.Error("heartbeat not called after registration")
	}
}
