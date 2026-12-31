// Package email implements email transport (SMTP, Resend), templates and
// call summaries.
package email

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/smtp"
	"net/textproto"
	"strings"
	"sync"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
)

// Attachment is a file attached to an email.
type Attachment struct {
	Filename    string
	Content     []byte
	ContentType string
}

// Message is an email to send.
type Message struct {
	From        string
	To          []string
	Subject     string
	Text        string
	HTML        string
	Attachments []Attachment
	ReplyTo     string
}

// Sender sends email.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

// SendError is returned when sending fails.
type SendError struct{ Err error }

func (e *SendError) Error() string { return "email send failed: " + e.Err.Error() }
func (e *SendError) Unwrap() error { return e.Err }

// NewSender builds the sender configured in email.sender.
func NewSender(cfg *config.EmailConfig) (Sender, error) {
	if cfg == nil {
		return nil, errors.New("no email config")
	}
	switch cfg.Sender.Type {
	case "smtp":
		return &SMTPSender{Cfg: *cfg.Sender.SMTP}, nil
	case "resend":
		return &ResendSender{APIKey: cfg.Sender.Resend.APIKey, BaseURL: "https://api.resend.com"}, nil
	}
	return nil, fmt.Errorf("unknown email sender type %q", cfg.Sender.Type)
}

func encodeHeader(s string) string { return mime.QEncoding.Encode("utf-8", s) }

// BuildMIME renders an RFC 5322 message.
func BuildMIME(m Message) []byte {
	var buf bytes.Buffer
	boundaryMixed := fmt.Sprintf("mixed_%d", time.Now().UnixNano())
	boundaryAlt := fmt.Sprintf("alt_%d", time.Now().UnixNano())
	fmt.Fprintf(&buf, "From: %s\r\n", m.From)
	fmt.Fprintf(&buf, "To: %s\r\n", strings.Join(m.To, ", "))
	if m.ReplyTo != "" {
		fmt.Fprintf(&buf, "Reply-To: %s\r\n", m.ReplyTo)
	}
	fmt.Fprintf(&buf, "Subject: %s\r\n", encodeHeader(m.Subject))
	fmt.Fprintf(&buf, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	buf.WriteString("MIME-Version: 1.0\r\n")

	writeBody := func(w io.Writer) {
		if m.HTML == "" {
			fmt.Fprintf(w, "Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
			qp := quotedprintable.NewWriter(w)
			qp.Write([]byte(m.Text))
			qp.Close()
			return
		}
		mw := multipart.NewWriter(w)
		mw.SetBoundary(boundaryAlt)
		fmt.Fprintf(w, "Content-Type: multipart/alternative; boundary=%s\r\n\r\n", boundaryAlt)
		p, _ := mw.CreatePart(textproto.MIMEHeader{"Content-Type": {"text/plain; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"}})
		qp := quotedprintable.NewWriter(p)
		qp.Write([]byte(m.Text))
		qp.Close()
		p, _ = mw.CreatePart(textproto.MIMEHeader{"Content-Type": {"text/html; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"}})
		qp = quotedprintable.NewWriter(p)
		qp.Write([]byte(m.HTML))
		qp.Close()
		mw.Close()
	}

	if len(m.Attachments) == 0 {
		writeBody(&buf)
		return buf.Bytes()
	}
	mw := multipart.NewWriter(&buf)
	mw.SetBoundary(boundaryMixed)
	fmt.Fprintf(&buf, "Content-Type: multipart/mixed; boundary=%s\r\n\r\n", boundaryMixed)
	var body bytes.Buffer
	writeBody(&body)
	fmt.Fprintf(&buf, "--%s\r\n%s\r\n", boundaryMixed, strings.ReplaceAll(body.String(), "\n", "\r\n"))
	// body already has CRLF; fix doubled CR
	_ = 0
	for _, a := range m.Attachments {
		ct := a.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		fmt.Fprintf(&buf, "--%s\r\nContent-Type: %s\r\nContent-Disposition: attachment; filename=%q\r\nContent-Transfer-Encoding: base64\r\n\r\n", boundaryMixed, ct, a.Filename)
		enc := base64.StdEncoding.EncodeToString(a.Content)
		for len(enc) > 76 {
			buf.WriteString(enc[:76] + "\r\n")
			enc = enc[76:]
		}
		buf.WriteString(enc + "\r\n")
	}
	fmt.Fprintf(&buf, "--%s--\r\n", boundaryMixed)
	return buf.Bytes()
}

// SMTPSender sends via SMTP (STARTTLS when enabled).
type SMTPSender struct {
	Cfg config.SMTPConfig
	// ImplicitTLS uses TLS from connect (port 465).
	ImplicitTLS bool
}

func addrOnly(s string) string {
	if i := strings.LastIndex(s, "<"); i >= 0 {
		if j := strings.Index(s[i:], ">"); j > 0 {
			return strings.TrimSpace(s[i+1 : i+j])
		}
	}
	return strings.TrimSpace(s)
}

func (s *SMTPSender) Send(ctx context.Context, m Message) error {
	addr := net.JoinHostPort(s.Cfg.Host, fmt.Sprint(s.Cfg.Port))
	d := net.Dialer{Timeout: 15 * time.Second}
	var conn net.Conn
	var err error
	if s.ImplicitTLS || s.Cfg.Port == 465 {
		conn, err = tls.DialWithDialer(&d, "tcp", addr, &tls.Config{ServerName: s.Cfg.Host})
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return &SendError{err}
	}
	c, err := smtp.NewClient(conn, s.Cfg.Host)
	if err != nil {
		conn.Close()
		return &SendError{err}
	}
	defer c.Close()
	if s.Cfg.TLSEnabled() && !(s.ImplicitTLS || s.Cfg.Port == 465) {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(&tls.Config{ServerName: s.Cfg.Host}); err != nil {
				return &SendError{err}
			}
		}
	}
	if s.Cfg.Username != "" {
		if ok, _ := c.Extension("AUTH"); ok {
			if err := c.Auth(smtp.PlainAuth("", s.Cfg.Username, s.Cfg.Password, s.Cfg.Host)); err != nil {
				return &SendError{err}
			}
		}
	}
	if err := c.Mail(addrOnly(m.From)); err != nil {
		return &SendError{err}
	}
	for _, to := range m.To {
		if err := c.Rcpt(addrOnly(to)); err != nil {
			return &SendError{err}
		}
	}
	w, err := c.Data()
	if err != nil {
		return &SendError{err}
	}
	if _, err := w.Write(BuildMIME(m)); err != nil {
		return &SendError{err}
	}
	if err := w.Close(); err != nil {
		return &SendError{err}
	}
	return c.Quit()
}

// ResendSender sends through the Resend HTTP API.
type ResendSender struct {
	APIKey  string
	BaseURL string
	Client  *http.Client
}

func (s *ResendSender) Send(ctx context.Context, m Message) error {
	body := map[string]any{"from": m.From, "to": m.To, "subject": m.Subject, "text": m.Text}
	if m.HTML != "" {
		body["html"] = m.HTML
	}
	if m.ReplyTo != "" {
		body["reply_to"] = m.ReplyTo
	}
	if len(m.Attachments) > 0 {
		var atts []map[string]string
		for _, a := range m.Attachments {
			atts = append(atts, map[string]string{"filename": a.Filename, "content": base64.StdEncoding.EncodeToString(a.Content)})
		}
		body["attachments"] = atts
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(s.BaseURL, "/")+"/emails", bytes.NewReader(b))
	if err != nil {
		return &SendError{err}
	}
	req.Header.Set("Authorization", "Bearer "+s.APIKey)
	req.Header.Set("Content-Type", "application/json")
	cl := s.Client
	if cl == nil {
		cl = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := cl.Do(req)
	if err != nil {
		return &SendError{err}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		rb, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return &SendError{fmt.Errorf("resend HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(rb)))}
	}
	return nil
}

// MemorySender records messages; used by tests and demo mode.
type MemorySender struct {
	mu   sync.Mutex
	Sent []Message
	Err  error
}

func (s *MemorySender) Send(_ context.Context, m Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Err != nil {
		return s.Err
	}
	s.Sent = append(s.Sent, m)
	return nil
}

// Messages returns a copy of sent messages.
func (s *MemorySender) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Message(nil), s.Sent...)
}
