package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/version"
)

// exitError carries a process exit code out of a command.
type exitError struct {
	code int
	msg  string
}

func (e *exitError) Error() string { return e.msg }

func exit(code int) error {
	if code == 0 {
		return nil
	}
	return &exitError{code: code}
}

const rootLong = `aireceptionist - AI phone receptionist (Go port of kirklandsig/AIReceptionist)

Environment: see .env.example. A .env file in the working directory is loaded
if present (existing environment variables win).

App settings precedence (highest first): flags > environment > .env >
app config file (--config, or ./aireceptionist.yaml) > defaults.`

type globals struct {
	configFile string
	tui        bool
}

func newRootCmd() *cobra.Command {
	g := &globals{}
	root := &cobra.Command{
		Use:           "aireceptionist",
		Short:         "AI phone receptionist (Go port of kirklandsig/AIReceptionist)",
		Long:          rootLong,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return &exitError{code: 2, msg: cmd.Short + "\n\n" + "Run 'aireceptionist --help' for usage."}
		},
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			// version must work even if the app config file is broken.
			if cmd.Name() == "version" || cmd.Name() == "health" {
				return nil
			}
			if err := loadAppConfig(g.configFile); err != nil {
				return &exitError{code: 2, msg: err.Error()}
			}
			applyFileEnv()
			return nil
		},
	}
	root.PersistentFlags().StringVar(&g.configFile, "config", "", "app config file (default ./aireceptionist.yaml if present)")
	root.PersistentFlags().BoolVar(&g.tui, "tui", false, "show the Bubble Tea UI (needs a terminal; env AIRECEPTIONIST_TUI)")
	// --version (no -v shorthand: demo uses -v for verbose output).
	root.Version = version.Get().Version
	root.Flags().Bool("version", false, "print version, commit, build date and Go version")
	root.SetVersionTemplate(version.Get().String())
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return &exitError{code: 2, msg: err.Error()}
	})

	root.AddCommand(newServeCmd(), newDemoCmd(), newConfigCmd(), newToolsCmd(), newRetentionCmd(),
		newMessagesCmd(), newModelCheckCmd(), newBookingCmd(), newStopCmd(), newStatusCmd(), newServiceCmd(),
		newLLMCmd(), newSTTCmd(), newTTSCmd(), newVersionCmd(), newHealthCmd())
	root.InitDefaultCompletionCmd()
	return root
}

// configDirFlag registers --config-dir on a command.
func configDirFlag(fs *pflag.FlagSet) {
	fs.String("config-dir", defaultConfigDir, "business config directory (env AIRECEPTIONIST_CONFIG_DIR)")
}

func resolveConfigDir(cmd *cobra.Command) string {
	return str(cmd.Flags(), setConfigDir, defaultConfigDir)
}

func newServeCmd() *cobra.Command {
	c := &cobra.Command{
		Use:     "serve",
		Aliases: []string{"start", "dev"},
		Short:   "Run as a LiveKit agent worker (real calls)",
		Example: "  aireceptionist serve\n  aireceptionist serve --detach",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			detach, _ := cmd.Flags().GetBool("detach")
			if detach && os.Getenv(detachedEnv) == "" {
				return exit(runDetach(cmd))
			}
			return exit(runServe(resolveConfigDir(cmd)))
		},
	}
	configDirFlag(c.Flags())
	c.Flags().BoolP("detach", "d", false, "run in the background, writing a PID file and log file")
	c.Flags().String("pid-file", defaultPIDFile, "PID file for --detach, stop and status (env AIRECEPTIONIST_PID_FILE)")
	c.Flags().String("log-file", defaultLogFile, "log file for --detach (env AIRECEPTIONIST_LOG_FILE)")
	return c
}

func newDemoCmd() *cobra.Command {
	c := &cobra.Command{
		Use:     "demo",
		Short:   "Run scripted calls offline with mock providers",
		Example: "  aireceptionist demo\n  aireceptionist demo --scenario booking -v\n  aireceptionist demo --out ./runtime/demo",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			name, _ := cmd.Flags().GetString("scenario")
			out, _ := cmd.Flags().GetString("out")
			verbose, _ := cmd.Flags().GetBool("v")
			return exit(runDemo(cmd, name, out, verbose))
		},
	}
	c.Flags().String("scenario", "all", "scenario name or 'all'")
	c.Flags().String("config-dir", "", "directory with example business YAML files (default: embedded examples)")
	c.Flags().String("out", "", "output directory (default: temp dir)")
	c.Flags().BoolP("v", "v", false, "print tool results and logs")
	return c
}

func newConfigCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "config",
		Short: "Business configuration commands",
		RunE: func(cmd *cobra.Command, args []string) error {
			// Backward compatible: "aireceptionist config [FILE...]" checks files.
			return exit(runConfigCheck(cmd, args))
		},
	}
	check := &cobra.Command{
		Use:     "check [FILE...]",
		Short:   "Load and validate business YAML files",
		Example: "  aireceptionist config check configs/businesses/*.yaml",
		RunE: func(cmd *cobra.Command, args []string) error {
			return exit(runConfigCheck(cmd, args))
		},
	}
	c.AddCommand(check)
	return c
}

func newToolsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "tools",
		Short: "List the function tools for each business",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return exit(cmdTools(nil))
		},
	}
}

func businessFlags(fs *pflag.FlagSet) {
	fs.String("business", "", "business config stem")
	configDirFlag(fs)
}

func newRetentionCmd() *cobra.Command {
	run := func(cmd *cobra.Command, args []string) error {
		dry, _ := cmd.Flags().GetBool("dry-run")
		business, _ := cmd.Flags().GetString("business")
		return exit(runRetention(resolveConfigDir(cmd), business, dry))
	}
	c := &cobra.Command{
		Use:   "retention",
		Short: "Data retention commands",
		RunE:  run, // backward compatible: "retention [--dry-run]" sweeps
	}
	sweep := &cobra.Command{
		Use:     "sweep",
		Short:   "Delete stored data older than each business's retention period",
		Example: "  aireceptionist retention sweep --dry-run",
		Args:    cobra.NoArgs,
		RunE:    run,
	}
	for _, fs := range []*pflag.FlagSet{c.Flags(), sweep.Flags()} {
		fs.Bool("dry-run", false, "list files without deleting")
		businessFlags(fs)
	}
	c.AddCommand(sweep)
	return c
}

func newMessagesCmd() *cobra.Command {
	run := func(cmd *cobra.Command, args []string) error {
		business, _ := cmd.Flags().GetString("business")
		return exit(runMessages(resolveConfigDir(cmd), business))
	}
	c := &cobra.Command{
		Use:   "messages",
		Short: "Message delivery commands",
		RunE:  run, // backward compatible
	}
	lf := &cobra.Command{
		Use:     "list-failures",
		Short:   "List message deliveries that failed on every channel",
		Example: "  aireceptionist messages list-failures",
		Args:    cobra.NoArgs,
		RunE:    run,
	}
	businessFlags(c.Flags())
	businessFlags(lf.Flags())
	c.AddCommand(lf)
	return c
}

func newModelCheckCmd() *cobra.Command {
	c := &cobra.Command{
		Use:     "model-check",
		Short:   "Check configured models and notify about problems",
		Example: "  aireceptionist model-check --business example-dental",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			business, _ := cmd.Flags().GetString("business")
			if !cmd.Flags().Changed("business") {
				business, _ = lookup(setBusiness)
			}
			status, _ := cmd.Flags().GetString("status")
			return exit(runModelCheck(resolveConfigDir(cmd), business, status))
		},
	}
	businessFlags(c.Flags())
	c.Flags().String("status", "runtime/model_status.json", "status file")
	return c
}

func newBookingCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "booking",
		Short: "Google Calendar booking commands",
		RunE: func(cmd *cobra.Command, args []string) error {
			return &exitError{code: 2, msg: "usage: aireceptionist booking setup <business> [--config-dir DIR] [--secrets-dir DIR] [--no-browser]"}
		},
	}
	setup := &cobra.Command{
		Use:     "setup BUSINESS",
		Short:   "Google Calendar OAuth consent (writes secrets/BUSINESS/google-calendar-oauth.json)",
		Example: "  aireceptionist booking setup example-dental --no-browser",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			noBrowser, _ := cmd.Flags().GetBool("no-browser")
			secrets := str(cmd.Flags(), setSecretsDir, "secrets")
			return exit(runBookingSetup(args[0], resolveConfigDir(cmd), secrets, noBrowser, cmd))
		},
	}
	setup.Flags().Bool("no-browser", false, "do not try to open a browser; print the URL instead")
	configDirFlag(setup.Flags())
	setup.Flags().String("secrets-dir", "secrets", "secrets directory (env AIRECEPTIONIST_SECRETS_DIR)")
	c.AddCommand(setup)
	return c
}

// run executes the CLI and returns the exit code.
func run(args []string) int {
	loadDotenv(".env")
	root := newRootCmd()
	root.SetArgs(args)
	err := root.Execute()
	if err == nil {
		return 0
	}
	var ee *exitError
	if errors.As(err, &ee) {
		if ee.msg != "" {
			fmt.Fprintln(os.Stderr, ee.msg)
		}
		return ee.code
	}
	// Cobra usage errors: unknown command, wrong argument count, bad flag values.
	fmt.Fprintln(os.Stderr, "Error:", err)
	return 2
}

func main() {
	os.Exit(run(os.Args[1:]))
}

var _ io.Writer = os.Stdout
var _ = strings.TrimSpace
