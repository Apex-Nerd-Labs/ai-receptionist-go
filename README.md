# aireceptionist (Go)

Go port of [kirklandsig/AIReceptionist](https://github.com/kirklandsig/AIReceptionist) 0.3.0 (upstream commit `af66c9f`). It is an AI phone receptionist: a LiveKit agent worker that talks to callers through the OpenAI Realtime API (speech-to-speech).

Licensed under AGPL-3.0, same as upstream. See `LICENSE` and `NOTICE`.

## What it does

FAQ answers, call transfers, message taking (file, webhook, email), consolidated call-end emails with an AI summary and transcript, structured intakes by voice or keypad, Google Calendar booking, a DTMF menu, consent-gated info packets, recording (local or S3 through LiveKit Egress) with a consent preamble, JSON/Markdown transcripts, retention sweeps, multi-language prompts, a daily model check, multi-business config selection, after-hours handling, idle safety nets, intake-only mode and `end_call`. See `PARITY.md`.

## Documentation

See the [documentation index](docs/README.md) for the adapted upstream guides:

- **Setup:** [Telephony Setup](docs/telephony-setup.md), [RingCentral + Twilio Setup](docs/ringcentral-setup.md), [Multi-Business Setup](docs/multi-business-setup.md), [Google Calendar Setup](docs/google-calendar-setup.md), [Intake Setup](docs/intakes-setup.md)
- **Reference:** [Configuration Reference](docs/configuration-reference.md), [Function Tools Reference](docs/function-tools-reference.md), [Architecture](docs/architecture.md)
- **Operations and development:** [Deployment Guide](docs/deployment-guide.md), [Troubleshooting](docs/troubleshooting.md), [Development Guide](docs/development-guide.md)

## Requirements

- Go 1.27 (go.mod requires 1.27.3).
- For real calls (`serve`): cgo plus libopus, libopusfile and libsoxr development packages (`sudo apt install gcc libopus-dev libopusfile-dev libsoxr-dev`). The offline commands and `demo` also build with `CGO_ENABLED=0`.

## Install

Releases are built by GitHub Actions when a version tag such as `v0.1.0` is pushed. Each release has tar.gz archives for Linux and macOS (amd64 and arm64), .deb and .rpm packages for Linux, a `checksums.txt` file with SHA256 sums, and a multi-arch container image.

The repository is private, so downloads, `go install` and image pulls need GitHub authentication until it is made public.

Released binaries are built with cgo, so `serve` works. They link the Opus and SoXR libraries dynamically:

| Platform | Runtime libraries for real calls |
|---|---|
| Debian/Ubuntu | `sudo apt install libopus0 libopusfile0 libsoxr0` (the .deb installs them automatically) |
| Fedora/RHEL | `sudo dnf install opus opusfile soxr` (the .rpm installs them automatically) |
| macOS | `brew install opus opusfile libsoxr` |

`demo` and the other offline commands do not use these libraries.

### Release download

```bash
gh release download v0.1.0 --repo Apex-Nerd-Labs/ai-receptionist-go --pattern '*darwin_arm64.tar.gz' --pattern checksums.txt
shasum -a 256 -c checksums.txt --ignore-missing   # Linux: sha256sum -c checksums.txt --ignore-missing
tar -xzf ai-receptionist-go_0.1.0_darwin_arm64.tar.gz
./aireceptionist version
```

Archive names are `ai-receptionist-go_<version>_<os>_<arch>.tar.gz`, for example `ai-receptionist-go_0.1.0_linux_amd64.tar.gz`. Each archive also contains `LICENSE`, `NOTICE`, `README.md`, `.env.example` and the example business configs.

### go install

```bash
export GOPRIVATE=github.com/apex-nerd-labs/*
go install github.com/apex-nerd-labs/ai-receptionist-go/cmd/aireceptionist@v0.1.0
aireceptionist version
```

This needs the cgo toolchain and development libraries from [Requirements](#requirements). `go install` does not set the version through ldflags; the binary reports the module version from its build info instead. With `CGO_ENABLED=0` the installed binary supports `demo` and offline commands only.

### Debian and RPM packages

```bash
gh release download v0.1.0 --repo Apex-Nerd-Labs/ai-receptionist-go --pattern '*.deb' --pattern '*.rpm'
sudo apt install ./ai-receptionist-go_0.1.0_amd64.deb     # or _arm64.deb
sudo dnf install ./ai-receptionist-go-0.1.0-1.x86_64.rpm  # or .aarch64.rpm
aireceptionist version
```

The packages install `/usr/bin/aireceptionist` and example configs under `/usr/share/doc/ai-receptionist-go/examples/`.

### Docker

```bash
docker login ghcr.io    # while the repository or package is private; use a token with read:packages
docker run --rm ghcr.io/apex-nerd-labs/ai-receptionist-go:0.1.0 version
docker run --rm -v "$PWD:/app" ghcr.io/apex-nerd-labs/ai-receptionist-go:0.1.0 serve
```

Tags: the version (`0.1.0`), major.minor (`0.1`), and `latest` for stable releases only. The image runs as UID/GID 10001 in `/app` and its default command is `serve`. Mount your working directory at `/app` so `.env`, `aireceptionist.yaml`, `configs/businesses/`, `secrets/` and the runtime data directories are on the host; make sure UID 10001 can write the data directories. No secrets are baked into the image.

To build the image locally (the same `Dockerfile` the release uses):

```bash
docker build --build-arg VERSION=dev -t ai-receptionist-go .
docker run --rm ai-receptionist-go demo
```

Docker Compose deployment, including updates, backups and the healthcheck, is described in [docs/docker-deployment.md](docs/docker-deployment.md).

### Version

```bash
aireceptionist version     # or: aireceptionist --version
```

Prints the version, commit, build date, Go version, platform, and whether LiveKit audio (cgo) is available.

## Try it offline (mock/demo mode)

No keys, no network, no calls:

```bash
go build -o bin/aireceptionist ./cmd/aireceptionist
./bin/aireceptionist demo                 # all scenarios
./bin/aireceptionist demo --scenario booking -v
./bin/aireceptionist demo --out ./runtime/demo
./bin/aireceptionist demo --tui           # Bubble Tea progress view (terminal only)
```

`demo` works from any directory because the two example business configurations in `configs/businesses/` are embedded in the binary. To use files from disk instead, run `aireceptionist demo --config-dir /path/to/configs`, where the directory contains `example-dental.yaml` and `example-workers-comp.yaml`. Both sources go through the same configuration loader and validation.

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
2. Put business YAML files in `configs/businesses/` (see the [Configuration Reference](docs/configuration-reference.md)). Upstream YAML files load unchanged. The config is picked from job metadata `config`, then `RECEPTIONIST_CONFIG`, then the first YAML alphabetically.
3. Point a LiveKit SIP dispatch rule at the agent name (`RECEPTIONIST_AGENT_NAME`, default `receptionist`); see [Deployment Guide](docs/deployment-guide.md#connecting-sip-trunk-to-livekit).
4. Start the worker:

```bash
go build -o bin/aireceptionist ./cmd/aireceptionist
./bin/aireceptionist serve
```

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

### Service install (optional)

To start the server automatically and restart it after a failure, install an optional service. Use only one of this and `serve --detach` at a time.

```bash
./bin/aireceptionist service install --dry-run   # show the file and target path; writes nothing
./bin/aireceptionist service install             # write the file and print the command to load it
./bin/aireceptionist service install --now       # write the file, then load and start it
./bin/aireceptionist service status
./bin/aireceptionist service uninstall           # --dry-run shows what would be removed
```

Run these commands from the directory the server normally runs in. The service runs `serve` in the foreground under the service manager, with absolute paths to the binary and working directory. Pass `--config` and `--config-dir` to `service install` to pass them through; an existing `./aireceptionist.yaml` is passed through automatically. Use `--working-dir` to choose another working directory and `--log-file` to choose the log file. Keep the binary where it is, or re-run `service install` after moving it.

- **macOS:** writes a LaunchAgent to `~/Library/LaunchAgents/com.apexnerdlabs.aireceptionist.plist` with `RunAtLoad` and `KeepAlive`. Change the label with `--label`. Load it with `launchctl bootstrap gui/$UID ~/Library/LaunchAgents/com.apexnerdlabs.aireceptionist.plist`.
- **Linux:** writes a systemd user unit to `~/.config/systemd/user/aireceptionist.service` with `Restart=on-failure`. To keep a user service running when you are not logged in, run `loginctl enable-linger $USER`. Use `--system` as root to write `/etc/systemd/system/aireceptionist.service`; add `--user NAME` to run that system service as a non-root user. Both write logs to the configured log file.
- **Windows:** not supported.

The service file contains only paths, never credentials or copied environment variables. Store credentials in `.env` in the working directory or in the app config file. On Linux the unit also references the working directory's `.env` with an optional `EnvironmentFile=-...` line; `--env-file` selects a different file.

Generated files carry a marker comment. `service install` refuses to overwrite an unmarked file unless you pass `--force`, and `service uninstall` removes only marked files. Uninstalling keeps the log file.


Daily model check (schedule with cron or a timer):

```bash
./bin/aireceptionist model-check [--business NAME]
```

Google Calendar ([setup guide](docs/google-calendar-setup.md)): service-account JSON and stored OAuth refresh-token files are supported. To create an OAuth token, save a Desktop-app OAuth client JSON as `secrets/<business>/google-calendar-oauth-client.json` and run `./bin/aireceptionist booking setup <business>` (add `--no-browser` to only print the URL). It writes `secrets/<business>/google-calendar-oauth.json` with mode 0600.

## Generic LLM endpoints (OpenAI-compatible & Anthropic-compatible)

By default, live calls use the **OpenAI Realtime** speech-to-speech API (`llm.provider: realtime`). You can also point the receptionist at any **OpenAI-compatible** Chat Completions server (OpenRouter, Ollama, vLLM, LM Studio, Groq, Together) or **Anthropic-compatible** Messages API server via a cascaded **STT -> LLM -> TTS** pipeline:

- Example business configs: `configs/businesses/example-llm-openrouter.yaml`, `configs/businesses/example-llm-ollama.yaml`, `configs/businesses/example-llm-anthropic.yaml`
- Smoke-test any endpoint (streams the reply and reports TTFT, total latency, and token usage):

```bash
# Local Ollama (no API key required)
aireceptionist llm test --provider openai --base-url http://localhost:11434/v1 --model llama3.2

# Anthropic with tool-calling check
aireceptionist llm test --business example-llm-anthropic --tools
```

See [docs/configuration-reference.md](docs/configuration-reference.md#llm) for all `llm.*` keys, Viper/env precedence, and cascaded STT/TTS settings.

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
