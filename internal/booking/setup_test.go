package booking

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
)

func writeClient(t *testing.T, tokenURL string) string {
	p := filepath.Join(t.TempDir(), "client.json")
	b, _ := json.Marshal(map[string]any{"installed": map[string]string{"client_id": "cid", "client_secret": "csecret", "auth_uri": "https://accounts.example/auth", "token_uri": tokenURL}})
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestOAuthSetupLoopbackFlow(t *testing.T) {
	var gotForm url.Values
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotForm = r.Form
		_, _ = w.Write([]byte(`{"access_token":"at","refresh_token":"rt-1","expires_in":3599,"token_type":"Bearer"}`))
	}))
	defer tokenSrv.Close()
	client, err := LoadOAuthClient(writeClient(t, tokenSrv.URL))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "google-calendar-oauth.json")

	authCh := make(chan string, 1)
	var authURL string
	done := make(chan struct{})
	go func() {
		defer close(done)
		u, _ := url.Parse(<-authCh)
		q := u.Query()
		resp, err := http.Get(q.Get("redirect_uri") + "?state=" + url.QueryEscape(q.Get("state")) + "&code=auth-code-1")
		if err == nil {
			resp.Body.Close()
		}
	}()
	_, err = RunOAuthSetup(context.Background(), SetupOptions{Client: client, TokenOut: out, Timeout: 10 * time.Second,
		OnURL: func(u string) { authURL = u; authCh <- u }})
	<-done
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(authURL)
	q := u.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("access_type") != "offline" || !strings.Contains(q.Get("scope"), "calendar.freebusy") {
		t.Errorf("auth url params: %v", q)
	}
	if gotForm.Get("code") != "auth-code-1" || gotForm.Get("grant_type") != "authorization_code" {
		t.Errorf("token form: %v", gotForm)
	}
	sum := sha256.Sum256([]byte(gotForm.Get("code_verifier")))
	if base64.RawURLEncoding.EncodeToString(sum[:]) != q.Get("code_challenge") {
		t.Error("PKCE verifier does not match challenge")
	}
	st, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("token mode %o", st.Mode().Perm())
	}
	// the written token must be usable by the calendar client
	var tok map[string]any
	b, _ := os.ReadFile(out)
	_ = json.Unmarshal(b, &tok)
	if tok["refresh_token"] != "rt-1" {
		t.Errorf("token file %v", tok)
	}
	if _, err := NewGoogleClient(config.CalendarConfig{CalendarID: "primary", Auth: config.CalendarAuth{Type: "oauth", OAuthTokenFile: out}}, "", ""); err != nil {
		t.Errorf("client from setup token: %v", err)
	}
}

func TestOAuthSetupStateMismatch(t *testing.T) {
	client, err := LoadOAuthClient(writeClient(t, "http://127.0.0.1:1/token"))
	if err != nil {
		t.Fatal(err)
	}
	authCh := make(chan string, 2)
	go func() {
		u, _ := url.Parse(<-authCh)
		resp, err := http.Get(u.Query().Get("redirect_uri") + "?state=wrong&code=x")
		if err == nil {
			resp.Body.Close()
		}
	}()
	_, err = RunOAuthSetup(context.Background(), SetupOptions{Client: client, TokenOut: filepath.Join(t.TempDir(), "t.json"), Timeout: 10 * time.Second,
		OnURL: func(u string) { authCh <- u }})
	if err == nil || !strings.Contains(err.Error(), "state") {
		t.Fatalf("expected state mismatch, got %v", err)
	}
}

func TestOAuthSetupNoRefreshToken(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"at","expires_in":3599}`))
	}))
	defer tokenSrv.Close()
	client, _ := LoadOAuthClient(writeClient(t, tokenSrv.URL))
	authCh := make(chan string, 2)
	go func() {
		u, _ := url.Parse(<-authCh)
		q := u.Query()
		resp, err := http.Get(q.Get("redirect_uri") + "?state=" + url.QueryEscape(q.Get("state")) + "&code=c")
		if err == nil {
			resp.Body.Close()
		}
	}()
	_, err := RunOAuthSetup(context.Background(), SetupOptions{Client: client, TokenOut: filepath.Join(t.TempDir(), "t.json"), Timeout: 10 * time.Second,
		OnURL: func(u string) { authCh <- u }})
	if err == nil || !strings.Contains(err.Error(), "refresh token") {
		t.Fatalf("expected missing refresh token error, got %v", err)
	}
}
