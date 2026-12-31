package modelcheck

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/email"
)

func fakeOpenAI(t *testing.T, models map[string]string, gone map[string]bool) *Client {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		var data []map[string]string
		for id, sd := range models {
			m := map[string]string{"id": id}
			if sd != "" {
				m["shutdown_date"] = sd
			}
			data = append(data, m)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	})
	mux.HandleFunc("/v1/realtime", func(w http.ResponseWriter, r *http.Request) {
		model := r.URL.Query().Get("model")
		if gone[model] {
			http.Error(w, "model not found", 404)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"session.created"}`))
		_, _, _ = c.Read(r.Context())
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &Client{APIBase: srv.URL + "/v1", RealtimeBase: "ws" + strings.TrimPrefix(srv.URL, "http") + "/v1/realtime"}
}

func TestNewerModels(t *testing.T) {
	avail := map[string]*time.Time{"gpt-realtime": nil, "gpt-realtime-2": nil, "gpt-realtime-3": nil, "gpt-4o": nil}
	got := NewerModels("gpt-realtime", avail, time.Now())
	if len(got) != 2 || got[0] != "gpt-realtime-3" {
		t.Fatalf("newer = %v", got)
	}
}

func TestHealthyModelNoNotices(t *testing.T) {
	c := fakeOpenAI(t, map[string]string{"gpt-realtime": ""}, nil)
	cfg, err := config.Load(filepath.Join("..", "..", "configs", "businesses", "example-dental.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Voice.Model = "gpt-realtime"
	cfg.Email = nil
	res, err := Run(context.Background(), cfg, Options{Client: c, StatusPath: filepath.Join(t.TempDir(), "s.json"), Getenv: func(string) string { return "k" }})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Notices) != 0 || len(res.Healthy) != 1 {
		t.Errorf("notices=%v healthy=%v", res.Notices, res.Healthy)
	}
}

func TestRetiredModelAutoReplaced(t *testing.T) {
	c := fakeOpenAI(t, map[string]string{"gpt-realtime-2": ""}, map[string]bool{"gpt-realtime": true})
	cfg, err := config.Load(filepath.Join("..", "..", "configs", "businesses", "example-dental.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Voice.Model = "gpt-realtime"
	cfg.Email = &config.EmailConfig{From: "r@example.com"}
	cfg.ModelCheck.AlertTo = []string{"ops@example.com"}
	status := filepath.Join(t.TempDir(), "s.json")
	mem := &email.MemorySender{}
	res, err := Run(context.Background(), cfg, Options{Client: c, StatusPath: status, Sender: mem, Getenv: func(string) string { return "k" }})
	if err != nil {
		t.Fatal(err)
	}
	if res.Replacements["gpt-realtime"] != "gpt-realtime-2" {
		t.Fatalf("replacements = %v, notices = %v", res.Replacements, res.Notices)
	}
	if ActiveModel("gpt-realtime", status) != "gpt-realtime-2" {
		t.Errorf("replacement not persisted")
	}
	if len(mem.Messages()) != 1 || !strings.Contains(mem.Messages()[0].Subject, "ACTION NEEDED") {
		t.Errorf("alert emails: %+v", mem.Messages())
	}
	// second run same day: alert not repeated
	if _, err := Run(context.Background(), cfg, Options{Client: c, StatusPath: status, Sender: mem, Getenv: func(string) string { return "k" }}); err != nil {
		t.Fatal(err)
	}
	if len(mem.Messages()) > 2 {
		t.Errorf("alerts repeated too often: %d", len(mem.Messages()))
	}
}
