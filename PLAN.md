# Go rewrite plan: aireceptionist

Source inventory: `INVENTORY.md`. Decisions are also kept in `DECISIONS.md` inside the repo.

## Architecture

One Go binary, `aireceptionist`, with subcommands:

- `serve`: connects to LiveKit as an agent worker (LiveKit agent worker websocket protocol), accepts dispatched SIP calls, and runs one call session per job.
- `demo`: offline mock mode. Runs scripted calls through the same session engine with a mock transport and a mock realtime model. No network and no keys.
- `config check`: loads and validates business YAML files.
- `retention sweep [--dry-run]`, `messages list-failures`, `model-check`.

Core idea: a transport-independent **call session engine** (`internal/session`) that owns the conversation state, tool dispatch, DTMF handling, idle timers and end-of-call finalization. Transports (LiveKit, mock) and the realtime model (OpenAI, mock) plug in behind interfaces.

### Package layout

```
cmd/aireceptionist/        CLI
internal/config/           YAML schema compatible with the original, env-var interpolation, validation
internal/prompt/           system prompt builder (languages, intakes, packets, calendar, DTMF, after hours)
internal/tools/            tool definitions + handlers (FAQ, hours, transfer, message, intake, packets, booking, end_call)
internal/session/          call session engine, lifecycle/metadata, idle safety nets, DTMF menu + capture
internal/dtmf/             DigitCaptureBuffer
internal/intakes/          intake state + partial/final JSON storage
internal/messaging/        Message, dispatcher (sync durable + background), file/webhook/email channels, retry, failures
internal/email/            Sender interface, SMTP, Resend, templates, summarizer
internal/transcript/       capture, JSON + Markdown writers
internal/recording/        recording destination + LiveKit egress client / mock recorder
internal/retention/        sweeper
internal/booking/          slot finder, Google Calendar client (service account JWT, OAuth refresh), mock calendar
internal/realtime/         OpenAI Realtime websocket client + mock model
internal/telephony/        Transport interface; livekit worker + room bridge; mock transport
internal/modelcheck/       daily model check
internal/mock/             scripted scenarios for demo and e2e
configs/businesses/        example YAMLs copied from upstream (AGPL)
```

### Libraries

- `gopkg.in/yaml.v3` for YAML.
- `github.com/coder/websocket` for OpenAI Realtime and the LiveKit worker protocol.
- `github.com/livekit/server-sdk-go/v2` + `pkg/media` PCM tracks, `github.com/livekit/protocol` for SIP transfer, egress, room deletion and worker protocol messages.
- `github.com/golang-jwt/jwt/v5` for LiveKit access tokens and Google service-account JWTs.
- Standard library for SMTP (`net/smtp`), HTTP, JSON, time zones.
- Opus needs cgo + libopus (`libopus-dev`). If a cgo-free build is needed, the LiveKit bridge can sit behind a build tag.

### Storage

Files, same as the original: messages JSON, intake partial/final JSON, transcripts JSON/Markdown, recordings, `.failures/`, `runtime/model_status.json`. No database.

### Frontend

None. The original has none.

## Provider interfaces

- `realtime.Model`: open a session with instructions, voice and tools; send audio; receive audio, transcripts, tool calls; send tool results; speak text; cancel response.
- `telephony.Transport`: caller audio in, agent audio out, DTMF events, transfer, hangup, recording start/stop, caller identity.
- `email.Sender`: Send(message). SMTP and Resend implementations, plus a memory sender for tests.
- `messaging.Channel`: Deliver(message, context).
- `booking.Calendar`: FreeBusy, InsertEvent, GetEvent.
- `recording.Recorder`: Start, Stop.
- A clock abstraction for timers and "now" so tests are deterministic.

Every interface has a mock. Real adapters are tested against `httptest` servers or local fake TCP servers (fake SMTP, fake websocket servers for Realtime and the LiveKit worker protocol).

## Milestones

| # | Milestone | Acceptance tests | Effort |
|---|---|---|---|
| M0 | Repo skeleton, license/NOTICE, CLI skeleton | `go build ./...`; `aireceptionist --help` lists subcommands | 0.5 h |
| M1 | Config loader compatible with upstream YAML | `go test ./internal/config`: both example YAMLs load; env interpolation works; invalid values rejected; `aireceptionist config check configs/businesses/*.yaml` exits 0 | 2 h |
| M2 | Prompt builder, hours/after-hours, FAQ matching | `go test ./internal/prompt ./internal/tools`: prompt contains greeting, FAQs, routing, language block; intake_only omits routing; hours open/closed in timezone; FAQ substring both ways | 2 h |
| M3 | Messaging: file, webhook, email channels, dispatcher, retry, failures | `go test ./internal/messaging`: file written before dispatch returns; webhook retries 5xx/429, not other 4xx; failure record written; list-failures prints it | 2 h |
| M4 | Email senders (SMTP, Resend), templates, summarizer | `go test ./internal/email`: fake SMTP server receives message; Resend httptest receives request; summary timeout returns empty | 2 h |
| M5 | Transcripts, intakes storage, DTMF capture buffer, retention | `go test ./internal/transcript ./internal/intakes ./internal/dtmf ./internal/retention` | 2 h |
| M6 | Booking: slot finder, Google client, booking rules | `go test ./internal/booking`: slots respect hours, buffers, window; unoffered slot rejected; race detected; fake Google API via httptest | 3 h |
| M7 | Realtime: OpenAI websocket client + mock model | `go test ./internal/realtime`: fake websocket server sees session.update, receives audio, emits tool calls; mock model scripted | 3 h |
| M8 | Session engine: greeting + consent preamble, tools, DTMF menu, idle nets, end_call, finalization, consolidated/legacy emails | `go test ./internal/session`: scripted calls produce expected messages, transcripts, emails, outcomes | 5 h |
| M9 | LiveKit transport: worker protocol, room join, PCM bridge, SIP transfer, egress, hangup | `go test ./internal/telephony`: fake worker websocket assigns a job; tokens signed; SIP transfer and egress requests hit httptest Twirp endpoints | 5 h |
| M10 | Model check, CLI wiring, demo mode, README, .env.example | `aireceptionist demo --scenario all` runs offline and exits 0; model-check against httptest | 3 h |
| M11 | Parity review against original, fixes, full verification | gofmt clean, go vet, go build, go test -race ./..., smoke test, PARITY.md | 3 h |

## Definition of done

- Every feature in the inventory's feature list has a Go implementation with automated tests, except the items listed as not verifiable below.
- Business YAML files from upstream load unchanged.
- Real adapters exist for LiveKit, OpenAI Realtime, SMTP, Resend, webhooks and Google Calendar, each tested against local fakes.
- Mock/demo mode runs a full scripted call offline and writes the same artifacts.
- gofmt clean, `go vet ./...` clean, `go build ./...` ok, `go test -race ./...` passes, end-to-end smoke test in mock mode passes.
- README with run instructions, `.env.example` with names only, LICENSE (AGPL-3.0) and NOTICE.
- PARITY.md table comparing each original feature with the Go version.

Out of scope / cannot be verified without real providers:
- Real phone calls, real audio quality, LiveKit noise cancellation (BVC is a proprietary LiveKit plugin; not reproduced).
- Real OpenAI, Google, Resend, SMTP or S3 calls (no keys used).
- Interactive Google OAuth consent flow for `booking setup` (needs a browser and Google account). Documented; service-account and stored refresh tokens are supported.
- Windows PowerShell restart/status scripts (developer convenience, not product behavior).
- The local dev worker generation watchdog (specific to the Python restart scripts).

## Decisions (defaults)

See `DECISIONS.md`. Key ones: keep LiveKit as the telephony layer for drop-in compatibility; files for storage; AGPL-3.0; mock mode built in; no frontend.
