//go:build !unix

package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

const detachedEnv = "AIRECEPTIONIST_DETACHED_CHILD"

func runDetach(cmd *cobra.Command) int {
	fmt.Fprintln(os.Stderr, "serve --detach is only supported on Unix systems")
	return 2
}

func claimDetachedPID() (string, error) { return "", nil }
func removeOwnPIDFile(path string)      {}

func unsupported() int {
	fmt.Fprintln(os.Stderr, "this command is only supported on Unix systems")
	return 2
}

func newStopCmd() *cobra.Command {
	return &cobra.Command{Use: "stop", Short: "Stop a background server (Unix only)", RunE: func(cmd *cobra.Command, args []string) error { return exit(unsupported()) }}
}

func newStatusCmd() *cobra.Command {
	return &cobra.Command{Use: "status", Short: "Show background server status (Unix only)", RunE: func(cmd *cobra.Command, args []string) error { return exit(unsupported()) }}
}
