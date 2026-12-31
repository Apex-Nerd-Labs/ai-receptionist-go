# Architecture

## Overview

AIReceptionist is a voice-based phone receptionist built on **OpenAI Realtime API** (speech-to-speech) and **LiveKit**. This document describes the internal architecture of the Go port. The Go worker speaks the LiveKit agent worker protocol directly instead of using the LiveKit Agents SDK (see [DECISIONS.md](../DECISIONS.md)).

## Package layout

```text
cmd/aireceptionist/          Cobra CLI: serve, demo, config check, stop, status,
                             service, booking setup, model-check, retention sweep,
                             messages list-failures, tools, completion
internal/
├── config/                  Business YAML types, loader, interpolation, defaults, validation
├── livekit/                 LiveKit agent worker protocol, room audio bridge, SIP transfer,
│                            hangup and Egress recording (non-cgo stub in nocgo.go)
├── realtime/                OpenAI Realtime websocket client and mock session
├── telephony/               Transport and recorder interfaces, playback queue, mocks
├── session/                 One phone call: audio bridge, greeting, tools, keypad,
│                            idle safety nets, barge-in and finalization
├── prompt/                  System prompt builder (includes the language block)
├── tools/                   FAQ lookup, business hours and routing lookup
├── dtmf/                    Keypad digit capture
├── booking/                 Google Calendar availability, booking and OAuth setup
├── messaging/               Message delivery over file, webhook and email; retries, failures
├── email/                   SMTP and Resend senders, call summarizer
├── emailtpl/                Message, call-end, intake, booking and info-packet email templates
├── intakes/                 Structured intake persistence (partial and final JSON)
├── callmeta/                Per-call metadata
├── transcript/              Transcript capture and JSON/Markdown output
├── retention/               Retention sweeper
└── modelcheck/              Daily OpenAI model check
```


## Call flow

### 1. Arrival
1. Caller dials number → SIP trunk routes to LiveKit Cloud
2. LiveKit Cloud creates a room and dispatches to the registered agent name (`RECEPTIONIST_AGENT_NAME`, default `receptionist`)
3. `internal/livekit` receives the job over the worker control websocket and calls the handler installed by `runServe` in `cmd/aireceptionist/main.go`.

### 2. Session initialization
1. `selectConfig` picks a YAML based on `job.metadata` `config`, then `RECEPTIONIST_CONFIG`, then the first YAML file alphabetically. `config.Load` reads and validates the file for each call.
2. `livekit.RoomTransport` connects to the room. `livekit.PhoneFromParticipant` resolves the caller phone from SIP participant attributes (`sip.phoneNumber`, `sip.fromUser`, `sip.from`, or a `sip_<digits>` identity fallback).
3. The handler builds the message dispatcher and optional email sender, summarizer, Egress recorder and Google Calendar client (`buildDispatcher` and `runServe`). `internal/session` creates the call metadata for the call.
4. `modelcheck.ActiveModel` swaps in a replacement if the daily check recorded one in `runtime/model_status.json` (the call-summary request does the same). The Realtime API key comes from `OPENAI_API_KEY`, or from the environment variable or token named by `voice.auth`. Use `voice.auth.type: api_key` with a standard API key. The former Codex sign-in is not ported; see [PARITY.md](../PARITY.md).
5. `session.New` creates the `Call`, and `Call.Run` starts recording through LiveKit Egress if `recording.enabled`.
6. `Call.Run` connects to OpenAI Realtime with the prompt from `prompt.BuildSystemPrompt`, the voice and model, the tools from `session.ToolDefs`, reasoning effort and output token limit.

### 3. Greeting flow
- If recording is enabled and `recording.consent_preamble.enabled`: speak the preamble FIRST (two-party consent jurisdictions require notification before recording)
- Then speak `config.greeting`

### 4. Conversation loop
- The session loop forwards caller audio to OpenAI Realtime and handles keypad digits and model events.
- Caller, agent and tool activity are recorded in the transcript (`internal/transcript`) and call metadata (`internal/callmeta`).
- Tool invocations go to `Call.execTool` in `internal/session/tools.go`:
  - `lookup_faq` → `tools.LookupFAQ`; the question is recorded in call metadata
  - `transfer_call` → transfers the SIP caller; records the transfer and outcome=`transferred`
  - `take_message` → `messaging.Dispatcher.Dispatch` (sync file + background email/webhook) → outcome=`message_taken`
  - `finalize_intake` → writes the final intake JSON, replaces the queued partial with the final structured intake email, records outcome=`intake_submitted`, and nudges Riley to offer a configured packet when `info_packets.enabled`
  - `send_info_packet` → after caller consent and confirmed email, sends a configured packet through the existing email sender and records success/failure in call metadata
  - `get_business_hours` → no metadata change
  - `end_call` → `Call.endByAgent` records `agent_ended` and the end reason, and handles the goodbye and hangup
- If the caller interrupts the agent, `Call.truncateOnBargeIn` (`internal/session/bargein.go`) truncates the model's conversation item to the audio that actually played.
- Idle safety nets run outside the LLM tool path:
  - Silence timeout (`voice.idle.away_seconds + silence_grace_seconds`) → reason=`silence_timeout`. Unlike upstream, which uses LiveKit's `user_state`, the Go session derives "away" itself: any caller speech or keypad input restarts the countdown (see [DECISIONS.md](../DECISIONS.md) #8).
  - Optional wall-clock silence fallback (`voice.idle.absolute_silence_seconds`) → same `silence_timeout` reason when no non-empty final user transcript arrives before the threshold
  - Max-duration cap (`voice.idle.max_call_duration_seconds`, when set) → reason=`max_duration_reached`
  - Consecutive unproductive replies (`voice.idle.unproductive_turn_threshold`) → reason=`unproductive_turns_exhausted`
- DTMF keypresses arrive from the LiveKit room and are handled by `Call.onDTMF`:
  - **Capture mode** (intake DTMF field): digit appended to the `internal/dtmf` capture buffer; `#` or `dtmf_length` auto-submit resolves the tool; `*` clears.
  - **Menu mode** (when `dtmf.enabled` and no buffer is armed): handler resolves the digit against `dtmf.digits`, debounces and suppresses in-flight repeats, speaks a brief acknowledgment, then dispatches the configured action (transfer through `Call.transfer`, take_message, end_call, or repeat_menu).
  Keypad actions are recorded by `Call.recordDTMF`. The listener also runs when any intake question has `input: dtmf`, even when no `dtmf:` menu block is configured.

### 5. Disconnect
1. The transport closes, the model event stream closes, or the context is cancelled; `Call.Run` then calls `Call.finalize()`.
2. `Call.finalize()` (`internal/session/finalize.go`) runs the end-of-call work exactly once; other callers wait for that run.
3. Finalization:
   - Marks the call metadata as finalized (end time, duration, outcome=`hung_up` if none)
   - If recording: stops LiveKit Egress and records the artifact (local path or S3)
   - If transcripts: `transcript` writes JSON and/or Markdown
   - Email fan-out runs in one of two modes, selected by `email.triggers.on_call_end`:
     - **Consolidated mode** (`on_call_end: true`): exactly **one** staff email per call. If `email.summary.enabled`, the session first calls the summarizer in `internal/email/summarizer.go` (OpenAI chat completion over the captured transcript + call facts; on failure it returns an empty summary and the email sends without a summary). It then builds the email with `emailtpl.BuildCallEndEmail` and sends it for each configured email channel. The single email absorbs everything: pending `take_message` entries, the pending intake submission (final or partial), booking details, packet send records, DTMF events, the optional AI Summary section, and the transcript as a `.txt` attachment. The separate message/intake/booking emails are suppressed.
     - **Legacy mode** (`on_call_end: false`): the original separate emails fire — deferred message email(s) (when `triggers.on_message`), a booking email (when `triggers.on_booking` and an appointment was booked), and an intake email (whenever a pending submission exists). No AI summary is generated in this mode.
4. The LiveKit worker returns the job only after the handler finishes. On shutdown it waits up to 30 seconds for running jobs before cancelling them.

## Key design decisions

### AI summary — generated once per call, before channel fan-out

In consolidated mode (`on_call_end: true`), the summarizer (`internal/email/summarizer.go`) is called exactly once per call before the email channel fan-out begins. The request is wall-clock-capped (`email.summary.timeout_seconds`, default 20 s): if the OpenAI chat-completion call exceeds that deadline, or fails for any reason, it returns an empty summary and the email sends without a Summary section. This design means a slow or unavailable summarization model never delays or blocks the staff notification email.

### Sync-file, background-others dispatch
`take_message` writes to the **file channel synchronously** — guarantees a durable copy exists before the LLM tells the caller "message saved." Email and webhook deliveries run in background goroutines; on exhausted retries, failure records land in `.failures/`.

If no file channel is configured, the dispatcher falls back to syncing `webhook` (preferred) or `email`, preserving the "something durable exists before confirmation" invariant.

### Consent preamble before greeting
Two-party consent states require caller notification BEFORE recording. Recording starts at call pickup (step 2.6), but the preamble is the first thing the caller hears — and it's captured on the recording, which is correct proof of disclosure.

### Call completion
The Go session loop in `internal/session/session.go` returns only after finalization. The LiveKit worker's job context lives for the lifetime of the worker, so a control-websocket interruption does not end live calls (see [DECISIONS.md](../DECISIONS.md) #12).

### Subpackage per capability
`messaging/`, `email/`, `transcript/`, `retention/` and the other `internal/` packages each have one clear purpose and a small mockable surface. `internal/session` coordinates them during a call.

### Calendar integration — session-scoped slot cache

`check_availability` populates the call's `offered` map in `internal/session` with the
ISO start strings of every slot returned to the LLM. `book_appointment`
validates its `proposed_start_iso` argument against that set and rejects any
string that wasn't offered. This makes the "check-before-book" ordering
architecturally enforceable — the LLM cannot book a time it didn't offer,
even if it hallucinates. Separately, `book_appointment` does a last-second
free/busy re-check and returns an error message to the LLM if the slot was
taken between offer and book, so the LLM can relay alternatives.

All Google API calls go through the HTTP client in `internal/booking/booking.go`.
Google calls can run for hundreds of milliseconds on first use.

### Intake-only mode and packet delivery

`agent.mode` defaults to `receptionist`. When set to `intake_only`,
`prompt.BuildSystemPrompt` omits receptionist routing, FAQ, and business-hours
sections and focuses Riley on phone intake, callback messages, and ending the
call cleanly. The `transfer_call` tool also refuses at runtime in
`intake_only` mode, so a transfer request becomes a message/callback path even
if the model attempts the tool.

`info_packets` is intentionally configuration-driven. Packet subject, body,
and links come from YAML; the model only chooses a configured `packet_key` and
caller-confirmed destination. `send_info_packet` refuses SMS in v1, validates
the destination shape, sends through SMTP/Resend via `Call.sendInfoPacket` in `internal/session/tools.go`, and
stores the result in call metadata for auditability.

### DTMF as a deterministic side channel

Keypad presses are not routed through the LLM. The handler reads the
digit→action mapping from YAML and runs the action directly off LiveKit's
`sip_dtmf_received` event. Transfers share the same `Call.transfer` helper
as the LLM `transfer_call` tool, so the `intake_only` gate and SIP API path
exist in exactly one place. The handler debounces same-digit repeats (1.5s) and
suppresses presses while an action is in flight, and only acts on events from
the resolved SIP caller participant. Every press is recorded as a
DTMF event in the call metadata (`internal/callmeta`) and rendered in the call-end
email's "Keypad actions" section.

The same handler also supports a **capture mode** for digit-only intake fields.
When the model calls `await_keypad_entry(question_key)` for an intake question
marked `input: dtmf`, the tool arms a digit capture buffer (`internal/dtmf`) that intercepts
subsequent DTMF events from the room transport before they reach the menu-dispatch path.
Incoming digits accumulate in the buffer; `#` submits (or the count reaches
`dtmf_length` for auto-complete); `*` clears and restarts. When the buffer
resolves, the tool is resolved with the exact digit string.
The menu handler regains exclusive control after the future resolves (or on a
30-second timeout, which triggers a voice-fallback path). The listener wires
automatically when any intake question opts into keypad entry — no `dtmf:` menu
block is required.

### Running and restarting the worker
The upstream development-worker restart scripts and generation watchdog are not ported (see [PARITY.md](../PARITY.md)). Use `aireceptionist serve --detach`, `aireceptionist status` and `aireceptionist stop`, or `aireceptionist service install`; see [Deployment Guide](deployment-guide.md).

## Known limitations

### `languages_detected` remains empty
The call metadata field `languages_detected` (`internal/callmeta`) is intended to capture the languages the caller used. The Go session does not add detected languages to it, so JSON transcripts contain `"languages_detected": []`. Email and Markdown summaries omit the field when it is empty. Language switching during the conversation is unaffected, because the model detects and adapts on its own.

## Testing boundaries
- Go tests live beside the code as `*_test.go` files and run with `go test ./...`. Default tests run offline with mocks, `httptest` servers and fake provider endpoints.
- `aireceptionist demo` runs scripted calls through the real session engine with mock providers.
- The LiveKit integration test in `internal/livekit/integration_test.go` is opt-in and needs a local `livekit-server --dev`; see [Development Guide](development-guide.md).

---

_Adapted from [kirklandsig/AIReceptionist](https://github.com/kirklandsig/AIReceptionist) (AGPL-3.0) at `af66c9f`; modified for the Go port._
