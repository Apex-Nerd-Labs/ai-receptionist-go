# Configuration Reference

This document is a complete reference for the YAML business configuration file used by AI Receptionist. The global `--config` option selects the separate application settings file (`aireceptionist.yaml`), not a business YAML; see [App settings](../README.md#app-settings). Every field, validation rule, default value, and example is documented here.

---

## Table of Contents

- [Overview](#overview)
- [File Location](#file-location)
- [Complete Example](#complete-example)
- [Field Reference](#field-reference)
  - [business](#business)
  - [agent](#agent)
  - [voice](#voice)
  - [languages](#languages)
  - [greeting](#greeting)
  - [personality](#personality)
  - [hours](#hours)
  - [after_hours_message](#after_hours_message)
  - [routing](#routing)
  - [faqs](#faqs)
  - [messages](#messages)
  - [email](#email)
  - [recording](#recording)
  - [transcripts](#transcripts)
  - [retention](#retention)
  - [sip](#sip)
  - [intakes](#intakes)
  - [info_packets](#info_packets)
  - [dtmf](#dtmf)
- [Validation Rules](#validation-rules)
- [Loading Behavior](#loading-behavior)
- [Tips and Best Practices](#tips-and-best-practices)

---

## Overview

Each business served by AI Receptionist is defined by a single YAML configuration file. This file controls every aspect of the receptionist's behavior: how it greets callers, what it knows about the business, when the business is open, where to transfer calls, and how to handle messages.

Configuration files are parsed and validated by `internal/config` (`config.Load` and `config.Parse`). Each call loads its business configuration, so an invalid file fails that call with a `config load failed` log entry. Validate files before starting with:

```bash
aireceptionist config check configs/businesses/example-dental.yaml
```

---

## File Location

Configuration files live in:

```text
configs/businesses/<slug>.yaml
```

The `<slug>` is an alphanumeric identifier (plus hyphens and underscores) used to reference the config. Examples:

```text
configs/businesses/example-dental.yaml
configs/businesses/example-workers-comp.yaml
configs/businesses/smith-law-firm.yaml
configs/businesses/downtown_clinic.yaml
```

**Slug names**: Use only letters, digits, hyphens and underscores (`^[a-zA-Z0-9_-]+$`). Go does not enforce that pattern on the selected slug, but `selectConfig` takes only the base name of the value, so the file is always located directly inside the business config directory. Change that directory with `serve --config-dir`.

The checked-in `example-workers-comp.yaml` is a concrete RingCentral/Twilio
workers' compensation law-firm template using generic placeholder values
(business name `Example Workers' Comp Law`, persona `Alex`, intake email
`intake@example.com`, Resend env var `EXAMPLE_RESEND_API_KEY`). Copy it to
a tenant-specific local YAML (e.g. `configs/businesses/<your-slug>.yaml`) for
deployment, then replace those placeholders with real values. Unlike upstream, Go does not
gitignore custom business YAML files. Add tenant-specific files to `.gitignore` or `.git/info/exclude` if they contain private data.

---

## Complete Example

```yaml
business:
  name: "Acme Dental"
  type: "dental office"
  timezone: "America/New_York"

agent:
  mode: "receptionist"

voice:
  voice_id: "marin"
  model: "gpt-realtime-2.1"
  idle:
    absolute_silence_seconds: 120

languages:
  primary: "en"
  allowed: ["en", "es"]

greeting: "Thank you for calling Acme Dental. How can I help you today?"

personality: |
  You are a warm, professional dental office receptionist. You speak clearly
  and at a moderate pace. You are patient with callers and always try to be
  helpful. You use simple language and avoid medical jargon unless the caller
  uses it first.

hours:
  monday:    { open: "08:00", close: "17:00" }
  tuesday:   { open: "08:00", close: "17:00" }
  wednesday: { open: "08:00", close: "17:00" }
  thursday:  { open: "08:00", close: "17:00" }
  friday:    { open: "08:00", close: "15:00" }
  saturday:  closed
  sunday:    closed

after_hours_message: |
  Acme Dental is currently closed. I can take a message and someone will
  follow up during our next business day. If this is a dental emergency,
  please go to your nearest emergency room.

routing:
  - name: "Scheduling"
    number: "+15551234001"
    description: "Book, change, or cancel appointments"
  - name: "Billing"
    number: "+15551234002"
    description: "Insurance, payments, and billing questions"

faqs:
  - question: "What insurance do you accept?"
    answer: "We accept most major dental insurance plans including Delta Dental, Cigna, Aetna, MetLife, and United Healthcare."
  - question: "Where are you located?"
    answer: "We are at 123 Main Street, Suite 200."

# Message delivery: each entry in `channels` is independent. File channel
# fires synchronously so the take_message tool can confirm "saved" to the
# caller. Email channel is deferred to call-end so the full transcript can
# be attached as a .txt file.
messages:
  channels:
    - type: "file"
      file_path: "./messages/acme-dental/"
    - type: "email"
      to: ["owner@acme-dental.example.com"]
      include_transcript: true
      include_recording_link: true

# Top-level email config used by any `type: "email"` channel and by the
# call-end / booking email triggers.
email:
  from: "Receptionist <noreply@acme-dental.example.com>"
  sender:
    type: "smtp"
    smtp:
      host: "smtp.gmail.com"
      port: 587
      username: "noreply@acme-dental.example.com"
      password: ${ACME_DENTAL_SMTP_PASSWORD}   # env-var interpolation
      use_tls: true
  triggers:
    on_message: true
    on_call_end: true
    on_booking: false

# Optional: configured, consent-gated packets sent directly to callers.
# V1 supports email only and configured text/links only; no attachments.
info_packets:
  enabled: true
  default_packet: office_overview
  packets:
    - key: office_overview
      display_name: "Office Overview"
      email_subject: "Information from Acme Dental"
      email_body: |
        Thank you for speaking with Acme Dental.

        Our office will review your information and follow up during business hours.
      links:
        - label: "Website"
          url: "https://example.com"

recording:
  enabled: false   # set to true once cloud storage is configured below
  storage:
    type: "s3"
    s3:
      bucket: "acme-dental-recordings"
      region: "us-east-1"
      # endpoint_url: "https://<account>.r2.cloudflarestorage.com"   # for R2/B2/MinIO
  consent_preamble:
    enabled: false
    text: "This call may be recorded for quality and training."

transcripts:
  enabled: true
  storage:
    type: "local"
    path: "./transcripts/acme-dental/"
  formats: ["json", "markdown"]

retention:
  recordings_days: 90
  transcripts_days: 90
  messages_days: 0   # 0 = keep forever

sip:
  transfer_uri_template: "tel:{number}"
```

---

## Field Reference

### business

Business identity information.

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `name` | string | Yes | The full business name as it should be spoken. Used in the system prompt and message records. |
| `type` | string | Yes | The type of business (e.g., "dental office", "law firm", "medical clinic"). Used in the system prompt to establish context. |
| `timezone` | string | Yes | Valid IANA timezone identifier for the business location. Invalid zones fail at config load. |

**Timezone examples**: `America/New_York`, `America/Chicago`, `America/Denver`, `America/Los_Angeles`, `Europe/London`, `Asia/Tokyo`

Full list: [IANA Time Zone Database](https://en.wikipedia.org/wiki/List_of_tz_database_time_zones)

```yaml
business:
  name: "Springfield Family Law"
  type: "law firm"
  timezone: "America/Chicago"
```

---

### agent

Agent behavior mode. Optional; defaults to the normal receptionist prompt.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `mode` | `"receptionist"` / `"intake_only"` | No | `"receptionist"` | `receptionist` includes business hours, FAQ, transfer, message, calendar, and intake guidance. `intake_only` suppresses receptionist routing/FAQ/hours behavior and focuses Riley on configured phone intakes, callback messages, and consent-gated packet offers. |

```yaml
agent:
  mode: "intake_only"
```

---

### voice

Voice configuration for the OpenAI Realtime API.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `voice_id` | string | No | `"marin"` | The OpenAI voice to use for the receptionist. |
| `model` | string | No | `"gpt-realtime-2.1"` | The OpenAI Realtime model to use. |
| `auth` | object | No | omitted | Per-business auth source for Realtime. If omitted, the worker uses `OPENAI_API_KEY`. Use a standard API key; ChatGPT/Codex sign-in is not ported. |
| `reasoning_effort` | string or null | No | `null` | Reasoning effort for reasoning-capable Realtime models (`gpt-realtime-2.1`). One of `minimal`, `low`, `medium`, `high`. Lower effort can reduce latency and output-token usage. Leave `null` for the model default. The Go Realtime client sends this setting when it is configured. |
| `max_response_output_tokens` | int or null | No | `null` | Hard cap on tokens per model response. A finite cap protects against a runaway response exhausting the account's per-minute token rate limit — the cause of mid-call dead air on rate-limited OpenAI tiers. Leave `null` for the model default. |

**Available models** (GA Realtime):

| Model | Description |
|-------|-------------|
| `gpt-realtime-2.1` | Current full model and project default; same audio pricing as `gpt-realtime-2` |
| `gpt-realtime-2.1-mini` | Lower-cost model; opt in only after validating your caller workload |
| `gpt-realtime-2` | **Deprecated by OpenAI**, shuts down 2027-06-01 — use `gpt-realtime-2.1` |
| `gpt-realtime` | **Deprecated by OpenAI**, shuts down 2027-01-20 — use `gpt-realtime-2.1` |
| `gpt-realtime-mini` | **Deprecated by OpenAI**, shuts down 2027-01-20 — use `gpt-realtime-2.1-mini` |
| `gpt-live-1`, `-1.1`, `-1.2` | **Not supported.** Uses OpenAI's separate Live API (per-minute billing) and needs different client support; not a drop-in for `voice.model` |

Check the official OpenAI model pages for current
[`gpt-realtime-2.1`](https://developers.openai.com/api/docs/models/gpt-realtime-2.1)
and
[`gpt-realtime-2.1-mini`](https://developers.openai.com/api/docs/models/gpt-realtime-2.1-mini)
pricing, availability, and rate limits. Your account's effective access and
limits can differ from the public catalog.

**Recommendation**: start with `gpt-realtime-2.1`. Consider `gpt-realtime-2.1-mini` for lower cost only after comparing completion quality, wrong side effects, latency, retries, and caller abandonment on a representative workload.

**Available voices**:

| Voice | Description |
|-------|-------------|
| `alloy` | Neutral, balanced |
| `ash` | Warm, conversational |
| `ballad` | Soft, gentle |
| `coral` | Friendly, professional |
| `echo` | Clear, articulate |
| `sage` | Calm, authoritative |
| `shimmer` | Bright, energetic |
| `verse` | Rich, expressive |
| `marin` | Natural, approachable (default) |

**Recommendation**: `marin` is the default. `ash` is good for warmer, more personal businesses. `sage` suits authoritative contexts like law firms.

```yaml
voice:
  voice_id: "marin"
  model: "gpt-realtime-2.1"
```

#### `voice.auth`

`voice.auth` is optional. If you omit it, the agent keeps the original
behavior: the worker reads `OPENAI_API_KEY` from the process
environment.

When `voice.auth` uses `api_key` with an `env` value, or `oauth_static`, it is strict. The configured source must
resolve successfully; the agent will not silently fall back to a global
`OPENAI_API_KEY` if a business-specific auth source is missing.

##### API key auth

Use the default OpenAI API-key flow, optionally with a business-specific env
var name.

```yaml
voice:
  voice_id: "marin"
  model: "gpt-realtime-2.1"
  auth:
    type: "api_key"
    env: "ACME_OPENAI_KEY"  # default: OPENAI_API_KEY
```

##### ChatGPT / Codex OAuth auth

Not ported. For compatibility, the loader still accepts `voice.auth.type: oauth_codex` and records a warning, which `aireceptionist config check` displays. The worker does not use Codex credentials: it falls back to the global `OPENAI_API_KEY`. Change such files to [API key auth](#api-key-auth). See [PARITY.md](../PARITY.md).

##### Static OAuth bearer auth

Use a raw bearer token directly or read it from an env var. Prefer
`token_env` so secrets do not live in YAML.

```yaml
voice:
  voice_id: "marin"
  model: "gpt-realtime-2.1"
  auth:
    type: "oauth_static"
    token_env: "OPENAI_OAUTH_TOKEN"
```

Exactly one of `token` or `token_env` is required.

#### `voice.idle` (issue #11 safety nets)

Go derives "away" locally from caller speech and keypad input; upstream used LiveKit's `user_state`. The default timings are the same (15 s + 30 s). See [DECISIONS.md](../DECISIONS.md), #8.

`voice.idle` configures independent safety nets so the agent doesn't
hold a SIP and Realtime session open indefinitely. Defaults are conservative
- silence hangup is on (45s total silence), the wall-clock silence fallback
and max duration cap are off, and the unproductive-turn ceiling is 5 - so
omitting the block preserves prior behavior except for the enabled silence
and unproductive defaults.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `silence_hangup_enabled` | bool | `true` | Master switch for the silence-timeout path. |
| `away_seconds` | float | `15.0` | Seconds without caller speech (`speech_started` or a final caller transcript) or keypad input before the worker considers the caller away. |
| `silence_grace_seconds` | float | `30.0` | Additional seconds the agent waits after `away` before hanging up. Caller activity cancels the timer. In Go, setting this to `0` uses the default of `30`. |
| `max_call_duration_seconds` | int or null | `null` | Optional ceiling on total call duration in seconds. `null` disables. Must be greater than 0 when set. |
| `absolute_silence_seconds` | int or null | `null` | Optional wall-clock fallback for SIP trunks where silence detection does not otherwise trigger. Measures time since the last non-empty final user transcript. Suggested production value: `120`. Must be greater than 0 when set. |
| `unproductive_hangup_enabled` | bool | `true` | Master switch for the unproductive-turn ceiling. |
| `unproductive_turn_threshold` | int | `5` | Consecutive unproductive replies before the agent ends. |
| `unproductive_phrases` | list[str] | tuned defaults | Substrings (case-insensitive) that mark a reply as a deflection. |

Examples:

```yaml
# Aggressive silence handling: hang up after 30s total silence.
voice:
  voice_id: "marin"
  idle:
    away_seconds: 10
    silence_grace_seconds: 20
```

```yaml
# Cap every call at 10 minutes.
voice:
  voice_id: "marin"
  idle:
    max_call_duration_seconds: 600
```

```yaml
# Add a wall-clock fallback for muted SIP calls. The normal away timer
# still runs; this catches trunks that send comfort noise instead of silence.
voice:
  voice_id: "marin"
  idle:
    absolute_silence_seconds: 120
```

```yaml
# Disable the unproductive-turn cap entirely (e.g. for clinics where
# callers commonly need long, exploratory conversations).
voice:
  voice_id: "marin"
  idle:
    unproductive_hangup_enabled: false
```

When the agent hangs up via any of these paths, the call summary records
`outcomes: ["agent_ended"]` and `agent_end_reason: "<silence_timeout |
unproductive_turns_exhausted | max_duration_reached>"`. See
[`function-tools-reference.md#end_call`](function-tools-reference.md#end_call)
for the full vocabulary.

---

### llm

Optional section selecting the LLM provider. When omitted or set to `provider: realtime`, live calls use the default OpenAI Realtime speech-to-speech pipeline (`voice.*`).

When `provider` is `openai` (any OpenAI-compatible Chat Completions endpoint such as OpenRouter, Ollama, vLLM, LM Studio, Groq, or Together) or `anthropic` (Anthropic Messages API or compatible endpoint), live calls run through the cascaded **STT -> LLM -> TTS** pipeline (`internal/cascade`) that streams tokens sentence-by-sentence to TTS, supports caller barge-in via context cancellation, and maps all receptionist tools (`internal/session/tools.go`) to both wire formats.

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `provider` | string | `"realtime"` | `"realtime"`, `"openai"`, or `"anthropic"`. |
| `base_url` | string | provider default | Custom `http://` or `https://` endpoint base URL (e.g. `https://openrouter.ai/api/v1`, `http://localhost:11434/v1`, `https://api.anthropic.com`). |
| `model` | string | required for `openai`/`anthropic` | Model identifier passed to the endpoint. |
| `api_key_env` | string | `OPENAI_API_KEY` / `ANTHROPIC_API_KEY` | Environment variable name holding the API key. Optional for unauthenticated local servers (Ollama, LM Studio). |
| `api_key_file` | string | `""` | Path to a file holding the API key (e.g. `secrets/anthropic.key`). Takes precedence over `api_key_env`. Keys are never logged and are redacted in error messages. |
| `timeout_seconds` | float | `60` | Per-request timeout in seconds. |
| `max_tokens` | int | `1024` (Anthropic) / unset (OpenAI) | Maximum output tokens. Anthropic requires `max_tokens`; if omitted, `1024` is sent automatically. |
| `temperature` | float | unset | Sampling temperature (`0..2` for OpenAI, `0..1` for Anthropic). |
| `max_retries` | int | `2` | Retries with exponential backoff on HTTP 429 and 5xx responses (honors `Retry-After`). |
| `headers` | map[string]string | `{}` | Optional extra HTTP headers (e.g. `HTTP-Referer` and `X-Title` for OpenRouter). |
| `stt` | object | OpenAI Whisper | OpenAI-compatible `/audio/transcriptions` endpoint (`base_url`, `model`, `api_key_env`, `api_key_file`, `timeout_seconds`) used in cascaded mode. |
| `tts` | object | OpenAI TTS | OpenAI-compatible `/audio/speech` endpoint (`base_url`, `model`, `voice`, `api_key_env`, `api_key_file`, `timeout_seconds`) requesting 24 kHz PCM16 streaming output in cascaded mode. |

Settings can also be provided at the app level in `aireceptionist.yaml` (`llm.*`), via `AIRECEPTIONIST_LLM_*` environment variables, or via `aireceptionist llm test` flags. Precedence (highest first): **CLI flags > environment / `.env` > per-business YAML `llm:` > `aireceptionist.yaml` > defaults**.

Ready-to-use business examples:
- `configs/businesses/example-llm-openrouter.yaml`
- `configs/businesses/example-llm-ollama.yaml`
- `configs/businesses/example-llm-anthropic.yaml`

#### Native speech adapters (`llm.stt` & `llm.tts`)

In cascaded mode (`llm.provider: openai` or `anthropic`), `llm.stt` and `llm.tts` default to OpenAI-compatible HTTP endpoints (`provider: openai`). You can switch either side independently to native low-latency streaming WebSocket adapters:

- **STT (`llm.stt.provider`):** `openai` (default, HTTP `/audio/transcriptions` with local energy VAD) or `deepgram` (streaming WebSocket `wss://api.deepgram.com/v1/listen`, default model `nova-3`, native `SpeechStarted` / `endpointing` / `UtteranceEnd` turn detection with automatic fallback to energy VAD if the stream cannot open).
- **TTS (`llm.tts.provider`):** `openai` (default, HTTP `/audio/speech`), `elevenlabs` (WebSocket stream-input `/v1/text-to-speech/{voice_id}/stream-input`, default model `eleven_flash_v2_5`, `pcm_24000`), or `cartesia` (WebSocket `wss://api.cartesia.ai/tts/websocket`, default model `sonic-3.6`, `Cartesia-Version: 2026-08-14`, `pcm_s16le` @ 24 kHz with `context_id` cancel on barge-in).

Additional `llm.stt` / `llm.tts` keys: `provider`, `language`, `sample_rate` (default `24000`; resampled automatically if another rate is configured), `endpointing_ms` (Deepgram, default `300`), `utterance_end_ms` (Deepgram, default `1000`), and `api_version` (Cartesia `Cartesia-Version` header, default `2026-08-14`).

Ready-to-use speech adapter examples:
- `configs/businesses/example-llm-deepgram-elevenlabs.yaml`
- `configs/businesses/example-llm-deepgram-cartesia.yaml`

Test adapters directly from the CLI (never prints API keys):
```bash
aireceptionist stt test --provider deepgram --file in.wav
aireceptionist tts test --provider elevenlabs --voice YOUR_VOICE_ID --text "Hello!" --out sample.wav
aireceptionist tts test --provider cartesia --voice YOUR_VOICE_ID --text "Hello!" --out sample.wav
```

#### Speech provider cost & latency comparison (checked 2027-01-01)

| Provider & Role | Default Model | Published Pricing | Published Latency | Source |
|-----------------|---------------|-------------------|-------------------|--------|
| **OpenAI STT** | `whisper-1` | $0.006 / min | Not published | [OpenAI Pricing](https://openai.com/api/pricing) |
| **Deepgram STT** | `nova-3` (streaming) | $0.0048 / min monolingual, $0.0058 / min multilingual (Pay-as-you-go); lower on Growth | Not published on pricing page (sub-300 ms typical streaming endpointing) | [Deepgram Pricing](https://deepgram.com/pricing), [Live Audio Docs](https://developers.deepgram.com/reference/listen-live) |
| **OpenAI TTS** | `tts-1` | $15 / 1M chars ($0.015 / 1K chars) | Not published | [OpenAI Pricing](https://openai.com/api/pricing) |
| **ElevenLabs TTS** | `eleven_flash_v2_5` | $0.04 / 1K chars (Turbo/Flash tier) to $0.08 / 1K chars (standard API tier) | ~75-100 ms model latency (Flash/Turbo); ~280 ms standard | [ElevenLabs API Pricing](https://elevenlabs.io/pricing/api), [WebSocket Docs](https://elevenlabs.io/docs/developers/websockets) |
| **Cartesia TTS** | `sonic-3.6` | Credit-based plans: $0.0375 / min (Pro $5/mo) down to $0.0280 / min (Scale $299/mo) at ~750 credits/min | Not published on pricing page (ultra-low-latency WebSocket streaming) | [Cartesia Pricing](https://www.cartesia.ai/pricing), [Sonic Guide](https://www.cartesia.ai/learn/cartesia-sonic), [WebSocket Docs](https://docs.cartesia.ai/api-reference/tts/websocket) |

### languages

Optional. Multi-language hint for the receptionist. The agent auto-detects
the caller's language at runtime; this block constrains which detections are
acceptable and which language the agent should default to.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `languages.primary` | string | No | `"en"` | ISO-639 code of the agent's default language. |
| `languages.allowed` | list[string] | No | `["en"]` | ISO-639 codes the agent may switch to if the caller speaks one of them. Upstream appended detected languages to call metadata as `languages_detected`; in Go this metadata field remains empty. |

If a caller speaks a language not in `allowed`, the agent stays in `primary`
and does not announce the limitation; it just answers normally in the
configured language.

```yaml
languages:
  primary: "en"
  allowed: ["en", "es"]
```

---

### greeting

The first thing the receptionist says when answering the call.

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `greeting` | string | Yes | The opening greeting spoken to the caller. |

**Tips**:
- Keep it concise (under 30 words). Callers want to state their purpose quickly.
- Include the business name so the caller knows they reached the right place.
- End with an open question to invite the caller to speak.

```yaml
greeting: "Thank you for calling Springfield Family Law. How can I help you today?"
```

---

### personality

Instructions that shape the receptionist's conversational style and behavior.

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `personality` | string | Yes | Multi-line personality and behavior instructions injected into the system prompt. |

This field is passed directly into the LLM system prompt. It should describe:

- Tone and demeanor (warm, professional, casual, formal)
- Speaking style (pace, vocabulary level, use of jargon)
- Behavioral guidelines (patience, empathy, boundaries)
- Business-specific instructions (what to emphasize, what to avoid)

```yaml
personality: |
  You are a professional and empathetic legal receptionist. You speak in a
  calm, reassuring tone. You never offer legal advice or opinions on cases.
  You are careful with confidential information. When unsure about something,
  you offer to have an attorney call the person back rather than guessing.
```

**YAML note**: Use `|` for multi-line strings. This preserves line breaks, which improves readability in the prompt.

---

### hours

Weekly business hours schedule.

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `hours` | object | Yes | Contains keys for each day of the week. |
| `hours.<day>` | object or `"closed"` | Yes (all 7 days) | Either an object with `open`/`close` times, or the string `"closed"`. |
| `hours.<day>.open` | string | Yes (if not "closed") | Opening time in `HH:MM` 24-hour format. |
| `hours.<day>.close` | string | Yes (if not "closed") | Closing time in `HH:MM` 24-hour format. |

**Day keys**: `monday`, `tuesday`, `wednesday`, `thursday`, `friday`, `saturday`, `sunday`

**Time format**: `HH:MM` in 24-hour format. Leading zero required for single-digit hours.

| Time | Format |
|------|--------|
| 8:00 AM | `"08:00"` |
| 12:00 PM | `"12:00"` |
| 5:30 PM | `"17:30"` |
| 9:00 PM | `"21:00"` |
| Midnight | `"00:00"` |

**Validation**: The `DayHours` model validates that `open` and `close` match the `HH:MM` pattern. The system uses lexicographic string comparison for time checks, which works correctly for 24-hour format.

```yaml
hours:
  monday:
    open: "09:00"
    close: "18:00"
  tuesday:
    open: "09:00"
    close: "18:00"
  wednesday:
    open: "09:00"
    close: "18:00"
  thursday:
    open: "09:00"
    close: "20:00"   # Late hours on Thursday
  friday:
    open: "09:00"
    close: "16:00"   # Early close Friday
  saturday:
    open: "10:00"
    close: "14:00"   # Half day Saturday
  sunday: "closed"
```

---

### after_hours_message

Message the receptionist delivers when the business is closed.

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `after_hours_message` | string | Yes | What the receptionist should say (or know to say) when a call comes in outside business hours. |

**Tips**:
- Include the regular business hours so the caller knows when to call back.
- Mention emergency alternatives if applicable (911, emergency line).
- Offer to take a message.

```yaml
after_hours_message: |
  Our office is currently closed. Our regular hours are Monday through
  Friday from 9 AM to 6 PM, and Saturday from 10 AM to 2 PM. If you need
  immediate legal assistance, please call the State Bar referral line at
  1-800-555-0199. Otherwise, I'd be happy to take a message and have
  someone return your call on the next business day.
```

---

### routing

Departments or individuals that callers can be transferred to.

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `routing` | list | Yes | Array of routing entries. Can be empty `[]` if no transfers are available. |

Each routing entry:

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `name` | string | Yes | Department or person name (used for matching transfer requests). |
| `number` | string | Yes | Phone number to transfer to (E.164 format recommended). |
| `description` | string | Yes | What this department/person handles. Used in the system prompt to help the AI route correctly. |

**Matching behavior**: When a caller requests a transfer, the `transfer_call` tool performs a case-insensitive match against routing entry names.

```yaml
routing:
  - name: "Sales"
    number: "+15551000001"
    description: "New customer inquiries, pricing, and service packages"
  - name: "Support"
    number: "+15551000002"
    description: "Technical support for existing customers"
  - name: "Dr. Martinez"
    number: "+15551000003"
    description: "Direct line for Dr. Martinez's patients"
```

**No routing available**: If the business does not support call transfers, use an empty list:

```yaml
routing: []
```

---

### faqs

Frequently asked questions and their answers.

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `faqs` | list | Yes | Array of FAQ entries. Can be empty `[]`. |

Each FAQ entry:

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `question` | string | Yes | The question as it might be asked. Used for substring matching and as context in the system prompt. |
| `answer` | string | Yes | The answer to provide. Should be conversational (this is spoken aloud, not read). |

**Matching behavior**: The `lookup_faq` tool performs case-insensitive substring matching against the question field. If no match is found, it returns a neutral message that tells the LLM to use its system prompt knowledge instead.

**Important**: FAQs are also included in the system prompt itself, so the AI has access to them even without explicitly calling the `lookup_faq` tool. The tool provides a structured lookup mechanism that reinforces accuracy.

```yaml
faqs:
  - question: "What insurance do you accept?"
    answer: "We accept most major insurance plans including Blue Cross, Aetna, Cigna, and United Healthcare. We can verify your specific coverage when you schedule an appointment."

  - question: "How long is a typical consultation?"
    answer: "An initial consultation usually takes about 30 to 45 minutes. Follow-up appointments are typically 15 to 20 minutes."

  - question: "Is there parking available?"
    answer: "Yes, we have free parking in the lot behind our building. There's also metered street parking on Main Street."

  - question: "Do you offer payment plans?"
    answer: "Yes, we offer flexible payment plans for treatments over $500. Our billing department can set that up for you."
```

---

### messages

`messages.channels` is a list of independent delivery destinations. Each
caller message produced by the `take_message` tool fans out to every
configured channel.

```yaml
messages:
  channels:
    - type: "file"
      file_path: "./messages/acme-dental/"
    - type: "email"
      to: ["owner@example.com", "back-office@example.com"]
      include_transcript: true
      include_recording_link: true
    - type: "webhook"
      url: "https://your-app.example.com/api/messages"
      headers:
        Authorization: "Bearer ${SLACK_TOKEN}"
```

#### Dispatch behavior

Within one `dispatch_message` call the dispatcher picks one channel to await
synchronously and runs the rest as background tasks. Preference order is
**file > webhook > email**. The synchronous channel's success is what the
caller-facing tool confirms with "saved"; failures of background channels are
recorded under `.failures/` for later replay.

The `take_message` tool deliberately skips the email channel mid-call (it
passes `skip_email_channel=True` to the dispatcher). The lifecycle queues
the email and fires it at call-end with the freshly-written transcript path,
so the full conversation can be attached to the email. File and webhook
channels still fire mid-call.

When `email.triggers.on_call_end` is **false** (legacy mode), the deferred
message email fires at call-end when `triggers.on_message` is true; a booking
email fires when `triggers.on_booking` is true and an appointment was booked;
an intake email fires whenever a pending submission exists.

When `email.triggers.on_call_end` is **true** (consolidated mode), exactly one
staff email is produced per call. The lifecycle generates an optional AI Summary
(wall-clock-capped, never-raises — see [`email.summary`](#emailsummary)), then
fires a single call-end email that absorbs all pending `take_message` entries,
the intake submission, booking details, DTMF events, and the transcript as a
`.txt` attachment. The separate per-message, per-intake, and per-booking emails
are suppressed regardless of the other trigger flags.

#### Channel: `type: "file"`

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `type` | const `"file"` | Yes | Discriminator. |
| `file_path` | string | Yes | Directory where each message is written as a JSON file. The directory is created if it doesn't exist. |

File naming: `message_YYYYMMDD_HHMMSS_ffffff.json`. The JSON shape:

```json
{
  "caller_name": "Jane Doe",
  "callback_number": "+15551234567",
  "message": "I need to reschedule my appointment for next Tuesday.",
  "business_name": "Acme Dental",
  "timestamp": "2026-03-02T14:30:25.123456+00:00"
}
```

#### Channel: `type: "email"`

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `type` | const `"email"` | Yes | — | Discriminator. |
| `to` | list[string] | Yes | — | One or more recipient addresses. |
| `include_transcript` | bool | No | `true` | When true and a markdown transcript exists, the transcript is attached as `transcript_<call_id>.txt` to every email this channel sends (message email + call-end email + booking email + intake email). The email body shows the attachment filename and the on-disk transcript path instead of embedding the conversation inline. |
| `include_recording_link` | bool | No | `true` | When true and the call has a recording artifact, the recording URL/path is rendered. Set false for tenants who don't want bucket links in mail. |

The email channel also requires the top-level `email:` block, which holds the
sender configuration and trigger flags. See [`email`](#email) below.

#### Channel: `type: "webhook"`

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `type` | const `"webhook"` | Yes | Discriminator. |
| `url` | string | Yes | Public HTTP(S) endpoint to POST the message JSON. Must use `http://` or `https://`; other schemes, localhost, loopback, private, and link-local hosts are rejected at config load. |
| `headers` | dict[string, string] | No | Optional headers added to the POST request. Supports `${VAR}` env-var interpolation. |

The webhook channel sends a JSON POST with the same Message shape shown
under the file channel. Retries follow `WebhookChannel`'s retry policy
(exponential backoff with jitter); persistent failures land in `.failures/`.

---

### email

Top-level email configuration consumed by any `messages.channels[type=email]`
entry and by the call-end / booking email triggers. Omit the whole block if
your config has no email channels and no email triggers.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `from` | string | Yes | — | RFC 5322 From address; typically `"Friendly Name <noreply@example.com>"`. |
| `sender.type` | enum `"smtp"` \| `"resend"` | Yes | — | Backend that actually sends. |
| `sender.smtp` | object | Conditional | — | Required when `sender.type=smtp`. |
| `sender.smtp.host` | string | Yes | — | SMTP server hostname, e.g. `smtp.gmail.com`. |
| `sender.smtp.port` | int | No | `587` | Typically 587 (STARTTLS) or 465 (TLS). |
| `sender.smtp.username` | string | Yes | — | Login username, often the same as the From address. |
| `sender.smtp.password` | string | Yes | — | Password / app password. Use `${VAR}` interpolation; do not paste secrets into YAML. |
| `sender.smtp.use_tls` | bool | No | `true` | STARTTLS on; set false only for self-hosted relays you control. |
| `sender.resend` | object | Conditional | — | Required when `sender.type=resend`. |
| `sender.resend.api_key` | string | Yes | — | Resend API key, typically `${VAR}` interpolated. |
| `triggers.on_message` | bool | No | `true` | When `on_call_end` is **false** (legacy mode): fire a separate email per `take_message` invocation, deferred to call-end so the transcript can be attached. When `on_call_end` is **true** (consolidated mode): `take_message` content rides in the call-end email regardless of this flag — `on_message` only gates whether a *separate* per-message email fires, and it is suppressed in consolidated mode. |
| `triggers.on_call_end` | bool | No | `false` | When **true**, enables consolidated mode: exactly **one** staff email is produced per call. This single email absorbs all content — captured messages, intake submission (final or partial), booking details, packet records, DTMF events, optional AI Summary, and the transcript attachment. The separate per-message, per-intake, and per-booking emails are suppressed. When **false** (default), legacy mode: the separate message, intake, and booking emails fire independently based on their own trigger flags. |
| `triggers.on_booking` | bool | No | `false` | Fire an email when `book_appointment` succeeds (requires `calendar` configured). |
| `summary` | object | No | see defaults | AI-generated call summary settings. See the [`email.summary`](#emailsummary) subsection below. |

#### SMTP example (Gmail app password)

```yaml
email:
  from: "Receptionist <noreply@acme-dental.example.com>"
  sender:
    type: "smtp"
    smtp:
      host: "smtp.gmail.com"
      port: 587
      username: "noreply@acme-dental.example.com"
      password: ${ACME_DENTAL_SMTP_PASSWORD}
      use_tls: true
  triggers:
    on_message: true
    on_call_end: true
    on_booking: false
```

#### Resend example

```yaml
email:
  from: "Receptionist <noreply@acme-dental.example.com>"
  sender:
    type: "resend"
    resend:
      api_key: ${ACME_DENTAL_RESEND_API_KEY}
  triggers:
    on_message: true
    on_call_end: true
```

#### `email.summary`

Controls the AI-generated call summary that appears in the call-end email. The block is optional; defaults produce a reasonable out-of-the-box experience.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `enabled` | bool | `true` | Master switch. When `false`, the Summary section is omitted from call-end emails. |
| `model` | string | `"gpt-6-luna"` | OpenAI chat-completion model used to generate the summary. Tenant-overridable (e.g. `gpt-5.5` for higher quality). Must be non-empty. OpenAI retires models; a retired one returns HTTP 404 and the email is sent without a summary. |
| `reasoning_effort` | string or null | `"medium"` | Passed as the `reasoning_effort` parameter to the chat-completion call. Set to `null` for models that reject the parameter (e.g. the gpt-4o family). |
| `api_key_env` | string | `"OPENAI_API_KEY"` | Name of the environment variable holding the OpenAI API key used for summary generation. |
| `timeout_seconds` | float | `20.0` | Wall-clock cap on the summary API call — the await is cancelled and the email sends without a Summary section if this deadline is exceeded. Must be greater than 0. |
| `max_transcript_chars` | int | `24000` | Maximum characters of transcript text passed to the model. Longer transcripts are truncated to this limit before summarization. Must be greater than 0. |

**Degradation behavior:** when `enabled` is `true` but the API key env var is missing, or the API call fails (timeout, model error), the call-end email is sent without a Summary section. The Go summarizer does not log a warning for this. The email is never suppressed due to a summary failure.

```yaml
email:
  from: "Receptionist <noreply@acme-dental.example.com>"
  sender:
    type: "resend"
    resend:
      api_key: ${ACME_DENTAL_RESEND_API_KEY}
  summary:
    enabled: true
    model: "gpt-5.5"
    reasoning_effort: null
    timeout_seconds: 30.0
```

---

### model_check

Optional. Settings for the daily `aireceptionist model-check` run. The
check needs a timer; see [Daily model check](deployment-guide.md#daily-model-check).

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `alert_to` | list of strings | `[]` | Who gets the alerts. Use whoever maintains the system. Requires the top-level `email` block. Empty means results are only logged. |
| `warn_days` | int | `90` | Start warning this many days before OpenAI's published shutdown date. |
| `auto_replace` | bool | `true` | When a configured model is gone, or shuts down within a day, use the newest model in the same family that passes a live test. `false` only alerts. |

```yaml
model_check:
  alert_to:
    - "it@example.com"
```

---

### recording

Optional. When enabled, calls are recorded via LiveKit Egress and the URL
(or local path) is attached to the call-end email and transcript metadata.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `enabled` | bool | Yes | — | Master switch. Omit `recording:` entirely OR set false to disable. |
| `storage.type` | enum `"local"` \| `"s3"` | Yes | — | Where the recording file lands. **LiveKit Cloud rejects `local`** — use `s3` (or a self-hosted LiveKit). |
| `storage.local.path` | string | Conditional | — | Required when `storage.type=local`. Directory the recording WAV/OGG is written to. Self-hosted LiveKit only. |
| `storage.s3.bucket` | string | Conditional | — | Required when `storage.type=s3`. |
| `storage.s3.region` | string | Conditional | — | AWS region or equivalent. |
| `storage.s3.endpoint_url` | string | No | omitted | S3-compatible endpoint for R2 / B2 / MinIO. Leave unset for AWS S3. |
| `consent_preamble.enabled` | bool | No | `false` | When true, the agent speaks `consent_preamble.text` before the greeting. Two-party-consent jurisdictions usually need this on. |
| `consent_preamble.text` | string | Conditional | — | Required when `consent_preamble.enabled=true`. |

AWS credentials for S3 storage are read from process environment
(`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_DEFAULT_REGION`) as
LiveKit Egress expects.

```yaml
recording:
  enabled: true
  storage:
    type: "s3"
    s3:
      bucket: "acme-recordings"
      region: "us-east-1"
  consent_preamble:
    enabled: true
    text: "This call may be recorded for quality and training."
```

---

### transcripts

Per-call JSON (source of truth) and Markdown (human-readable) transcripts.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `enabled` | bool | Yes | — | Master switch. |
| `storage.type` | const `"local"` | Yes | — | Only local-disk storage today. |
| `storage.path` | string | Yes | — | Directory both formats are written to. |
| `formats` | list[enum] | No | `["json", "markdown"]` | Subset of `["json", "markdown"]`. The Markdown format is what the email channel attaches as `transcript_<call_id>.txt`. |

```yaml
transcripts:
  enabled: true
  storage:
    type: "local"
    path: "./transcripts/acme-dental/"
  formats: ["json", "markdown"]
```

---

### retention

Optional. Background sweeper deletes recordings, transcripts, and messages
older than the configured number of days. Run the sweeper via
`aireceptionist retention sweep [--dry-run] [--business <slug>]`.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `recordings_days` | int | `90` | Days to keep recording files. `0` keeps forever. |
| `transcripts_days` | int | `90` | Days to keep transcript JSON+Markdown. `0` keeps forever. |
| `messages_days` | int | `0` | Days to keep message JSON files. `0` keeps forever (the typical default — voicemail-style intake is usually retained indefinitely). |

`.failures/` directories are skipped by the sweeper so failed-delivery
records aren't lost while you triage them.

```yaml
retention:
  recordings_days: 90
  transcripts_days: 90
  messages_days: 0
```

---

### sip

Per-business SIP transfer behavior. The whole section is optional;
omitting it gets the default (`tel:{number}`) which works for Twilio,
Telnyx, and most BYOC SIP trunks.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `transfer_uri_template` | string | No | `"tel:{number}"` | URI format string used by `transfer_call`. Must contain the literal `{number}` placeholder. |

**When to override the default:**

- **Asterisk classic `sip.conf` (chan_sip)** rejects tel-URIs. Use
  `sip:{number}` for transfers to local DIDs, or
  `sip:{number}@your-pbx.example.com` for transfers to a remote PBX.
- **Other custom SIP gateways** that need a specific URI form.

The agent substitutes the `routing.*.number` value into `{number}` at
runtime. The validator rejects templates that don't contain `{number}`
(would otherwise silently dial the literal template string).

**Example (Asterisk):**

```yaml
sip:
  transfer_uri_template: "sip:{number}"
```

---

### intakes

Structured new-client intake by phone. Riley walks the caller through a
configurable question script per case type, persists each answer
incrementally, and emails the completed submission at call-end. The whole
section is optional; omitting it disables the intake feature entirely.

For setup steps, Spanish-language handling, and operational guidance see
the [Intake Setup](intakes-setup.md) guide.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `enabled` | bool | No | `false` | Master switch. When `false`, the intake tools are unavailable and the INTAKES prompt section is omitted. |
| `preamble_en` | string | No | `""` | English-language disclosure Riley speaks before starting questions (e.g. "this takes 15-20 minutes, do you have time now?"). |
| `preamble_es` | string | No | `null` | Spanish preamble. If omitted, Riley translates `preamble_en` at call time. |
| `submission.file_path` | string | Yes | — | Directory where partial and final intake JSONs are written. |
| `case_types[*].key` | string | Yes | — | Canonical identifier passed to `record_intake_answer(case_type=...)`. Stable across question rewording. |
| `case_types[*].display_name` | string | Yes | — | Human-readable label used in the intake email subject. |
| `case_types[*].display_name_es` | string | No | `null` | Spanish display name. |
| `case_types[*].google_form_id` | string | No | `null` | Accepted for compatibility; Go does not use this field and has no sync CLI. |
| `case_types[*].questions[*].key` | string | Yes | — | Canonical field name (e.g. `employer`, `accident_date`). Unique within a case type. |
| `case_types[*].questions[*].prompt_en` | string | Yes | — | The English question Riley reads verbatim. |
| `case_types[*].questions[*].prompt_es` | string | No | `null` | Spanish translation. |
| `case_types[*].questions[*].required` | bool | No | `true` | If `false`, Riley may skip the question if the caller declines. |
| `case_types[*].questions[*].validation` | `text`/`phone`/`email`/`date`/`yes_no` | No | `"text"` | Advisory shape hint. Influences prompt phrasing. |
| `case_types[*].questions[*].critical` | bool | No | `false` | If `true`, Riley verifies the answer and waits for explicit confirmation. Phone numbers, SSNs, and email addresses are read back digit-by-digit or character-by-character; names/dates are repeated naturally. |
| `case_types[*].questions[*].input` | `voice`/`dtmf` | No | `"voice"` | How the caller provides this answer. `voice` (default) = spoken, existing behavior. `dtmf` = caller types digits on their keypad — use for phone numbers and SSNs that the Realtime model mis-hears. Setting `input: dtmf` auto-enables the DTMF capture listener even when no `dtmf` menu block is configured. |
| `case_types[*].questions[*].dtmf_length` | int or `null` | No | `null` | Expected digit count for `input: dtmf` questions. When set, keypad capture auto-completes at this length (no `#` needed). When `null`, the caller presses `#` to submit. Must be a positive integer; requires `input: dtmf`. |

**Validation rules:**

- At least one case type required when the block is present.
- At least one question required per case type.
- `case_types[*].key` must be unique across case types.
- `questions[*].key` must be unique within each case type.

**Example:**

```yaml
intakes:
  enabled: true
  preamble_en: "This intake takes 15-20 minutes. Do you have time now?"
  preamble_es: "Esta entrevista toma 15-20 minutos. ¿Tiene tiempo ahora?"
  submission:
    file_path: "./messages/<slug>/intakes/"
  case_types:
    - key: workers_comp
      display_name: "Workers' Compensation"
      display_name_es: "Compensación por accidentes laborales"
      questions:
        - key: caller_full_name
          prompt_en: "Your full legal name?"
          prompt_es: "¿Su nombre legal completo?"
          required: true
          critical: true
          validation: text
```

---

### info_packets

Optional email information packets sent directly to a caller after explicit
permission. Packet content is fully configured in YAML; Riley must not invent
or rewrite packet text. V1 supports email only, configured text and links only,
and no attachments or PDFs.

`info_packets.enabled: true` requires the top-level `email:` sender block. The
caller destination address is supplied at call time after Riley asks
permission; the send itself is gated by a two-step confirmation — the first
`send_info_packet` call returns the parsed address for letter-by-letter
read-back, and the email is sent only on a second call with
`destination_confirmed=true` and a matching address.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `enabled` | bool | No | `false` | Master switch. When false or omitted, `send_info_packet` refuses to send and tells Riley the office will follow up. |
| `default_packet` | string | No | `null` | Optional packet key Riley should prefer when the caller asks for a general packet. Must match a configured packet key. |
| `packets[*].key` | string | Yes | - | Safe packet identifier passed to `send_info_packet(packet_key=...)`. Must match `^[a-zA-Z0-9_-]+$`. |
| `packets[*].display_name` | string | Yes | - | Human-readable packet label used in prompts and call-end summaries. |
| `packets[*].email_subject` | string | Yes | - | Subject line for the caller-facing packet email. Newlines are normalized before sending. |
| `packets[*].email_body` | string | Yes | - | Pre-approved body text. The model does not generate this content. |
| `packets[*].links[*].label` | string | Yes | - | Display label for a configured link. |
| `packets[*].links[*].url` | string | Yes | - | HTTP/HTTPS URL only. Other schemes are rejected at config load. |

**Example:**

```yaml
info_packets:
  enabled: true
  default_packet: office_overview
  packets:
    - key: office_overview
      display_name: "Office Overview"
      email_subject: "Information from Acme Dental"
      email_body: |
        Thank you for speaking with Acme Dental.

        Our office will review your information and follow up during business hours.
      links:
        - label: "Website"
          url: "https://example.com"
```

---

### dtmf

Optional inbound DTMF auto-attendant (issue #16). When enabled, caller keypad
presses are handled deterministically by the agent runtime — they do **not**
go through the LLM. Each digit maps to one action: transfer to a routing entry,
take a message, end the call, or repeat the menu. Transfers reuse the same SIP
transfer path as the voice `transfer_call` tool, so an `agent.mode: intake_only`
line refuses keypad transfers exactly as it refuses spoken ones.

Rapid duplicate presses of the same digit are debounced (1.5s window), and a
press that arrives while another keypad action is still running is suppressed.
Every press — acted on or not — is recorded in call metadata and rendered in
the call-end summary email's "Keypad actions" section.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `enabled` | bool | No | `false` | Master switch. When false or omitted, keypad presses are ignored. |
| `menu_announcement_en` | string | No | `null` | English menu Riley speaks once after the greeting. When omitted, DTMF still works but no menu is announced. Required if any digit uses `action: repeat_menu`. |
| `menu_announcement_es` | string | No | `null` | Spanish menu text (reserved for localized announcements). |
| `digits` | map | No | `{}` | Map of keypad key → action. Keys must be one of `0`–`9`, `*`, `#` (quote them in YAML). |
| `digits[*].action` | enum | Yes | - | One of `transfer`, `take_message`, `end_call`, `repeat_menu`. |
| `digits[*].routing` | string | Conditional | `null` | Required when `action: transfer`. Must match a `routing[*].name` entry. |
| `digits[*].acknowledgment_en` | string | Yes | - | Short line Riley speaks (verbatim) when the digit is pressed. |
| `digits[*].acknowledgment_es` | string | No | `null` | Spanish acknowledgment (reserved). |

**Example:**

```yaml
dtmf:
  enabled: true
  menu_announcement_en: "Press 1 for the front desk, 0 to leave a message, or 9 to hang up."
  digits:
    "1":
      action: transfer
      routing: "Front Desk"
      acknowledgment_en: "Transferring you to the front desk now."
    "0":
      action: take_message
      acknowledgment_en: "Sure, I can take a message."
    "9":
      action: end_call
      acknowledgment_en: "Thanks for calling. Goodbye."
    "*":
      action: repeat_menu
      acknowledgment_en: "Here are the options again."
```

---

## Validation Rules

The following validation rules are enforced by `internal/config`. Run `aireceptionist config check` to see errors and warnings:

| Rule | Field(s) | Error |
|------|----------|-------|
| Required fields present | business.name, business.type, business.timezone, greeting, personality, after_hours_message, messages.channels | Required field error |
| Type mismatch | All typed fields | `config decode error` |
| HH:MM format | hours.*.open, hours.*.close | Custom validation error |
| Valid day values | hours.* | Must be DayHours object or "closed" |
| All 7 days present | hours | Not enforced by Go; define all seven days explicitly |
| Channel type valid | messages.channels[*].type | Must be one of `"file"`, `"email"`, `"webhook"` |
| Email channel requires top-level email config | email | `email channel or on_call_end/on_booking trigger is configured but no top-level email section is present` |
| SMTP/Resend config matches sender.type | email.sender | `email.sender.smtp required when type is 'smtp'` etc. |
| Webhook URL scheme | messages.channels[type=webhook].url | Must be `http://` or `https://`; other schemes rejected |
| Webhook host safety | messages.channels[type=webhook].url | URL must have a host; loopback, private and link-local IP addresses produce a warning (upstream rejected these hosts) |
| Unknown config keys | All config sections | Ignored by the Go loader; upstream rejected them. Check spelling against this reference |
| Calendar booking window | calendar.booking_window_days | Must be 1-90 days |
| Recording S3 requires bucket | recording.storage.s3 | Bucket required when `storage.type=s3`; set a region as well |
| Consent preamble text required when enabled | recording.consent_preamble | Cross-field validation error |
| Transfer URI template contains `{number}` | sip.transfer_uri_template | Must contain literal `{number}` placeholder |
| Non-empty strings | routing[*].name, routing[*].number | Rejected when either is empty |
| Config slug | Runtime slug | Only the base name is used; use letters, digits, hyphens and underscores |
| `${VAR}` env-var interpolation | Any string value | Variable must exist in the process env at load time; placeholders must use uppercase/underscore env-var names |
| Intake case type uniqueness | intakes.case_types[*].key | Must be unique across case types |
| Intake question uniqueness | intakes.case_types[*].questions[*].key | Must be unique within each case type |
| Intake case types | intakes.case_types | Define at least one case type when intakes are enabled; Go requires a key and display name for each |
| Intake questions | intakes.case_types[*].questions | Each question needs a key and prompt text |
| Agent mode | agent.mode | Must be `"receptionist"` or `"intake_only"` |
| Info packet keys | info_packets.packets[*].key | Must match `^[a-zA-Z0-9_-]+$` and be unique |
| Info packet links | info_packets.packets[*].links[*].url | Must be `http://` or `https://` |
| Enabled info packets require email | info_packets + email | `info_packets.enabled` requires top-level `email:` config |
| Info packet default key | info_packets.default_packet | Must match a configured packet key |
| DTMF digit keys | dtmf.digits | Keys must be one of `0`-`9`, `*`, `#` |
| DTMF transfer routing | dtmf.digits[*].routing | Required for `action: transfer` and must match an existing `routing[*].name` |
| DTMF repeat_menu requires menu | dtmf.menu_announcement_en | Required when any digit uses `action: repeat_menu` |

---

## Loading Behavior

### For Each Call

1. `selectConfig` in `cmd/aireceptionist` reads job metadata for a `"config"` key.
2. If it is absent or empty, the agent uses `RECEPTIONIST_CONFIG` (from the environment, `.env`, or `receptionist_config` in the app config file).
3. If neither is set, the agent uses the first `.yaml` file (alphabetically) in the business config directory.
4. A selected name is reduced to its base name, given a `.yaml` suffix if needed, and located inside the business config directory.
5. `config.Load` reads the file, expands `${VAR}` references, decodes the YAML into `config.BusinessConfig`, applies defaults and validates it.
6. Any load error fails that call and is logged as `config load failed`; the worker process keeps running.

### Parsing a YAML String

Use `config.Parse` to load configuration from YAML bytes (useful for testing or dynamic config sources), or `config.Load` to read a file. `internal/config` can only be imported from within this repository.

```go
package main

import (
	"fmt"
	"log"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
)

func main() {
	cfg, err := config.Load("configs/businesses/example-dental.yaml")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(cfg.Business.Name, cfg.Business.Timezone)
}
```

Save this as `cmd/printconfig/main.go` and run `go run ./cmd/printconfig` from the repository root.

---

## Tips and Best Practices

### Writing Effective Greetings

- Keep under 30 words.
- Always include the business name.
- End with an open-ended question ("How can I help you?").
- Avoid "press 1 for..." language. This is a conversational AI, not an IVR.

### Writing Effective Personalities

- Be specific about tone: "warm and professional" is better than "nice."
- Include behavioral boundaries: "never offer legal advice" or "don't diagnose conditions."
- Mention speaking pace if important for your audience.
- Include industry-specific guidance about what to say and what to avoid.

### Writing Effective FAQs

- Write questions the way callers actually ask them, not formal versions.
- Write answers that sound natural when spoken aloud.
- Keep answers under 3 sentences. The AI can elaborate if asked.
- Cover your top 10-15 most common questions.
- Don't duplicate information that's already in the hours or routing config.

### Choosing a Timezone

- Use the IANA timezone identifier for the business's physical location.
- Do not use abbreviations like "EST" or "PST" — these are ambiguous and do not handle daylight saving time correctly.
- Use `America/New_York` (not `US/Eastern`), `America/Los_Angeles` (not `US/Pacific`), etc.

### Routing Numbers

- Use E.164 format: `+1XXXXXXXXXX` for US numbers.
- Ensure the numbers are reachable from your SIP trunk provider.
- Test each routing number to confirm transfers work before going live.

### Message File Paths

- Use a relative path like `./messages/<slug>/` — it will be relative to the process working directory.
- The directory is created on first write; the process just needs write permissions on the parent.
- For multi-business deployments, use per-business directories: `./messages/acme-dental/`, `./messages/smith-law/`, etc.

### Where to put secrets

- `.env` file in the project root (gitignored) is the canonical home for
  passwords, API keys, and OAuth tokens that the YAML references via
  `${VAR}` interpolation. `.env.example` is safe to commit; it lists the
  variable *names* but never values.
- Per-business Google Calendar OAuth token files live under `/secrets/`, which is gitignored, for example `secrets/<slug>/google-calendar-oauth.json`.
- Tenant-specific YAML files live at `configs/businesses/<slug>.yaml`. The Go
  repository tracks only the `example-*.yaml` examples, but unlike upstream it
  does not automatically ignore other business YAML files. Ignore them yourself
  before committing.

---

_Adapted from [kirklandsig/AIReceptionist](https://github.com/kirklandsig/AIReceptionist) (AGPL-3.0) at `af66c9f`; modified for the Go port._
