package booking

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// OAuthScopes are the least-privilege calendar scopes used by upstream setup.
var OAuthScopes = []string{
	"https://www.googleapis.com/auth/calendar.events",
	"https://www.googleapis.com/auth/calendar.freebusy",
}

// OAuthClient is the "installed" (Desktop app) OAuth client downloaded from Google Cloud.
type OAuthClient struct {
	ClientID     string
	ClientSecret string
	AuthURI      string
	TokenURI     string
}

// LoadOAuthClient reads a Google OAuth client JSON ({"installed": {...}} or {"web": {...}}).
func LoadOAuthClient(path string) (*OAuthClient, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw map[string]struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		AuthURI      string `json:"auth_uri"`
		TokenURI     string `json:"token_uri"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, errors.New("invalid OAuth client JSON")
	}
	c, ok := raw["installed"]
	if !ok {
		c, ok = raw["web"]
	}
	if !ok || c.ClientID == "" {
		return nil, errors.New("OAuth client JSON has no installed/web client_id")
	}
	out := &OAuthClient{ClientID: c.ClientID, ClientSecret: c.ClientSecret, AuthURI: c.AuthURI, TokenURI: c.TokenURI}
	if out.AuthURI == "" {
		out.AuthURI = "https://accounts.google.com/o/oauth2/auth"
	}
	if out.TokenURI == "" {
		out.TokenURI = "https://oauth2.googleapis.com/token"
	}
	return out, nil
}

// SetupOptions configure the loopback OAuth consent flow.
type SetupOptions struct {
	Client   *OAuthClient
	TokenOut string
	// OnURL receives the consent URL to show the user (print it, open a browser).
	OnURL func(authURL string)
	// Timeout for the user to complete consent (default 5 minutes).
	Timeout time.Duration
	HTTP    *http.Client
}

func randB64(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// RunOAuthSetup performs the installed-app OAuth flow with a loopback redirect
// and PKCE, then writes the authorized-user token file (0600) that
// calendar.auth.oauth_token_file points to. It returns the path written.
func RunOAuthSetup(ctx context.Context, o SetupOptions) (string, error) {
	if o.Client == nil {
		return "", errors.New("no OAuth client")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer ln.Close()
	redirect := fmt.Sprintf("http://localhost:%d/", ln.Addr().(*net.TCPAddr).Port)

	verifier := randB64(48)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	state := randB64(24)

	q := url.Values{
		"client_id":             {o.Client.ClientID},
		"redirect_uri":          {redirect},
		"response_type":         {"code"},
		"scope":                 {strings.Join(OAuthScopes, " ")},
		"access_type":           {"offline"},
		"prompt":                {"consent"},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}
	if o.OnURL != nil {
		o.OnURL(o.Client.AuthURI + "?" + q.Encode())
	}

	type result struct {
		code string
		err  error
	}
	res := make(chan result, 1)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		qs := r.URL.Query()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		switch {
		case qs.Get("state") != state:
			http.Error(w, "State mismatch. Re-run setup.", http.StatusBadRequest)
			res <- result{err: errors.New("oauth state mismatch")}
		case qs.Get("error") != "":
			fmt.Fprintf(w, "Authorization failed: %s. You can close this window.", qs.Get("error"))
			res <- result{err: fmt.Errorf("authorization failed: %s", qs.Get("error"))}
		case qs.Get("code") == "":
			http.Error(w, "Missing code.", http.StatusBadRequest)
		default:
			fmt.Fprint(w, "Authorization complete. You can close this window and return to the terminal.")
			res <- result{code: qs.Get("code")}
		}
	})}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	timeout := o.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	var code string
	select {
	case r := <-res:
		if r.err != nil {
			return "", r.err
		}
		code = r.code
	case <-time.After(timeout):
		return "", errors.New("timed out waiting for Google authorization")
	case <-ctx.Done():
		return "", ctx.Err()
	}

	hc := o.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {o.Client.ClientID},
		"client_secret": {o.Client.ClientSecret},
		"redirect_uri":  {redirect},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.Client.TokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var tr struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		TokenType    string `json:"token_type"`
		Scope        string `json:"scope"`
		Error        string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return "", fmt.Errorf("token endpoint HTTP %d: invalid response", resp.StatusCode)
	}
	if resp.StatusCode >= 300 || tr.Error != "" {
		return "", fmt.Errorf("token endpoint HTTP %d: %s", resp.StatusCode, tr.Error)
	}
	if tr.RefreshToken == "" {
		return "", errors.New("Google did not return a refresh token; remove the app's access at https://myaccount.google.com/permissions and retry")
	}
	// Same shape google-auth writes (authorized user), readable by upstream and by this port.
	out := map[string]any{
		"client_id":     o.Client.ClientID,
		"client_secret": o.Client.ClientSecret,
		"refresh_token": tr.RefreshToken,
		"token_uri":     o.Client.TokenURI,
		"scopes":        OAuthScopes,
		"type":          "authorized_user",
	}
	if tr.AccessToken != "" {
		out["token"] = tr.AccessToken
		out["expiry"] = time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second).UTC().Format(time.RFC3339)
	}
	b, _ := json.MarshalIndent(out, "", "  ")
	tmp := o.TokenOut + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, o.TokenOut); err != nil {
		return "", err
	}
	return o.TokenOut, os.Chmod(o.TokenOut, 0o600)
}
