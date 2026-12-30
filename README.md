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
```

Scenarios: `message`, `faq-transfer`, `dtmf-menu`, `intake-keypad-packet`, `booking`. Each runs a scripted call through the real session engine with a mock model, mock phone transport, in-memory email and a mock calendar. It writes messages, intakes, transcripts and sent emails under the output directory (a temp dir by default) and exits non-zero if a check fails.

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
