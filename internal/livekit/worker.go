package livekit

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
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
	// Handle runs a job. It is called in its own goroutine.
	Handle func(ctx context.Context, job Job)

	conn *websocket.Conn
	wmu  sync.Mutex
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

func (w *Worker) send(ctx context.Context, m *livekit.WorkerMessage) error {
	b, err := proto.Marshal(m)
	if err != nil {
		return err
	}
	w.wmu.Lock()
	defer w.wmu.Unlock()
	return w.conn.Write(ctx, websocket.MessageBinary, b)
}

// Run connects and serves jobs until ctx is cancelled, reconnecting on errors.
func (w *Worker) Run(ctx context.Context) error {
	backoff := time.Second
	for ctx.Err() == nil {
		err := w.runOnce(ctx)
		if ctx.Err() != nil {
			return nil
		}
		w.log().Warn("livekit worker disconnected; reconnecting", "err", err, "in", backoff)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
	return nil
}

func (w *Worker) runOnce(ctx context.Context) error {
	tok, err := WorkerToken(w.APIKey, w.APISecret)
	if err != nil {
		return err
	}
	conn, _, err := websocket.Dial(ctx, wsURL(w.URL), &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + tok}}})
	if err != nil {
		return fmt.Errorf("worker connect: %w", err)
	}
	conn.SetReadLimit(8 << 20)
	w.conn = conn
	defer conn.Close(websocket.StatusNormalClosure, "")
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()

	if err := w.send(cctx, &livekit.WorkerMessage{Message: &livekit.WorkerMessage_Register{Register: &livekit.RegisterWorkerRequest{
		Type: livekit.JobType_JT_ROOM, AgentName: w.AgentName, Version: "aireceptionist-go",
	}}}); err != nil {
		return err
	}

	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-cctx.Done():
				return
			case <-t.C:
				_ = w.send(cctx, &livekit.WorkerMessage{Message: &livekit.WorkerMessage_Ping{Ping: &livekit.WorkerPing{Timestamp: time.Now().UnixMilli()}}})
			}
		}
	}()

	pending := map[string]*livekit.Job{}
	for {
		_, data, err := conn.Read(cctx)
		if err != nil {
			return err
		}
		var msg livekit.ServerMessage
		if err := proto.Unmarshal(data, &msg); err != nil {
			continue
		}
		switch m := msg.Message.(type) {
		case *livekit.ServerMessage_Register:
			w.log().Info("registered worker", "worker_id", m.Register.GetWorkerId(), "agent_name", w.AgentName)
		case *livekit.ServerMessage_Availability:
			job := m.Availability.GetJob()
			pending[job.GetId()] = job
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
			if w.Handle != nil {
				go func() {
					w.Handle(cctx, j)
					_ = w.send(context.Background(), &livekit.WorkerMessage{Message: &livekit.WorkerMessage_UpdateJob{UpdateJob: &livekit.UpdateJobStatus{
						JobId: j.ID, Status: livekit.JobStatus_JS_SUCCESS,
					}}})
				}()
			}
		case *livekit.ServerMessage_Termination:
			w.log().Info("job terminated", "job_id", m.Termination.GetJobId())
		}
	}
}
