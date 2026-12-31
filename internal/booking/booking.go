// Package booking implements Google Calendar availability and booking.
package booking

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
)

// Interval is a busy interval.
type Interval struct{ Start, End time.Time }

// Slot is a proposed appointment slot.
type Slot struct {
	Start time.Time
	End   time.Time
}

// StartISO is the ISO string the LLM must echo back.
func (s Slot) StartISO() string { return s.Start.Format(time.RFC3339) }

// Calendar is the calendar backend.
type Calendar interface {
	FreeBusy(ctx context.Context, min, max time.Time) ([]Interval, error)
	CreateEvent(ctx context.Context, ev EventRequest) (EventResult, error)
}

// EventRequest describes an event to create.
type EventRequest struct {
	Start, End    time.Time
	Summary       string
	Description   string
	TimeZone      string
	AttendeeEmail string
}

// EventResult is the created event.
type EventResult struct {
	ID       string `json:"id"`
	HTMLLink string `json:"htmlLink"`
}

func overlaps(aS, aE, bS, bE time.Time) bool { return aS.Before(bE) && bS.Before(aE) }

func hhmm(s string) (int, int) {
	var h, m int
	fmt.Sscanf(s, "%d:%d", &h, &m)
	return h, m
}

func fitsHours(start, end time.Time, hours config.WeeklyHours, tz *time.Location) bool {
	ls, le := start.In(tz), end.In(tz)
	if ls.YearDay() != le.YearDay() || ls.Year() != le.Year() {
		return false
	}
	dh := hours.For(ls.Weekday())
	if dh == nil {
		return false
	}
	oh, om := hhmm(dh.Open)
	ch, cm := hhmm(dh.Close)
	open := time.Date(ls.Year(), ls.Month(), ls.Day(), oh, om, 0, 0, tz)
	closeT := time.Date(ls.Year(), ls.Month(), ls.Day(), ch, cm, 0, 0, tz)
	return !ls.Before(open) && !le.After(closeT)
}

// FindSlots returns up to 3 free slots nearest preferred.
func FindSlots(hours config.WeeklyHours, tz *time.Location, cal config.CalendarConfig, preferred time.Time, busy []Interval, earliest, latest time.Time) []Slot {
	buf := time.Duration(cal.BufferMinutes) * time.Minute
	type iv = Interval
	var buffered []iv
	for _, b := range busy {
		switch cal.BufferPlacement {
		case "before":
			buffered = append(buffered, iv{b.Start.Add(-buf), b.End})
		case "both":
			buffered = append(buffered, iv{b.Start.Add(-buf / 2), b.End.Add(buf / 2)})
		default:
			buffered = append(buffered, iv{b.Start, b.End.Add(buf)})
		}
	}
	dur := time.Duration(cal.AppointmentDurationMinutes) * time.Minute
	cur := earliest.In(tz)
	if cur.Minute()%15 != 0 || cur.Second() != 0 || cur.Nanosecond() != 0 {
		cur = cur.Truncate(time.Minute).Add(time.Duration(15-cur.Minute()%15) * time.Minute)
	}
	var cands []Slot
	for !cur.After(latest) {
		end := cur.Add(dur)
		ok := fitsHours(cur, end, hours, tz)
		if ok {
			for _, b := range buffered {
				if overlaps(cur, end, b.Start, b.End) {
					ok = false
					break
				}
			}
		}
		if ok {
			cands = append(cands, Slot{cur, end})
		}
		cur = cur.Add(15 * time.Minute)
	}
	sort.SliceStable(cands, func(i, j int) bool {
		di := cands[i].Start.Sub(preferred).Abs()
		dj := cands[j].Start.Sub(preferred).Abs()
		return di < dj
	})
	if len(cands) > 3 {
		cands = cands[:3]
	}
	return cands
}

// ErrSlotTaken is returned when the slot became busy.
var ErrSlotTaken = errors.New("slot no longer available")

// Result is a successful booking.
type Result struct {
	EventID  string
	StartISO string
	EndISO   string
	HTMLLink string
}

func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

// Book books a slot after a last-second free/busy re-check.
func Book(ctx context.Context, cal Calendar, slot Slot, callerName, callback, callID, tz, notes, callerEmail string, now time.Time) (Result, error) {
	busy, err := cal.FreeBusy(ctx, slot.Start, slot.End)
	if err != nil {
		return Result{}, err
	}
	if len(busy) > 0 {
		return Result{}, ErrSlotTaken
	}
	callerName, callback = clean(callerName), clean(callback)
	callerEmail, notes = clean(callerEmail), clean(notes)
	orNone := func(s string) string {
		if s == "" {
			return "(none)"
		}
		return s
	}
	desc := strings.Join([]string{
		"[via AI receptionist / UNVERIFIED]",
		"Caller: " + callerName,
		"Callback: " + callback,
		"Email: " + orNone(callerEmail),
		"Booked: " + now.UTC().Format(time.RFC3339),
		"Call ID: " + callID,
		"Notes: " + orNone(notes),
	}, "\n")
	res, err := cal.CreateEvent(ctx, EventRequest{Start: slot.Start, End: slot.End, Summary: "Appointment: " + callerName, Description: desc, TimeZone: tz, AttendeeEmail: callerEmail})
	if err != nil {
		return Result{}, err
	}
	return Result{EventID: res.ID, StartISO: slot.StartISO(), EndISO: slot.End.Format(time.RFC3339), HTMLLink: res.HTMLLink}, nil
}

// ---- Google client ----

type tokenSource interface {
	Token(ctx context.Context) (string, error)
}

// GoogleClient talks to Google Calendar v3 over HTTP.
type GoogleClient struct {
	CalendarID string
	BaseURL    string // default https://www.googleapis.com
	HTTP       *http.Client
	tokens     tokenSource
}

func (g *GoogleClient) client() *http.Client {
	if g.HTTP != nil {
		return g.HTTP
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func (g *GoogleClient) base() string {
	if g.BaseURL != "" {
		return strings.TrimRight(g.BaseURL, "/")
	}
	return "https://www.googleapis.com"
}

func (g *GoogleClient) do(ctx context.Context, method, u string, body any, out any) error {
	tok, err := g.tokens.Token(ctx)
	if err != nil {
		return fmt.Errorf("calendar auth: %w", err)
	}
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("google calendar HTTP %d", resp.StatusCode)
	}
	if out != nil {
		return json.Unmarshal(rb, out)
	}
	return nil
}

func parseRFC3339(s string) (time.Time, error) { return time.Parse(time.RFC3339, s) }

// FreeBusy queries busy intervals.
func (g *GoogleClient) FreeBusy(ctx context.Context, min, max time.Time) ([]Interval, error) {
	body := map[string]any{"timeMin": min.Format(time.RFC3339), "timeMax": max.Format(time.RFC3339), "items": []map[string]string{{"id": g.CalendarID}}}
	var resp struct {
		Calendars map[string]struct {
			Busy []struct {
				Start string `json:"start"`
				End   string `json:"end"`
			} `json:"busy"`
			Errors []any `json:"errors"`
		} `json:"calendars"`
	}
	if err := g.do(ctx, http.MethodPost, g.base()+"/calendar/v3/freeBusy", body, &resp); err != nil {
		return nil, err
	}
	c, ok := resp.Calendars[g.CalendarID]
	if !ok || len(c.Errors) > 0 {
		return nil, errors.New("free/busy unavailable for calendar")
	}
	var out []Interval
	for _, b := range c.Busy {
		s, err1 := parseRFC3339(b.Start)
		e, err2 := parseRFC3339(b.End)
		if err1 == nil && err2 == nil {
			out = append(out, Interval{s, e})
		}
	}
	return out, nil
}

// CreateEvent inserts an event.
func (g *GoogleClient) CreateEvent(ctx context.Context, ev EventRequest) (EventResult, error) {
	body := map[string]any{
		"summary": ev.Summary, "description": ev.Description,
		"start": map[string]string{"dateTime": ev.Start.Format(time.RFC3339), "timeZone": ev.TimeZone},
		"end":   map[string]string{"dateTime": ev.End.Format(time.RFC3339), "timeZone": ev.TimeZone},
	}
	send := "none"
	if ev.AttendeeEmail != "" {
		body["attendees"] = []map[string]any{{"email": ev.AttendeeEmail, "optional": true, "responseStatus": "needsAction"}}
		send = "all"
	}
	var res EventResult
	u := fmt.Sprintf("%s/calendar/v3/calendars/%s/events?sendUpdates=%s", g.base(), url.PathEscape(g.CalendarID), send)
	err := g.do(ctx, http.MethodPost, u, body, &res)
	return res, err
}

type cachedToken struct {
	mu     sync.Mutex
	token  string
	expiry time.Time
	fetch  func(ctx context.Context) (string, time.Duration, error)
}

func (c *cachedToken) Token(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && time.Now().Before(c.expiry.Add(-time.Minute)) {
		return c.token, nil
	}
	t, ttl, err := c.fetch(ctx)
	if err != nil {
		return "", err
	}
	c.token, c.expiry = t, time.Now().Add(ttl)
	return t, nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

type serviceAccount struct {
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	TokenURI    string `json:"token_uri"`
}

type oauthTokenFile struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RefreshToken string `json:"refresh_token"`
	TokenURI     string `json:"token_uri"`
}

func exchange(ctx context.Context, hc *http.Client, tokenURI string, form url.Values) (string, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := hc.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	var tr struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return "", 0, err
	}
	if resp.StatusCode >= 300 || tr.AccessToken == "" {
		return "", 0, fmt.Errorf("token endpoint HTTP %d", resp.StatusCode)
	}
	if tr.ExpiresIn == 0 {
		tr.ExpiresIn = 3600
	}
	return tr.AccessToken, time.Duration(tr.ExpiresIn) * time.Second, nil
}

// NewGoogleClient builds a client from calendar config. tokenBaseURL overrides
// the OAuth token endpoint (tests).
func NewGoogleClient(cfg config.CalendarConfig, apiBase, tokenBase string) (*GoogleClient, error) {
	hc := &http.Client{Timeout: 15 * time.Second}
	g := &GoogleClient{CalendarID: cfg.CalendarID, BaseURL: apiBase, HTTP: hc}
	switch cfg.Auth.Type {
	case "service_account":
		b, err := os.ReadFile(cfg.Auth.ServiceAccountFile)
		if err != nil {
			return nil, fmt.Errorf("read service account file: %w", err)
		}
		var sa serviceAccount
		if err := json.Unmarshal(b, &sa); err != nil {
			return nil, errors.New("invalid service account JSON")
		}
		block, _ := pem.Decode([]byte(sa.PrivateKey))
		if block == nil {
			return nil, errors.New("service account private key is not PEM")
		}
		var key *rsa.PrivateKey
		if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
			key, _ = k.(*rsa.PrivateKey)
		} else if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
			key = k
		}
		if key == nil {
			return nil, errors.New("unsupported service account key")
		}
		tokenURI := sa.TokenURI
		if tokenURI == "" {
			tokenURI = "https://oauth2.googleapis.com/token"
		}
		if tokenBase != "" {
			tokenURI = tokenBase
		}
		g.tokens = &cachedToken{fetch: func(ctx context.Context) (string, time.Duration, error) {
			now := time.Now().Unix()
			hdr := b64([]byte(`{"alg":"RS256","typ":"JWT"}`))
			claims, _ := json.Marshal(map[string]any{
				"iss": sa.ClientEmail, "scope": "https://www.googleapis.com/auth/calendar",
				"aud": tokenURI, "iat": now, "exp": now + 3600,
			})
			signing := hdr + "." + b64(claims)
			sum := sha256.Sum256([]byte(signing))
			sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
			if err != nil {
				return "", 0, err
			}
			jwt := signing + "." + b64(sig)
			return exchange(ctx, hc, tokenURI, url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {jwt}})
		}}
	case "oauth":
		b, err := os.ReadFile(cfg.Auth.OAuthTokenFile)
		if err != nil {
			return nil, fmt.Errorf("read oauth token file: %w", err)
		}
		var ot oauthTokenFile
		if err := json.Unmarshal(b, &ot); err != nil || ot.RefreshToken == "" {
			return nil, errors.New("oauth token file missing refresh_token")
		}
		tokenURI := ot.TokenURI
		if tokenURI == "" {
			tokenURI = "https://oauth2.googleapis.com/token"
		}
		if tokenBase != "" {
			tokenURI = tokenBase
		}
		g.tokens = &cachedToken{fetch: func(ctx context.Context) (string, time.Duration, error) {
			return exchange(ctx, hc, tokenURI, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {ot.RefreshToken}, "client_id": {ot.ClientID}, "client_secret": {ot.ClientSecret}})
		}}
	default:
		return nil, fmt.Errorf("unknown calendar auth type %q", cfg.Auth.Type)
	}
	return g, nil
}

// MockCalendar is an in-memory calendar for tests and demo mode.
type MockCalendar struct {
	mu     sync.Mutex
	Busy   []Interval
	Events []EventRequest
	Err    error
}

func (m *MockCalendar) FreeBusy(_ context.Context, min, max time.Time) ([]Interval, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return nil, m.Err
	}
	var out []Interval
	for _, b := range m.Busy {
		if overlaps(min, max, b.Start, b.End) {
			out = append(out, b)
		}
	}
	return out, nil
}

func (m *MockCalendar) CreateEvent(_ context.Context, ev EventRequest) (EventResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return EventResult{}, m.Err
	}
	m.Events = append(m.Events, ev)
	m.Busy = append(m.Busy, Interval{ev.Start, ev.End})
	id := fmt.Sprintf("mock-event-%d", len(m.Events))
	return EventResult{ID: id, HTMLLink: "https://calendar.example/event/" + id}, nil
}
