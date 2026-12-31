package booking

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
)

func TestGoogleClientOAuthAndServiceAccount(t *testing.T) {
	var tokenCalls atomic.Int32
	var grants []string
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		tokenCalls.Add(1)
		_ = r.ParseForm()
		grants = append(grants, r.Form.Get("grant_type"))
		if r.Form.Get("grant_type") == "urn:ietf:params:oauth:grant-type:jwt-bearer" && strings.Count(r.Form.Get("assertion"), ".") != 2 {
			t.Errorf("bad jwt assertion")
		}
		_, _ = w.Write([]byte(`{"access_token":"at-123","expires_in":3600}`))
	})
	mux.HandleFunc("/calendar/v3/freeBusy", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer at-123" {
			t.Errorf("auth header %q", r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"calendars":{"primary":{"busy":[{"start":"2026-12-31T15:00:00Z","end":"2026-12-31T15:30:00Z"}]}}}`))
	})
	mux.HandleFunc("/calendar/v3/calendars/primary/events", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["summary"] == nil {
			t.Errorf("missing summary")
		}
		_, _ = w.Write([]byte(`{"id":"ev1","htmlLink":"https://calendar.example/ev1"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	dir := t.TempDir()
	oauthFile := filepath.Join(dir, "oauth.json")
	_ = os.WriteFile(oauthFile, []byte(`{"client_id":"cid","client_secret":"cs","refresh_token":"rt"}`), 0o600)
	g, err := NewGoogleClient(config.CalendarConfig{CalendarID: "primary", Auth: config.CalendarAuth{Type: "oauth", OAuthTokenFile: oauthFile}}, srv.URL, srv.URL+"/token")
	if err != nil {
		t.Fatal(err)
	}
	busy, err := g.FreeBusy(context.Background(), time.Now(), time.Now().Add(time.Hour))
	if err != nil || len(busy) != 1 {
		t.Fatalf("freebusy: %v %v", busy, err)
	}
	res, err := g.CreateEvent(context.Background(), EventRequest{Summary: "Appt", Start: time.Now(), End: time.Now().Add(30 * time.Minute), TimeZone: "UTC"})
	if err != nil || res.ID != "ev1" {
		t.Fatalf("create: %+v %v", res, err)
	}
	if tokenCalls.Load() != 1 {
		t.Errorf("token should be cached, calls=%d", tokenCalls.Load())
	}

	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: mustPKCS8(t, key)})
	saFile := filepath.Join(dir, "sa.json")
	sa, _ := json.Marshal(map[string]string{"client_email": "svc@example.com", "private_key": string(pemBytes)})
	_ = os.WriteFile(saFile, sa, 0o600)
	g2, err := NewGoogleClient(config.CalendarConfig{CalendarID: "primary", Auth: config.CalendarAuth{Type: "service_account", ServiceAccountFile: saFile}}, srv.URL, srv.URL+"/token")
	if err != nil {
		t.Fatal(err)
	}
	if busy, err := g2.FreeBusy(context.Background(), time.Now(), time.Now().Add(time.Hour)); err != nil || len(busy) != 1 {
		t.Fatalf("service account freebusy: %v %v", busy, err)
	}
	if len(grants) != 2 || grants[0] != "refresh_token" || grants[1] != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
		t.Errorf("grants %v", grants)
	}
}

func mustPKCS8(t *testing.T, k *rsa.PrivateKey) []byte {
	b, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
