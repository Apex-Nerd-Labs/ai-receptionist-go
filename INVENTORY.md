# AIReceptionist inventory (source for the Go rewrite)

## Where the source came from

- Chris's path: `/volumes/projects/AIReceptionist`, most likely `/Volumes/External/Projects/AIReceptionist` on artimus.
- **artimus was offline for this whole run** ("Your local machine isn't connected right now"). I tried several times between 12:07 and 12:20 PM MT and never reached it. So I could not list the artimus paths, record its git remotes, current commit or local changes, or copy from it.
- Fallback: Chris's public GitHub fork **Apex-Nerd-Labs/AIReceptionist** (a fork of **kirklandsig/AIReceptionist**). I cloned it on the box. Its `main` is `af66c9f38d3e6e50bedaa320f65f9e1fc0bcd6e2` (2026-12-22, "docs: bring README up to date with 0.3.0"), which is **identical to upstream `kirklandsig/AIReceptionist` main**. The fork has no commits of its own on GitHub.
- The copy is at `/workspace/ai-receptionist-go/original/` (140 files, `.git` removed). The repo has no `.env`, no credential files (`secrets/` holds only `.gitkeep`) and no runtime data. A scan for secret patterns found only documentation placeholders (`sk-...`, `xoxb-your-token`, `re_xxxx`).
- **Caveat:** anything Chris changed only on artimus (private business YAMLs, local commits) is not in this copy. Compare once artimus is back online.

## Upstream and license

- Upstream: https://github.com/kirklandsig/AIReceptionist, version 0.3.0.
- License: **GNU AGPL-3.0** (`LICENSE`, README "License").
- What AGPL means for the rewrite: a port that reproduces the original's structure, prompts and config schema is a derivative work. It must stay under AGPL-3.0, keep the license text and copyright notices, say that it was modified (ported), and, under section 13, offer the source to users who interact with it over a network. The Go repo therefore carries `LICENSE` (AGPL-3.0) and a `NOTICE` naming the upstream project and commit.

## Stack

- Python 3.11+, asyncio (`pyproject.toml`).
- **LiveKit Agents SDK** (`livekit-agents>=1.8.2`) as the worker that receives SIP calls. LiveKit SIP routes inbound calls from Twilio, Telnyx or another trunk into a room and dispatches the job to agent name `RECEPTIONIST_AGENT_NAME` (default `receptionist`).
- **OpenAI Realtime API**, speech-to-speech (`livekit-plugins-openai`), default model `gpt-realtime-2.1`, voice `marin` (`receptionist/config.py` `VoiceConfig`).
- LiveKit noise cancellation (BVC Telephony) (`livekit-plugins-noise-cancellation`).
- Pydantic v2 + PyYAML config, python-dotenv.
- Email: aiosmtplib (SMTP) and Resend over httpx.
- Webhooks: httpx.
- Recording: LiveKit Egress to local files or S3 (aioboto3).
- Calendar: Google Calendar via google-api-python-client, with service-account or OAuth credentials.
- Summaries: OpenAI chat completions (`receptionist/email/summarizer.py`).
- No database. Everything is stored as files (JSON, Markdown, recordings).
- **No HTTP server, no websocket server of its own, no frontend.** It is a LiveKit worker process plus CLI utilities.

## Features (README "Features", documentation/architecture.md)

1. Speech-to-speech phone conversations through OpenAI Realtime.
2. Inbound calls over SIP/Twilio/Telnyx through LiveKit.
3. FAQ answering. `lookup_faq` matches when the query is a case-insensitive substring of the FAQ question or the reverse (`receptionist/agent.py` `lookup_faq`).
4. Call transfers to routing entries, matched case-insensitively by name. Uses LiveKit `TransferSIPParticipant` with `sip.transfer_uri_template` (default `tel:{number}`).
5. Message taking (`take_message`) delivered to file, email and webhook channels. The file channel is written synchronously before the caller is told the message was saved. Email and webhook run in the background with retries, and failures are recorded in `.failures/`.
6. One consolidated call-end email per call (`email.triggers.on_call_end: true`) with an optional AI summary and the transcript attached as `.txt`. Legacy mode sends separate message, booking and intake emails.
7. Structured phone intakes: case types and questions, answered by voice or keypad (DTMF), with required questions enforced before `finalize_intake`. Partial and final JSON are written atomically (`receptionist/intakes/`).
8. Appointment booking on Google Calendar: `check_availability` and `book_appointment`. Only slots that were offered can be booked (session slot cache), and availability is re-checked just before booking to catch races (`receptionist/booking/`).
9. Keypad (DTMF) menu for transfer, take_message, end_call and repeat_menu, with a 1.5 s debounce. Keypad capture for intake uses `#` to submit, `*` to clear, an optional fixed length, and a 30 s timeout (`receptionist/intakes/dtmf_capture.py`).
10. Information packets emailed to callers, only with consent and a confirmed destination. Two-step confirmation, email only (`receptionist/info_packets.py`).
11. Call recording (local or S3) with a consent preamble spoken before the greeting. Transcripts in JSON and Markdown.
12. Retention sweeper (`python -m receptionist.retention sweep`).
13. Multi-language calls with a per-business list of allowed languages, handled in the system prompt (`receptionist/prompts.py`).
14. Daily OpenAI model check with email alerts and automatic replacement of retired models (`receptionist/model_check.py`, status in `runtime/model_status.json`).
15. Multi-business: one worker picks a YAML from job metadata `config`, then `RECEPTIONIST_CONFIG`, then the first YAML in `config/businesses/` (`agent.py` `load_business_config`).
16. After-hours detection in the business timezone (`get_business_hours`).
17. Idle safety nets: silence hangup (away + grace), absolute-silence fallback, max call duration, and unproductive-turn cap (`voice.idle`).
18. `agent.mode: intake_only` drops routing and FAQ behavior, and transfers are refused.
19. `end_call` tool: records the reason, says goodbye, then hangs up. Finalization runs before the job exits so emails still go out.
20. Realtime error recovery and configurable reasoning effort and output-token cap.

## Providers

| Concern | Provider(s) | Source |
|---|---|---|
| Telephony / media | LiveKit (SIP trunks: Twilio, Telnyx, BYOC, Asterisk) | architecture.md, documentation/telephony-setup.md |
| Voice (STT+LLM+TTS in one) | OpenAI Realtime API | config.py VoiceConfig |
| Auth for voice | `api_key` (OPENAI_API_KEY); `oauth_static`; `oauth_codex` (deprecated, broken since 2026-06-03) | voice_auth.py |
| Summary LLM | OpenAI chat completions (default `gpt-6-luna`) | email/summarizer.py |
| Email | SMTP, Resend | email/smtp.py, email/resend.py |
| Messaging | file, webhook (Slack-style), email | messaging/channels/ |
| Calendar | Google Calendar | booking/ |
| Recording storage | local path or S3 via LiveKit Egress | recording/ |

## Data model (files, no DB)

- `Message`: caller_name, callback_number, message, business_name, timestamp (`messaging/models.py`).
- `DispatchContext`: transcript paths, recording_url, call_id, business_name.
- `CallMetadata`: call_id, business_name, caller_phone, start/end, duration, outcomes (set), transfer_target, message_taken, appointment_booked, appointment_details, faqs_answered, languages_detected, recording_failed, recording_artifact, agent_end_reason, info_packet_sends[], dtmf_events[] (`transcript/metadata.py`).
- Outcomes: transferred, message_taken, intake_submitted, appointment_booked, agent_ended, hung_up (`lifecycle.py`).
- `IntakeSubmission` / `IntakeAnswer` (`intakes/models.py`).
- Failure records in `.failures/` (`messaging/failures.py`).

## Routes

None. There are no HTTP or websocket routes served by the app. The process connects out to LiveKit as an agent worker and to the provider APIs.

## CLI entry points

- `python -m receptionist.agent start|dev` (worker)
- `python -m receptionist.retention sweep [--dry-run]`
- `python -m receptionist.messaging list-failures`
- `python -m receptionist.model_check [--business ...]`
- `python -m receptionist.booking setup <business>` (interactive Google OAuth)
- `python -m receptionist.voice setup <business>` (Codex OAuth, deprecated)

## Config

- Per-business YAML in `config/businesses/`. Examples: `example-dental.yaml`, `example-workers-comp.yaml`.
- Top-level keys: business, voice (+auth, idle), languages, greeting, personality, hours, after_hours_message, routing, faqs, messages.channels, recording, transcripts, email (+sender, triggers, summary), calendar, intakes, sip, retention, agent.mode, info_packets, dtmf, model_check (`receptionist/config.py`).
- `${VAR}` interpolation from the environment.
- Env var names: LIVEKIT_URL, LIVEKIT_API_KEY, LIVEKIT_API_SECRET, RECEPTIONIST_AGENT_NAME, OPENAI_API_KEY, RECEPTIONIST_CONFIG, SMTP_USERNAME, SMTP_PASSWORD, RESEND_API_KEY, EXAMPLE_RESEND_API_KEY, AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY, AWS_DEFAULT_REGION, SLACK_TOKEN.

## Changes Chris made on top of upstream

None are visible. The GitHub fork's main is the same commit as upstream main. Local-only changes on artimus could not be checked because artimus was offline.
