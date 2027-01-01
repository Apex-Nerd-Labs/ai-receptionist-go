# Feature parity: upstream AIReceptionist 0.3.0 (Python) vs Go port

Status: **ported** = implemented and covered by automated tests or the demo smoke test; **partial** = implemented with a noted difference; **not ported** = left out, with reason.

| # | Original feature | Go implementation | Status |
|---|---|---|---|
| 1 | Speech-to-speech via OpenAI Realtime (incl. barge-in truncation) | `internal/realtime` GA websocket client (session.update, audio in/out, transcripts, tool calls, speak, cancel, truncate on barge-in). Tested against a fake websocket server. | ported (not exercised against real OpenAI) |
| 2 | Inbound SIP calls through LiveKit | `internal/livekit`: worker protocol registration/availability/assignment, room join, PCM bridge, caller phone from SIP attributes. Worker tested against a fake websocket server. | ported (not exercised against a real LiveKit server) |
| 3 | FAQ lookup, case-insensitive substring both ways | `internal/tools`, `lookup_faq` | ported |
| 4 | Transfers by routing name, SIP REFER, `sip.transfer_uri_template` | `transfer_call`, `RoomTransport.Transfer` (TransferSIPParticipant). Tested against a fake Twirp server. | ported |
| 5 | Message taking: file sync, webhook/email background, retries, `.failures/` | `internal/messaging`; `messages list-failures` | ported |
| 6 | Consolidated call-end email with AI summary and transcript attachment; legacy separate emails | `internal/session/finalize.go`, `internal/emailtpl`, summarizer with timeout | ported |
| 7 | Structured intakes by voice or keypad, required questions enforced, partial/final JSON | `internal/intakes`, intake tools | ported |
| 8 | Google Calendar booking, only offered slots, race re-check | `internal/booking`; service account JWT and OAuth refresh token; tested against httptest | ported |
| 9 | DTMF menu (1.5 s debounce, in-flight suppression) and keypad capture (#, *, length, 30 s timeout) | `internal/session` DTMF handling, `internal/dtmf` | ported |
| 10 | Consent-gated info packets, two-step destination confirmation, email only | `send_info_packet` | ported |
| 11 | Recording local/S3 via Egress, consent preamble, transcripts JSON/Markdown | `EgressRecorder`, greeting preamble, `internal/transcript` | ported |
| 12 | Retention sweeper | `internal/retention`, `retention sweep --dry-run` | ported |
| 13 | Multi-language prompt | `internal/prompt` | ported |
| 14 | Daily model check, alerts, auto replacement | `internal/modelcheck`, `model-check` | ported |
| 15 | Multi-business selection (job metadata, RECEPTIONIST_CONFIG, first YAML) | `selectConfig` in CLI | ported |
| 16 | After-hours detection in business timezone | `get_business_hours`, prompt | ported |
| 17 | Idle safety nets: silence (away + grace), absolute silence, max duration, unproductive turns | `internal/session`; away derived locally (see DECISIONS #8) | partial (same timings, different away signal) |
| 18 | `agent.mode: intake_only` | prompt builder and transfer refusal | ported |
| 19 | `end_call` with goodbye, finalize before exit | `endByAgent`, `finalize` | ported |
| 20 | Realtime error recovery, reasoning effort, output token cap | `recoverRealtime`, session config | ported |
| - | Business YAML compatibility, `${VAR}` interpolation | `internal/config`; both example YAMLs load | ported |
| - | `.env` loading | CLI dotenv loader | ported |
| - | CLI framework | Cobra commands, Viper app settings, optional Bubble Tea UI, `serve --detach`/`status`/`stop` (new in Go port) | added |
| - | Optional service installation | `aireceptionist service install`/`uninstall`/`status` for launchd and systemd | added |
| - | Mock/demo mode | `aireceptionist demo` (new in Go port) | added |
| - | `booking setup` interactive Google OAuth | `aireceptionist booking setup <business>`: loopback redirect, PKCE, state check, token file 0600; tested against fake redirect and token endpoints | ported |
| - | `voice setup` Codex OAuth | not ported | not ported (deprecated upstream, broken since 2026-06-03) |
| - | LiveKit BVC noise cancellation | not reproduced | not ported (proprietary LiveKit plugin) |
| - | Windows PowerShell restart/status scripts, dev worker generation watchdog | not ported | out of scope (developer convenience) |

Not verified: real phone calls, real audio quality, and real OpenAI, Google, Resend, SMTP, LiveKit or S3 calls. No keys were used.

## Real-server verification (2026-12-30)

`internal/livekit/integration_test.go` runs against a real `livekit-server --dev` v1.14.1 on localhost and passes: worker registers, an explicit dispatch for the agent name is assigned, the agent joins as an AGENT participant, caller and agent audio flow in both directions, a DTMF data packet reaches the agent, caller disconnect ends the call, hangup/room deletion removes the room, and the job stays active until the handler returns.

## Extensions beyond upstream 0.3.0

- **Generic LLM providers (`internal/llm`, `internal/cascade`, `aireceptionist llm test`)**: In addition to the default OpenAI Realtime speech-to-speech path, businesses can select any OpenAI-compatible Chat Completions endpoint (OpenRouter, Ollama, vLLM, LM Studio, Groq, Together) or Anthropic-compatible Messages API endpoint via a cascaded STT -> LLM -> TTS pipeline. Realtime-only features (native speech-to-speech prosody, server-side audio truncation) remain exclusive to `llm.provider: realtime`; cascaded mode uses local energy VAD, sentence-streamed TTS, and context cancellation on barge-in.
