package main

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/health"
)

func newHealthCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "health",
		Short: "Check that a running worker is registered with LiveKit (for container healthchecks)",
		Long: "Check the heartbeat file that serve refreshes while it is registered with LiveKit.\n" +
			"Exits 0 when the file was updated recently, 1 otherwise. Used by the Docker HEALTHCHECK.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, _ := cmd.Flags().GetString("health-file")
			if !cmd.Flags().Changed("health-file") {
				path = health.File()
			}
			maxAge, _ := cmd.Flags().GetDuration("max-age")
			if err := health.Check(path, maxAge, time.Now()); err != nil {
				return &exitError{code: 1, msg: err.Error()}
			}
			fmt.Fprintln(cmd.OutOrStdout(), "healthy: worker registered with LiveKit")
			return nil
		},
	}
	c.Flags().String("health-file", health.DefaultFile, "heartbeat file (env AIRECEPTIONIST_HEALTH_FILE)")
	c.Flags().Duration("max-age", health.DefaultMaxAge, "maximum heartbeat age")
	return c
}
