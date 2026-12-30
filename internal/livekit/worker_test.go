package livekit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"google.golang.org/protobuf/proto"
)

func TestWorkerTokenHasAgentGrant(t *testing.T) {
	tok, err := WorkerToken("APIkey", "secretsecretsecretsecretsecret12")
	if err != nil {
		t.Fatal(err)
	}
	v, err := auth.ParseAPIToken(tok)
	if err != nil {
		t.Fatal(err)
	}
	_, grants, err := v.Verify("secretsecretsecretsecretsecret12")
	if err != nil {
		t.Fatal(err)
	}
	if grants.Video == nil || !grants.Video.Agent {
		t.Fatalf("agent grant missing: %+v", grants.Video)
	}
}

func TestWorkerRegistersAndReceivesJob(t *testing.T) {
	msgs := make(chan *livekit.WorkerMessage, 16)
	var authz string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/agent" {
			http.NotFound(w, r)
			return
		}
		authz = r.Header.Get("Authorization")
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		send := func(m *livekit.ServerMessage) {
			b, _ := proto.Marshal(m)
			_ = c.Write(ctx, websocket.MessageBinary, b)
		}
		registered := false
		for {
			_, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			var m livekit.WorkerMessage
			if proto.Unmarshal(data, &m) != nil {
				continue
			}
			msgs <- &m
			if m.GetRegister() != nil && !registered {
				registered = true
				send(&livekit.ServerMessage{Message: &livekit.ServerMessage_Register{Register: &livekit.RegisterWorkerResponse{WorkerId: "w1"}}})
				job := &livekit.Job{Id: "job1", Room: &livekit.Room{Name: "call-room"}}
				send(&livekit.ServerMessage{Message: &livekit.ServerMessage_Availability{Availability: &livekit.AvailabilityRequest{Job: job}}})
				send(&livekit.ServerMessage{Message: &livekit.ServerMessage_Assignment{Assignment: &livekit.JobAssignment{Job: job, Token: "jobtok"}}})
			}
		}
	}))
	defer srv.Close()

	var mu sync.Mutex
	var jobs []Job
	w := &Worker{URL: srv.URL, APIKey: "APIkey", APISecret: "secretsecretsecretsecretsecret12", AgentName: "receptionist",
		Handle: func(ctx context.Context, j Job) error { mu.Lock(); jobs = append(jobs, j); mu.Unlock(); return nil }}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = w.Run(ctx); close(done) }()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(jobs)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	srv.CloseClientConnections()

	mu.Lock()
	defer mu.Unlock()
	if len(jobs) != 1 || jobs[0].RoomName != "call-room" || jobs[0].Token != "jobtok" {
		t.Fatalf("jobs: %+v", jobs)
	}
	if !strings.HasPrefix(authz, "Bearer ") {
		t.Errorf("missing bearer auth: %q", authz)
	}
	sawRegister, sawAvail := false, false
drain:
	for {
		var m *livekit.WorkerMessage
		select {
		case m = <-msgs:
		default:
			break drain
		}
		if r := m.GetRegister(); r != nil {
			sawRegister = r.GetAgentName() == "receptionist"
		}
		if a := m.GetAvailability(); a != nil && a.GetAvailable() {
			sawAvail = true
		}
	}
	if !sawRegister || !sawAvail {
		t.Errorf("register=%v availability=%v", sawRegister, sawAvail)
	}
}
