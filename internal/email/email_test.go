package email

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
)

// fakeSMTP is a minimal SMTP server that records one message.
type fakeSMTP struct {
	ln   net.Listener
	mu   sync.Mutex
	data string
	rcpt []string
	from string
}

func startSMTP(t *testing.T) *fakeSMTP {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeSMTP{ln: ln}
	go s.serve()
	t.Cleanup(func() { ln.Close() })
	return s
}

func (s *fakeSMTP) serve() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handle(c)
	}
}

func (s *fakeSMTP) handle(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	w := func(l string) { _, _ = c.Write([]byte(l + "\r\n")) }
	w("220 fake ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			w("250-fake")
			w("250 OK")
		case strings.HasPrefix(cmd, "MAIL FROM"):
			s.mu.Lock()
			s.from = strings.TrimSpace(line)
			s.mu.Unlock()
			w("250 OK")
		case strings.HasPrefix(cmd, "RCPT TO"):
			s.mu.Lock()
			s.rcpt = append(s.rcpt, strings.TrimSpace(line))
			s.mu.Unlock()
			w("250 OK")
		case cmd == "DATA":
			w("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			s.mu.Lock()
			s.data = b.String()
			s.mu.Unlock()
			w("250 queued")
		case cmd == "QUIT":
			w("221 bye")
			return
		default:
			w("250 OK")
		}
	}
}

func TestSMTPSenderDelivers(t *testing.T) {
	s := startSMTP(t)
	host, portStr, _ := net.SplitHostPort(s.ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	off := false
	snd := &SMTPSender{Cfg: config.SMTPConfig{Host: host, Port: port, UseTLS: &off}}
	m := Message{From: "Reception <r@example.com>", To: []string{"Staff <staff@example.com>"}, Subject: "New message",
		Text: "plain body", HTML: "<p>html body</p>", Attachments: []Attachment{{Filename: "t.txt", Content: []byte("transcript text"), ContentType: "text/plain"}}}
	if err := snd.Send(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !strings.Contains(s.from, "r@example.com") || len(s.rcpt) != 1 || !strings.Contains(s.rcpt[0], "staff@example.com") {
		t.Errorf("envelope: %q %v", s.from, s.rcpt)
	}
	for _, want := range []string{"Subject: New message", "plain body", "html body", "t.txt", base64.StdEncoding.EncodeToString([]byte("transcript text"))} {
		if !strings.Contains(s.data, want) {
			t.Errorf("DATA missing %q:\n%s", want, s.data)
		}
	}
}

func TestResendSender(t *testing.T) {
	var got map[string]any
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/emails" {
			t.Errorf("path %s", r.URL.Path)
		}
		auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"id":"x"}`))
	}))
	defer srv.Close()
	s := &ResendSender{APIKey: "test-key", BaseURL: srv.URL}
	err := s.Send(context.Background(), Message{From: "a@example.com", To: []string{"b@example.com"}, Subject: "S", Text: "T",
		Attachments: []Attachment{{Filename: "f.txt", Content: []byte("hi")}}})
	if err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer test-key" || got["subject"] != "S" {
		t.Errorf("auth=%q body=%v", auth, got)
	}
	if atts, _ := got["attachments"].([]any); len(atts) != 1 {
		t.Errorf("attachments: %v", got["attachments"])
	}
}

func TestResendError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(422) }))
	defer srv.Close()
	if err := (&ResendSender{APIKey: "k", BaseURL: srv.URL}).Send(context.Background(), Message{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestSummarizer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":" Jane called. "}}]}`))
	}))
	defer srv.Close()
	s := &OpenAISummarizer{APIKey: "k", Model: "m", BaseURL: srv.URL}
	if got := s.Summarize(context.Background(), "Caller: hi", ""); got != "Jane called." {
		t.Errorf("summary %q", got)
	}
}

func TestSummarizerTimeoutReturnsEmpty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
	}))
	defer srv.Close()
	s := &OpenAISummarizer{APIKey: "k", Model: "m", BaseURL: srv.URL, Timeout: 50 * time.Millisecond}
	if got := s.Summarize(context.Background(), "x", ""); got != "" {
		t.Errorf("expected empty, got %q", got)
	}
}
