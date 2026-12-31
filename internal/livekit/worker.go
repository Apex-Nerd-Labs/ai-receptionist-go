package livekit

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/livekit/protocol/livekit"
	"google.golang.org/protobuf/proto"
)

// Job is a job assigned to this worker.
type Job struct {
	ID       string
	RoomName string
	Metadata string
	URL      string
	Token    string
}

// Worker registers with LiveKit as an agent worker and receives jobs.
type Worker struct {
	URL       string // LiveKit URL (ws://, wss://, http:// or https://)
	APIKey    string
	APISecret string
	AgentName string
	Logger    *slog.Logger
	// Handle runs a job. It is called in its own goroutine with a context that
	// lives as long as the worker (Run's ctx) or until the server terminates the
	// job, so a drop of the control websocket does not end live calls.
	Handle func(ctx context.Context, job Job) error
	// DrainTimeout is how long Run waits for running jobs after ctx is cancelled
	// (default 30s).
	DrainTimeout time.Duration
	// Heartbeat, if set, is called right after the worker registers with LiveKit
	// and then every 10 seconds while that control connection stays registered.
	// It stops being called when the connection drops, so a heartbeat file
	// goes stale while the worker is disconnected.
	Heartbeat func()

	mu      sync.Mutex
	conn    *websocket.Conn
	wmu     sync.Mutex
	jobs    map[string]context.CancelFunc
	jobsWG  sync.WaitGroup
	backoff time.Duration
}

func wsURL(u string) string {
	u = strings.TrimRight(u, "/")
	switch {
	case strings.HasPrefix(u, "http://"):
		u = "ws://" + strings.TrimPrefix(u, "http://")
	case strings.HasPrefix(u, "https://"):
		u = "wss://" + strings.TrimPrefix(u, "https://")
	}
	return u + "/agent"
}

func (w *Worker) log() *slog.Logger {
	if w.Logger != nil {
		return w.Logger
	}
	return slog.Default()
}

// send writes to the current control connection, if any. Job status updates
// after a reconnect go to the new connection; if none is open they are dropped.
func (w *Worker) send(_ context.Context, m *livekit.WorkerMessage) error {
	b, err := proto.Marshal(m)
	if err != nil {
		return err
	}
	w.mu.Lock()
	conn := w.conn
	w.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("worker control connection not open")
	}
	w.wmu.Lock()
	defer w.wmu.Unlock()
	wctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return conn.Write(wctx, websocket.MessageBinary, b)
}

// ActiveJobs returns the number of jobs currently running.
func (w *Worker) ActiveJobs() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.jobs)
}

// Run connects and serves jobs until ctx is cancelled, reconnecting on errors.
// Running jobs are not tied to the control connection. After ctx is cancelled,
// Run waits for running jobs to finish (DrainTimeout).
func (w *Worker) Run(ctx context.Context) error {
	w.mu.Lock()
	if w.jobs == nil {
		w.jobs = map[string]context.CancelFunc{}
	}
	w.mu.Unlock()
	backoff := time.Second
	for ctx.Err() == nil {
		registered, err := w.runOnce(ctx)
		if ctx.Err() != nil {
			break
		}
		if registered {
			backoff = time.Second // a healthy connection resets the backoff
		}
		w.log().Warn("livekit worker disconnected; reconnecting", "err", err, "in", backoff)
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
	drain := w.DrainTimeout
	if drain <= 0 {
		drain = 30 * time.Second
	}
	done := make(chan struct{})
	go func() { w.jobsWG.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(drain):
		w.log().Warn("drain timeout; cancelling running jobs", "jobs", w.ActiveJobs())
		w.mu.Lock()
		for _, cancel := range w.jobs {
			cancel()
		}
		w.mu.Unlock()
		<-done
	}
	return nil
}

func (w *Worker) startJob(ctx context.Context, j Job) {
	jctx, cancel := context.WithCancel(ctx)
	w.mu.Lock()
	w.jobs[j.ID] = cancel
	w.mu.Unlock()
	w.jobsWG.Add(1)
	go func() {
		defer w.jobsWG.Done()
		status := livekit.JobStatus_JS_SUCCESS
		errText := ""
		if w.Handle != nil {
			if err := w.Handle(jctx, j); err != nil {
				status = livekit.JobStatus_JS_FAILED
				errText = err.Error()
				w.log().Error("job failed", "job_id", j.ID, "err", err)
			}
		}
		if jctx.Err() != nil && status == livekit.JobStatus_JS_SUCCESS {
			status = livekit.JobStatus_JS_CANCELLED
		}
		cancel()
		w.mu.Lock()
		delete(w.jobs, j.ID)
		w.mu.Unlock()
		_ = w.send(context.Background(), &livekit.WorkerMessage{Message: &livekit.WorkerMessage_UpdateJob{UpdateJob: &livekit.UpdateJobStatus{
			JobId: j.ID, Status: status, Error: errText,
		}}})
	}()
}

func (w *Worker) terminateJob(id string) {
	w.mu.Lock()
	cancel := w.jobs[id]
	w.mu.Unlock()
	if cancel != nil {
		w.log().Info("job termination requested", "job_id", id)
		cancel()
	}
}

func (w *Worker) runOnce(ctx context.Context) (registered bool, err error) {
	var isRegistered atomic.Bool
	tok, err := WorkerToken(w.APIKey, w.APISecret)
	if err != nil {
		return false, err
	}
	conn, _, err := websocket.Dial(ctx, wsURL(w.URL), &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + tok}}})
	if err != nil {
		return false, fmt.Errorf("worker connect: %w", err)
	}
	conn.SetReadLimit(8 << 20)
	w.mu.Lock()
	w.conn = conn
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		w.conn = nil
		w.mu.Unlock()
		conn.Close(websocket.StatusNormalClosure, "")
	}()
	// cctx ends when this control connection ends; jobs use ctx instead.
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()

	if err := w.send(cctx, &livekit.WorkerMessage{Message: &livekit.WorkerMessage_Register{Register: &livekit.RegisterWorkerRequest{
		Type: livekit.JobType_JT_ROOM, AgentName: w.AgentName, Version: "aireceptionist-go",
	}}}); err != nil {
		return false, err
	}

	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-cctx.Done():
				return
			case <-t.C:
				if isRegistered.Load() {
					w.heartbeat()
				}
				_ = w.send(cctx, &livekit.WorkerMessage{Message: &livekit.WorkerMessage_Ping{Ping: &livekit.WorkerPing{Timestamp: time.Now().UnixMilli()}}})
			}
		}
	}()

	for {
		_, data, err := conn.Read(cctx)
		if err != nil {
			return registered, err
		}
		var msg livekit.ServerMessage
		if err := proto.Unmarshal(data, &msg); err != nil {
			continue
		}
		switch m := msg.Message.(type) {
		case *livekit.ServerMessage_Register:
			registered = true
			isRegistered.Store(true)
			w.log().Info("registered worker", "worker_id", m.Register.GetWorkerId(), "agent_name", w.AgentName)
			w.heartbeat()
		case *livekit.ServerMessage_Availability:
			job := m.Availability.GetJob()
			_ = w.send(cctx, &livekit.WorkerMessage{Message: &livekit.WorkerMessage_Availability{Availability: &livekit.AvailabilityResponse{
				JobId: job.GetId(), Available: true, ParticipantIdentity: "agent-" + job.GetId(), ParticipantName: "receptionist",
			}}})
		case *livekit.ServerMessage_Assignment:
			a := m.Assignment
			job := a.GetJob()
			url := a.GetUrl()
			if url == "" {
				url = w.URL
			}
			j := Job{ID: job.GetId(), RoomName: job.GetRoom().GetName(), Metadata: job.GetMetadata(), URL: url, Token: a.GetToken()}
			w.log().Info("job assigned", "job_id", j.ID, "room", j.RoomName)
			w.startJob(ctx, j)
		case *livekit.ServerMessage_Termination:
			w.terminateJob(m.Termination.GetJobId())
		case *livekit.ServerMessage_GoAway:
			w.log().Info("server asked worker to reconnect (go away); running jobs continue")
			return registered, nil
		}
	}
}

func (w *Worker) heartbeat() {
	if w.Heartbeat != nil {
		w.Heartbeat()
	}
}
