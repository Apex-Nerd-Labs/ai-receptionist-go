package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

// App settings come from (highest first):
//
//  1. command-line flags
//  2. environment variables
//  3. a .env file in the working directory (only sets variables that are not
//     already in the environment, so it ranks just below the real environment)
//  4. the optional app config file (--config PATH, or ./aireceptionist.yaml)
//  5. built-in defaults
//
// Business YAML files are not app settings: they keep their own loader
// (internal/config) and selection rules (selectConfig).
type setting struct {
	key  string // viper key and config-file key
	env  string // environment variable
	flag string // flag that overrides it ("" if none)
}

var (
	setConfigDir  = setting{"config_dir", "AIRECEPTIONIST_CONFIG_DIR", "config-dir"}
	setSecretsDir = setting{"secrets_dir", "AIRECEPTIONIST_SECRETS_DIR", "secrets-dir"}
	setTUI        = setting{"tui", "AIRECEPTIONIST_TUI", "tui"}
	setPIDFile    = setting{"pid_file", "AIRECEPTIONIST_PID_FILE", "pid-file"}
	setLogFile    = setting{"log_file", "AIRECEPTIONIST_LOG_FILE", "log-file"}
	setBusiness   = setting{"receptionist_config", "RECEPTIONIST_CONFIG", ""}
	setLKURL      = setting{"livekit_url", "LIVEKIT_URL", ""}
	setLKKey      = setting{"livekit_api_key", "LIVEKIT_API_KEY", ""}
	setLKSecret   = setting{"livekit_api_secret", "LIVEKIT_API_SECRET", ""}
	setAgentName  = setting{"agent_name", "RECEPTIONIST_AGENT_NAME", ""}
)

var allSettings = []setting{setConfigDir, setSecretsDir, setTUI, setPIDFile, setLogFile, setBusiness, setLKURL, setLKKey, setLKSecret, setAgentName}

const (
	defaultPIDFile       = "runtime/aireceptionist.pid"
	defaultLogFile       = "runtime/aireceptionist.log"
	defaultAppConfigFile = "aireceptionist.yaml"
)

// app holds the loaded app settings for one invocation.
type app struct {
	v          *viper.Viper
	configFile string // file actually loaded, "" if none
}

var current = &app{v: viper.New()}

// loadDotenv loads KEY=VALUE lines from .env without overriding the environment.
func loadDotenv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(strings.TrimPrefix(k, "export "))
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		if _, exists := os.LookupEnv(k); !exists {
			os.Setenv(k, v)
		}
	}
}

// loadAppConfig reads the optional app config file. explicit is the --config value.
func loadAppConfig(explicit string) error {
	current = &app{v: viper.New()}
	path := explicit
	if path == "" {
		if _, err := os.Stat(defaultAppConfigFile); err == nil {
			path = defaultAppConfigFile
		}
	}
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("app config file: %w", err)
	}
	defer f.Close()
	current.v.SetConfigType(strings.TrimPrefix(filepath.Ext(path), "."))
	if err := current.v.ReadConfig(f); err != nil {
		// Do not echo parser output verbatim beyond the error; it may quote values.
		return fmt.Errorf("app config file %s: invalid %s", path, current.v.ConfigFileUsed()+filepath.Ext(path))
	}
	current.configFile = path
	return nil
}

// lookup returns the value from env (including .env) or the config file.
func lookup(s setting) (string, bool) {
	if v, ok := os.LookupEnv(s.env); ok {
		return v, true
	}
	if current.v.IsSet(s.key) {
		return current.v.GetString(s.key), true
	}
	return "", false
}

// str resolves a string setting: changed flag > env/.env > file > def.
func str(flags *pflag.FlagSet, s setting, def string) string {
	if s.flag != "" && flags != nil {
		if f := flags.Lookup(s.flag); f != nil && f.Changed {
			return f.Value.String()
		}
	}
	if v, ok := lookup(s); ok {
		return v
	}
	return def
}

func parseBool(v string) bool {
	b, err := strconv.ParseBool(strings.TrimSpace(v))
	if err == nil {
		return b
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "yes", "on":
		return true
	}
	return false
}

// boolean resolves a bool setting with the same precedence.
func boolean(flags *pflag.FlagSet, s setting, def bool) bool {
	if s.flag != "" && flags != nil {
		if f := flags.Lookup(s.flag); f != nil && f.Changed {
			return f.Value.String() == "true"
		}
	}
	if v, ok := lookup(s); ok {
		return parseBool(v)
	}
	return def
}

// envOr returns the environment value (including .env) if the variable is set,
// even when empty, matching os.LookupEnv semantics.
func envSet(name string) (string, bool) { return os.LookupEnv(name) }

var errNoConfig = errors.New("no config")

func absPath(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return a
}

var _ = time.Second

// settingValue returns env/.env, then the config file, then "".
func settingValue(s setting) string {
	v, _ := lookup(s)
	return v
}

// applyFileEnv copies config-file values of environment-named settings into the
// environment when the variable is unset, so code that reads the environment
// (business selection, ${VAR} expansion in business YAML) sees them. Real
// environment variables and .env values are never overridden.
func applyFileEnv() {
	for _, s := range allSettings {
		if _, ok := os.LookupEnv(s.env); ok {
			continue
		}
		if current.v.IsSet(s.key) {
			os.Setenv(s.env, current.v.GetString(s.key))
		}
	}
}
