# aireceptionist (Go)

Go port of [kirklandsig/AIReceptionist](https://github.com/kirklandsig/AIReceptionist) 0.3.0 (upstream commit `af66c9f`). It is an AI phone receptionist: a LiveKit agent worker that talks to callers through the OpenAI Realtime API (speech-to-speech).

Licensed under AGPL-3.0, same as upstream. See `LICENSE` and `NOTICE`.

## What it does

FAQ answers, call transfers, message taking (file, webhook, email), consolidated call-end emails with an AI summary and transcript, structured intakes by voice or keypad, Google Calendar booking, a DTMF menu, consent-gated info packets, recording (local or S3 through LiveKit Egress) with a consent preamble, JSON/Markdown transcripts, retention sweeps, multi-language prompts, a daily model check, multi-business config selection, after-hours handling, idle safety nets, intake-only mode and `end_call`. See `PARITY.md`.

## Requirements

- Go 1.27 (go.mod requires 1.27.3).
- For real calls (`serve`): cgo plus libopus, libopusfile and libsoxr development packages (`sudo apt install gcc libopus-dev libopusfile-dev libsoxr-dev`). The offline commands and `demo` also build with `CGO_ENABLED=0`.

## Try it offline (mock/demo mode)

No keys, no network, no calls:

```bash
go build -o bin/aireceptionist ./cmd/aireceptionist
./bin/aireceptionist demo                 # all scenarios
./bin/aireceptionist demo --scenario booking -v
./bin/aireceptionist demo --out ./runtime/demo
./bin/aireceptionist demo --tui           # Bubble Tea progress view (terminal only)
```

Scenarios: `message`, `faq-transfer`, `dtmf-menu`, `intake-keypad-packet`, `booking`. Each runs a scripted call through the real session engine with a mock model, mock phone transport, in-memory email and a mock calendar. It writes messages, intakes, transcripts and sent emails under the output directory (a temp dir by default) and exits non-zero if a check fails.

By default every command prints plain lines, with light color only when stdout is a terminal and `NO_COLOR` is not set. The Bubble Tea UI is opt-in with the global `--tui` flag (or `tui: true` in the app config file, or `AIRECEPTIONIST_TUI=true`). If `--tui` is set but stdout is not a terminal, a warning is printed to stderr and plain output is used. Exit codes are the same in every mode.

The CLI uses Cobra, so every command has `--help`, and `aireceptionist completion bash|zsh|fish|powershell` prints a shell completion script. Running `aireceptionist` with no command exits 2, as before.

Other offline commands:

```bash
./bin/aireceptionist config check configs/businesses/*.yaml
./bin/aireceptionist tools
./bin/aireceptionist retention sweep --dry-run
./bin/aireceptionist messages list-failures
```

## Run for real

1. Copy `.env.example` to `.env` and fill in the values (or export them). A `.env` in the working directory is loaded; existing environment variables win.
2. Put business YAML files in `configs/businesses/`. Upstream YAML files load unchanged. The config is picked from job metadata `config`, then `RECEPTIONIST_CONFIG`, then the first YAML alphabetically.
3. Point a LiveKit SIP dispatch rule at the agent name (`RECEPTIONIST_AGENT_NAME`, default `receptionist`).
4. Start the worker:

```bash
go build -o bin/aireceptionist ./cmd/aireceptionist
./bin/aireceptionist serve

### Background mode

```bash
./bin/aireceptionist serve --detach     # or -d: returns once the background server has started
./bin/aireceptionist status             # running or not, PID, uptime, log path (exit 1 if not running)
./bin/aireceptionist stop               # SIGTERM, waits up to --timeout (default 30s) for calls to drain
./bin/aireceptionist stop --force       # SIGKILL if it is still running after the timeout
```

`--detach` starts the server in a new session with stdin from `/dev/null` and stdout and stderr appended to the log file, writes a PID file, prints the PID and log path, and returns. Defaults are `runtime/aireceptionist.pid` and `runtime/aireceptionist.log`; change them with `--pid-file`/`--log-file`, `AIRECEPTIONIST_PID_FILE`/`AIRECEPTIONIST_LOG_FILE`, or `pid_file`/`log_file` in the app config file. Paths are resolved to absolute paths before the background process starts. Starting refuses if a live process is recorded in the PID file. The PID file also stores the process start time, so a reused PID is treated as stale. The background server removes its PID file when it exits cleanly; `stop` and `serve --detach` remove stale PID files. `stop` sends SIGTERM, which triggers the same graceful shutdown and job drain (up to 30 s) as Ctrl+C. Background mode is Unix only (macOS and Linux).

### App settings

App settings (not business YAML files) are resolved in this order, highest first:

1. command-line flags
2. environment variables
3. a `.env` file in the working directory, which only sets variables that are not already in the environment
4. the app config file given with `--config`, or `./aireceptionist.yaml` if it exists
5. built-in defaults

| Setting | Flag | Environment variable | Config file key | Default |
|---|---|---|---|---|
| Business config directory | `--config-dir` | `AIRECEPTIONIST_CONFIG_DIR` | `config_dir` | `configs/businesses` |
| Secrets directory (`booking setup`) | `--secrets-dir` | `AIRECEPTIONIST_SECRETS_DIR` | `secrets_dir` | `secrets` |
| Bubble Tea UI | `--tui` | `AIRECEPTIONIST_TUI` | `tui` | `false` |
| PID file | `--pid-file` | `AIRECEPTIONIST_PID_FILE` | `pid_file` | `runtime/aireceptionist.pid` |
| Log file | `--log-file` | `AIRECEPTIONIST_LOG_FILE` | `log_file` | `runtime/aireceptionist.log` |
| Business selection | | `RECEPTIONIST_CONFIG` | `receptionist_config` | first YAML alphabetically |
| LiveKit connection | | `LIVEKIT_URL`, `LIVEKIT_API_KEY`, `LIVEKIT_API_SECRET` | `livekit_url`, `livekit_api_key`, `livekit_api_secret` | |
| Agent name | | `RECEPTIONIST_AGENT_NAME` | `agent_name` | `receptionist` |

Business YAML files keep their own loader, `${VAR}` expansion and validation. Business selection is unchanged: job metadata `config`, then `RECEPTIONIST_CONFIG`, then the first YAML alphabetically. A `receptionist_config` in the app config file only applies when `RECEPTIONIST_CONFIG` is not set in the environment or `.env`. Do not put secrets in a committed app config file; no command prints setting values.
```

Daily model check (schedule with cron or a timer):

```bash
./bin/aireceptionist model-check [--business NAME]
```

Google Calendar: service-account JSON and stored OAuth refresh-token files are supported. To create an OAuth token, save a Desktop-app OAuth client JSON as `secrets/<business>/google-calendar-oauth-client.json` and run `./bin/aireceptionist booking setup <business>` (add `--no-browser` to only print the URL). It writes `secrets/<business>/google-calendar-oauth.json` with mode 0600.

## LiveKit integration test (optional)

Needs a local dev server (release binary from github.com/livekit/livekit):

```bash
livekit-server --dev --bind 127.0.0.1 &
LIVEKIT_INTEGRATION=1 go test -tags integration ./internal/livekit -run Integration -v
```

It uses only the server's built-in dev credentials and checks registration, explicit dispatch, room join, audio both ways, DTMF, caller disconnect and hangup/room deletion.

## Development

```bash
gofmt -l .
go vet ./...
go build ./...
go test -race ./...
```

Layout: `cmd/aireceptionist` (CLI), `internal/session` (call engine), `internal/realtime` (OpenAI Realtime), `internal/livekit` (worker, room audio, SIP, egress), `internal/config`, `internal/messaging`, `internal/email`, `internal/booking`, and supporting packages. `original/` holds a read-only copy of upstream and is not committed.
