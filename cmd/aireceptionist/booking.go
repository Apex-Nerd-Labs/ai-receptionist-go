package main

import (
	"context"
	"fmt"
	"github.com/spf13/cobra"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/booking"
)

var businessSlug = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func openBrowser(u string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	_ = cmd.Start()
}

// runBookingSetup implements: booking setup <business> (upstream python -m receptionist.booking setup).
func runBookingSetup(business, dir, secrets string, noBrowser bool, cmd *cobra.Command) int {
	if !businessSlug.MatchString(business) {
		fmt.Fprintf(os.Stderr, "invalid business slug %q: must match %s\n", business, businessSlug.String())
		return 2
	}
	configPath := filepath.Join(dir, business+".yaml")
	if _, err := os.Stat(configPath); err != nil {
		var names []string
		paths, _ := filepath.Glob(filepath.Join(dir, "*.yaml"))
		for _, p := range paths {
			names = append(names, strings.TrimSuffix(filepath.Base(p), ".yaml"))
		}
		sort.Strings(names)
		fmt.Fprintf(os.Stderr, "business config not found: %s. Available businesses: %v\n", configPath, names)
		return 2
	}
	sdir := filepath.Join(secrets, business)
	if err := os.MkdirAll(sdir, 0o700); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	clientFile := filepath.Join(sdir, "google-calendar-oauth-client.json")
	tokenFile := filepath.Join(sdir, "google-calendar-oauth.json")
	client, err := booking.LoadOAuthClient(clientFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "OAuth client JSON not found or invalid at %s (%v).\n\n"+
			"Before running setup:\n"+
			"  1. Go to https://console.cloud.google.com/apis/credentials\n"+
			"  2. Create an OAuth 2.0 Client ID (application type: Desktop app)\n"+
			"  3. Download the JSON\n"+
			"  4. Save it as %s\n\n"+
			"Then re-run: aireceptionist booking setup %s\n", clientFile, err, clientFile, business)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	fmt.Printf("Starting OAuth flow for %s...\nSign in with the Google account whose calendar should be used for booking.\n\n", business)
	path, err := booking.RunOAuthSetup(ctx, booking.SetupOptions{Client: client, TokenOut: tokenFile, OnURL: func(u string) {
		fmt.Printf("Open this URL to authorize:\n\n%s\n\nWaiting for the browser redirect...\n", u)
		if !noBrowser {
			openBrowser(u)
		}
	}})
	if err != nil {
		fmt.Fprintln(os.Stderr, "setup failed:", err)
		return 1
	}
	fmt.Printf("[OK] OAuth token saved to %s (permissions: 0600)\n", path)
	fmt.Printf("[OK] Set auth.type: \"oauth\" and auth.oauth_token_file: \"./%s\" in\n     %s\n", path, configPath)
	return 0
}
