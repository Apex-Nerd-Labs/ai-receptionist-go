package livekit

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/livekit/protocol/livekit"
	"google.golang.org/protobuf/proto"
)

// fakeAgentServer is a minimal LiveKit agent control plane for worker tests.
type fakeAgentServer struct {
	mu       sync.Mutex
	conns    []*websocket.Conn
	statuses chan *livekit.UpdateJobStatus
	regs     int
	srvURL   string
}

func (f *fakeAgentServer) send(m *livekit.ServerMessage) {
	b, _ := proto.Marshal(m)
	f.mu.Lock()
	defer f.mu.Unlock()
	if n := len(f.conns); n > 0 {
		_ = f.conns[n-1].Write(context.Background(), websocket.MessageBinary, b)
	}
}

func (f *fakeAgentServer) dropLast() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if n := len(f.conns); n > 0 {
		f.conns[n-1].CloseNow()
	}
}

func (f *fakeAgentServer) connections() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.regs
}

func startFakeAgentServer(t *testing.T) *fakeAgentServer {
	f := &fakeAgentServer{statuses: make(chan *livekit.UpdateJobStatus, 8)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		f.mu.Lock()
		f.conns = append(f.conns, c)
		f.mu.Unlock()
		for {
			_, data, err := c.Read(r.Context())
			if err != nil {
				return
			}
			var m livekit.WorkerMessage
			if proto.Unmarshal(data, &m) != nil {
				continue
			}
			if m.GetRegister() != nil {
				f.mu.Lock()
				f.regs++
				f.mu.Unlock()
				b, _ := proto.Marshal(&livekit.ServerMessage{Message: &livekit.ServerMessage_Register{Register: &livekit.RegisterWorkerResponse{WorkerId: "w"}}})
				_ = c.Write(r.Context(), websocket.MessageBinary, b)
			}
			if u := m.GetUpdateJob(); u != nil {
				f.statuses <- u
			}
		}
	}))
	t.Cleanup(srv.Close)
	f.srvURL = srv.URL
	return f
}

var _ = http.StatusOK

func assign(f *fakeAgentServer, id string) {
	job := &livekit.Job{Id: id, Room: &livekit.Room{Name: "room-" + id}}
	f.send(&livekit.ServerMessage{Message: &livekit.ServerMessage_Assignment{Assignment: &livekit.JobAssignment{Job: job, Token: "tok"}}})
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func TestJobSurvivesControlDisconnectAndReportsStatus(t *testing.T) {
	f := startFakeAgentServer(t)
	started := make(chan struct{})
	release := make(chan struct{})
	var cancelled bool
	var mu sync.Mutex
	w := &Worker{URL: f.srvURL, APIKey: "APIkey", APISecret: "secretsecretsecretsecretsecret12", AgentName: "receptionist",
		Handle: func(ctx context.Context, j Job) error {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				mu.Lock()
				cancelled = true
				mu.Unlock()
			}
			return errors.New("boom")
		}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = w.Run(ctx); close(done) }()
	waitFor(t, "register", func() bool { return f.connections() >= 1 })
	assign(f, "j1")
	<-started

	f.dropLast()
	waitFor(t, "reconnect", func() bool { return f.connections() >= 2 })
	mu.Lock()
	if cancelled {
		t.Error("job was cancelled by control socket drop")
	}
	mu.Unlock()
	if w.ActiveJobs() != 1 {
		t.Errorf("active jobs = %d", w.ActiveJobs())
	}
	close(release)
	select {
	case u := <-f.statuses:
		if u.GetJobId() != "j1" || u.GetStatus() != livekit.JobStatus_JS_FAILED || u.GetError() != "boom" {
			t.Errorf("status %+v", u)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no job status reported")
	}
	cancel()
	<-done
}

func TestTerminationCancelsJob(t *testing.T) {
	f := startFakeAgentServer(t)
	started := make(chan struct{})
	ended := make(chan struct{})
	w := &Worker{URL: f.srvURL, APIKey: "APIkey", APISecret: "secretsecretsecretsecretsecret12", AgentName: "receptionist",
		Handle: func(ctx context.Context, j Job) error {
			close(started)
			<-ctx.Done()
			close(ended)
			return nil
		}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = w.Run(ctx); close(done) }()
	waitFor(t, "register", func() bool { return f.connections() >= 1 })
	assign(f, "j2")
	<-started
	f.send(&livekit.ServerMessage{Message: &livekit.ServerMessage_Termination{Termination: &livekit.JobTermination{JobId: "j2"}}})
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("termination did not cancel the job")
	}
	select {
	case u := <-f.statuses:
		if u.GetStatus() != livekit.JobStatus_JS_CANCELLED {
			t.Errorf("status %v", u.GetStatus())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no status")
	}
	cancel()
	<-done
}

func TestShutdownDrainsRunningJobs(t *testing.T) {
	f := startFakeAgentServer(t)
	started := make(chan struct{})
	release := make(chan struct{})
	w := &Worker{URL: f.srvURL, APIKey: "APIkey", APISecret: "secretsecretsecretsecretsecret12", AgentName: "receptionist",
		Handle: func(ctx context.Context, j Job) error {
			close(started)
			<-release
			return nil
		}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = w.Run(ctx); close(done) }()
	waitFor(t, "register", func() bool { return f.connections() >= 1 })
	assign(f, "j3")
	<-started
	cancel()
	select {
	case <-done:
		t.Fatal("Run returned before the running job finished")
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after job finished")
	}
}
