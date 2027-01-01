# Troubleshooting

This document covers common issues encountered when setting up, configuring, and running AI Receptionist, along with their solutions.

---

## Table of Contents

- [Configuration Errors](#configuration-errors)
- [Connection Issues](#connection-issues)
- [SIP and Call Issues](#sip-and-call-issues)
- [Audio Quality Issues](#audio-quality-issues)
- [Agent Behavior Issues](#agent-behavior-issues)
- [Message Delivery Issues](#message-delivery-issues)
- [Performance Issues](#performance-issues)
- [Development and Testing Issues](#development-and-testing-issues)
- [Getting Help](#getting-help)

---

## Configuration Errors

### Required field or `config decode error`

**Symptom**: `aireceptionist config check` fails, or a call fails with `config load failed` and a validation or `config decode error` message.

**Cause**: A required field is missing from your YAML configuration file, or a field has the wrong type.

**Solution**:
1. Compare your config against the [Configuration Reference](configuration-reference.md).
2. Verify all required fields are present: `business`, `voice`, `greeting`, `personality`, `hours`, `after_hours_message`, `routing`, `faqs`, `messages`.
3. Check YAML formatting — indentation matters. Use spaces, not tabs.

```yaml
# Wrong (tab indentation)
business:
	name: "My Business"    # TAB character - will cause errors

# Correct (space indentation)
business:
  name: "My Business"      # Two spaces
```

### `yaml parse error`

**Symptom**: Loading the configuration fails with `yaml parse error` or
`config decode error` followed by a line number. Run
`aireceptionist config check <file>` to see the error.

**Cause**: A top-level section (e.g. `sip:`, `recording:`, `calendar:`)
has a leading space, so YAML reads it as nested under the previous block.
Most commonly this happens when uncommenting a `# section:` example block
by removing only the `#` and leaving the trailing space.

```yaml
# Wrong — one leading space, parser sees this as nested under `messages:`
 sip:
  transfer_uri_template: "sip:{number}"

# Correct — column 0
sip:
  transfer_uri_template: "sip:{number}"
```

**Solution**: When uncommenting an example block, remove BOTH the leading
`#` AND the space that follows it.

### "Time must be in HH:MM 24-hour format" on hours fields

**Symptom**: Validation error mentioning `open` or `close` time fields.

**Cause**: Time values are not in `HH:MM` 24-hour format.

**Solution**: Use the correct format with leading zeros:

```yaml
# Wrong
hours:
  monday:
    open: "8:00"     # Missing leading zero
    close: "5:00 PM" # 12-hour format with AM/PM

# Correct
hours:
  monday:
    open: "08:00"    # Leading zero
    close: "17:00"   # 24-hour format
```

### Message channel validation error

**Symptom**: Error about a message channel, webhook URL, or missing email config.

**Cause**: `messages.channels` uses a typed list. Each channel needs the fields for its `type`; email channels also require the top-level `email:` sender block.

**Solution**: Use the current channels schema:

```yaml
messages:
  channels:
    - type: "file"
      file_path: "messages/"

messages:
  channels:
    - type: "webhook"
      url: "https://your-app.com/api/messages"
```

### "closed" day not recognized

**Symptom**: Validation error on a day that should be marked as closed.

**Cause**: The string "closed" must be lowercase and a plain string, not an object.

**Solution**:

```yaml
# Wrong
hours:
  saturday:
    open: "closed"    # "closed" inside an object

# Wrong
hours:
  saturday: "Closed"  # Capital C

# Correct
hours:
  saturday: "closed"  # Plain lowercase string
```

### Config file not found

**Symptom**: Agent starts but uses the wrong config or reports no config found.

**Cause**: The config slug in job metadata does not match a file in `configs/businesses/`, or the fallback mechanism picked a different file.

**Solution**:
1. Verify the file exists: `ls configs/businesses/`
2. Check the filename matches the slug (without `.yaml` extension).
3. If using job metadata, verify the slug matches: `"config": "my-business"` maps to `configs/businesses/my-business.yaml`.
4. Use slugs that match `^[a-zA-Z0-9_-]+$` — no spaces or special characters.
5. Check `RECEPTIONIST_CONFIG` and `--config-dir`, and start the worker from the repository or deployment directory.
6. Check the worker log for `handling call`, which records the selected config path, or `config load failed`.

---

## Connection Issues

### `livekit worker disconnected; reconnecting`

**Symptom**: Worker logs `livekit worker disconnected; reconnecting` or `room connect failed`, or exits immediately with `LIVEKIT_URL, LIVEKIT_API_KEY and LIVEKIT_API_SECRET are required`.

**Cause**: The LiveKit URL is incorrect, the server is unreachable, or credentials are wrong.

**Solution**:
1. Verify `LIVEKIT_URL` in your `.env` file starts with `wss://`.
2. Check that the URL is correct (no trailing slash, correct hostname).
3. Verify `LIVEKIT_API_KEY` and `LIVEKIT_API_SECRET` are correct.
4. Test connectivity: `curl -I https://your-project.livekit.cloud` (replace `wss://` with `https://` for the HTTP check).
5. Check firewall rules — the agent needs outbound WebSocket access on port 443.

```text
# Common mistakes
LIVEKIT_URL=https://...     # Wrong: should be wss://
LIVEKIT_URL=wss://...cloud/ # Wrong: trailing slash
LIVEKIT_URL=wss://...cloud  # Correct
```

### "Authentication failed" or "Invalid API key"

**Symptom**: Connection established but immediately rejected.

**Cause**: API key or secret is incorrect.

**Solution**:
1. Regenerate your API key pair in the LiveKit dashboard.
2. Copy the new values into `.env` exactly — no extra whitespace.
3. Restart the agent.
4. Verify `.env` is in the worker's working directory. Variables already set in the process environment take precedence over `.env`.

### OpenAI Realtime auth errors

**Symptom**: Agent connects to LiveKit but fails when a call arrives, with OpenAI authentication errors in logs. Examples include `401`, `Invalid bearer token`, `insufficient_scope`, or a missing env-var error from `voice.auth`.

**Cause**: The configured Realtime auth source is missing, expired, or does not have access to the selected Realtime model.

**Solution**:
1. If `voice.auth` is omitted, verify `OPENAI_API_KEY` in `.env` starts with `sk-`.
2. If using `voice.auth.type: "api_key"`, verify the configured `env` var exists in the agent process.
3. If using `voice.auth.type: "oauth_codex"`, change it to `api_key`. Codex sign-in is not ported.
4. If using `voice.auth.type: "oauth_static"`, verify exactly one of `token` or `token_env` is configured and that the token is current.
5. Confirm the account behind the bearer has Realtime model access and billing/plan access for `voice.model`.
6. For API-key auth, test a bearer manually: `curl https://api.openai.com/v1/models -H "Authorization: Bearer $OPENAI_API_KEY"`

### Migrated configuration still uses Codex sign-in

**Symptom**: `aireceptionist config check` warns that `voice.auth.type oauth_codex is deprecated`.

**Cause**: The upstream ChatGPT/Codex sign-in path is not ported. See [PARITY.md](../PARITY.md).

**Solution**: Set `voice.auth.type: api_key` and provide the API key through the environment variable named by `voice.auth.env` (default `OPENAI_API_KEY`).

### `realtime session closed` after the call ends

**Symptom**: The log shows `realtime session closed` around the end of a call.

**Solution**: Check the transcript and call metadata first. If the call completed and its artifacts were written, a message recorded while the model connection was closing does not by itself indicate a failed call. If calls fail consistently, look at `call ended with error` and `job failed` for the underlying error.

### Missing email after an agent-ended call

**Symptom**: The transcript/message file exists, but the deferred message email
or call-end email does not arrive after the agent called `end_call`.

**Cause**: The email sender could not be created, the email failed to send, or
the worker was killed before finalization completed.

**Solution**:
1. Check the worker log for `email sender`, `call-end email failed` and `background dispatch failed`.
2. List failed message deliveries with `aireceptionist messages list-failures`.
3. Check `email.triggers` in the business YAML.
4. Stop a background worker with `aireceptionist stop`, which drains running calls. Use `stop --force` only if the worker does not exit; it can interrupt finalization.
5. Check `aireceptionist status` or `aireceptionist service status` and confirm only the intended worker is running.

---

## SIP and Call Issues

### Calls not reaching the agent

**Symptom**: Phone rings, but the AI receptionist never picks up. Calls go to voicemail or fail.

**Cause**: SIP trunk misconfiguration — calls are not being routed from the SIP provider to LiveKit.

**Solution**:
1. Verify your SIP trunk is configured in LiveKit (Cloud dashboard or server config).
2. Check the SIP dispatch rule has `roomConfig.agents[].agentName` matching `RECEPTIONIST_AGENT_NAME` on the running worker. The default is `receptionist`; use `RECEPTIONIST_AGENT_NAME=""` only for local wildcard/dev dispatch.
3. Verify your SIP provider (Twilio/Telnyx) is sending calls to the correct LiveKit SIP endpoint.
4. Check SIP trunk provider logs for failed connection attempts.
5. Ensure the agent is running and connected to LiveKit when the call arrives.

### First call after idle just rings; a later call connects

**Symptom**: The first one to three calls after the worker has been idle ring
without pickup (the SIP provider reports `no-answer`), but a call placed a
short time later connects normally.

**Cause**: Cold start. The worker connects to the LiveKit room when a job is
assigned. Establishing that connection can take noticeably longer because DNS/TLS
to the LiveKit host is cold and the signaling connection has to be established
from scratch. If that delay
exceeds your SIP provider's origination timeout (Twilio Elastic SIP Trunking
is ~12 seconds), the provider gives up before the agent answers.

**Solution**:
1. Check the worker log for `job assigned`, `handling call` and `room connect failed` to see how far the call progressed. The Go worker does not perform a separate signaling warmup.
2. Add a second origination URL on your SIP trunk at a higher priority number
   (tried after the primary) pointing at the same LiveKit SIP target. The
   provider then fails over and re-attempts within the same call, widening the
   effective answer window.
3. The most reliable fix is to run the worker on a persistent host in (or near)
   your LiveKit project's region rather than a laptop, which eliminates
   network-path latency and keeps the worker continuously warm.

### Agent answers but caller hears silence

**Symptom**: Call connects, but no greeting is played and the caller hears nothing.

**Cause**: Audio pipeline issue — typically the OpenAI Realtime session did not start correctly, or there is a media routing problem. The most common variant is the Realtime WebSocket failing to open at all; see the next entry if logs show a `500 ... wss://api.openai.com/v1/realtime` handshake error.

**Solution**:
1. Check agent logs for `call ended with error` followed by `model connect:`, or for `realtime error`. These indicate that the Realtime connection failed or the model reported an error; see the next entry.
2. Verify the OpenAI API key has Realtime API access.
3. Check that the voice ID in your config is valid (see [available voices](configuration-reference.md#voice)).
4. Try a different voice to rule out voice-specific issues.
5. Restart the agent and try again.

### Realtime connection rejected

**Symptom**: Every call connects but the caller hears dead air. The worker is registered, but logs show `call ended with error` with `model connect:`.

**Cause**: The configured credentials are not accepted by the GA Realtime API, or the model is unavailable. OpenAI **sunset the Realtime *Beta* API on 2026-06-03**. The GA Realtime API does not accept ChatGPT/Codex OAuth tokens; it requires a standard OpenAI API key (`sk-...`). Go uses the GA Realtime API.

**Solution**:
1. Obtain a standard OpenAI API key (`sk-...` / `sk-proj-...`) on the account
   that should be billed for Realtime usage (platform.openai.com → API keys).
   Realtime audio is metered by audio tokens; consider a usage limit on the key.
2. Put the key in the worker's environment, e.g. `OPENAI_API_KEY=sk-...` in
   `.env` (gitignored). The worker loads `.env` from its working directory at startup.
3. Set `voice.auth.type: api_key` and `voice.model: gpt-realtime-2.1`.
4. Run `aireceptionist config check` and `aireceptionist model-check --business <slug>`.
5. Restart the worker and place a live test call. Look for `handling call` with no following `call ended with error`.

### Call transfers fail

**Symptom**: Agent says "Let me transfer you..." but the transfer does not happen, or the caller gets disconnected.

**Cause**: SIP transfer is not configured correctly, or the target number is unreachable.

**Solution**:
1. Verify routing numbers in your config are in E.164 format (`+1XXXXXXXXXX`).
2. Check that outbound calling is configured on your SIP trunk (Twilio Termination or Telnyx outbound profile).
3. Verify the target phone numbers are valid and reachable.
4. Check LiveKit logs for SIP REFER/transfer errors.
5. Some SIP trunk configurations require explicit outbound/termination setup separate from inbound/origination.

### DTMF press doesn't trigger anything

**Symptom**: Caller presses a digit; nothing happens.

**Cause**: Several possibilities — DTMF disabled in config, digit not in
the `digits` map, debounce window suppressing a rapid repeat, an earlier
DTMF action still in flight, or the SIP provider does not relay DTMF as
RFC 4733 events to LiveKit.

**Solution**:
1. Confirm `dtmf.enabled: true` in the business YAML.
2. Confirm the pressed digit appears in `dtmf.digits` with an `acknowledgment_en`.
3. Check `dtmf_events` in the call metadata or the keypad events in the call-end email. Status `unmapped`,
   `debounced`, or `suppressed_in_flight` indicates the handler ran but
   chose to skip. Go records these events rather than writing a separate log line for each press.
4. If no keypad events appear at all, verify the SIP provider/PBX is
   forwarding DTMF as RFC 4733 telephone-events. Some trunks default to in-band
   DTMF which LiveKit cannot relay.

### Transfer fails after DTMF press

**Symptom**: Caller presses a transfer digit; Riley says she's transferring
but the call ends up taking a message instead, or stays on the agent.

**Cause**: Either `agent.mode: intake_only` is set (in which case transfer is
refused by design and Riley pivots to take_message), or the SIP transfer API
call failed. Check `dtmf_events` in the call metadata: Go records both cases as
`failed` for the transfer action, whereas upstream used a separate
`refused_intake_only` status for intake-only mode.

**Solution**:
1. Check `agent.mode`. In `intake_only` mode the refusal is intentional. If transfers should be
   allowed on this line, change `agent.mode` to `receptionist`.
2. Otherwise check the agent log for `transfer failed` and
   verify `sip.transfer_uri_template` is correct for your trunk.

### Keypad entry not capturing digits during intake

**Symptom**: When the intake reaches a phone-number or SSN question, the caller
types digits on their keypad but the agent does not capture them — it either
ignores the keystrokes or asks the caller to say the number aloud.

**Cause**: Several possibilities.

**Solution**:
1. **Question not marked `input: dtmf`**: keypad capture only activates when
   the intake question is explicitly set to `input: dtmf` in the YAML. If the
   field is missing or left at the default `voice`, the keypad capture handler never arms for that question and the model never calls
   `await_keypad_entry`. Check the relevant question block in your business
   YAML and add `input: dtmf` (and optionally `dtmf_length: N`).
2. **SIP trunk not forwarding DTMF**: the handler relies on LiveKit surfacing
   keypad events as SIP DTMF data packets. That requires the SIP trunk to send
   RFC 2833 / telephone-event (also called RFC 4733) out-of-band DTMF to
   LiveKit. Trunks configured for in-band DTMF (audio tones) bypass LiveKit's
   event layer entirely. Check your SIP trunk or PBX DTMF mode setting and
   switch it to RFC 2833 / telephone-event. Verify by pressing a digit and
   checking for keypad events in the call metadata — if none appear, the
   trunk is not delivering events.
3. **Non-SIP participant**: DTMF events from non-SIP participants (e.g., a
   browser WebRTC participant in the LiveKit room during development) are
   ignored by design. Keypad capture only acts on events from the resolved
   SIP caller participant.
4. **Model calls voice readback instead of keypad**: if Riley asks the caller
   to say the number aloud rather than type it, the KEYPAD ENTRY section of
   the system prompt is not being generated. That section only appears when at
   least one question has `input: dtmf`. Verify the config has `input: dtmf`
   on the correct question and inspect the generated system prompt as described in
   [Inspecting the Generated System Prompt](development-guide.md#inspecting-the-generated-system-prompt).
   The worker reloads business YAML for every call, so the next call uses the change.

### Agent never hangs up, even after caller leaves the line silent

**Symptom**: After the caller stops talking — or walks away from the
phone — the agent stays on the line indefinitely, racking up SIP and
Realtime usage.

**Cause**: `voice.idle.silence_hangup_enabled` is `false`, the
`away_seconds + silence_grace_seconds` total is too long for the
business's tolerance, or the SIP trunk sends comfort noise that repeatedly
triggers speech detection. Unlike upstream, Go does not use LiveKit's
`user_state`; it derives "away" from caller speech and keypad input
(see [DECISIONS.md](../DECISIONS.md) #8).

**Solution**:
1. Confirm `voice.idle.silence_hangup_enabled: true` in the business YAML
   (default is true; explicit `false` disables the path).
2. Tune `voice.idle.away_seconds` (default 15s) and
   `voice.idle.silence_grace_seconds` (default 30s); the total is the
   maximum silence before the agent says goodbye.
3. For SIP trunks with comfort noise, set
   `voice.idle.absolute_silence_seconds: 120`. This wall-clock fallback
   resets on each non-empty final user transcript and ends with the same
   `silence_timeout` reason if no final transcript arrives before the
   threshold.
4. The hangup is recorded as `outcomes: ["agent_ended"]` with
   `agent_end_reason: "silence_timeout"`. Check the call summary email
   to confirm the new path fired.

### Agent hangs up with `agent_end_reason: unproductive_turns_exhausted`

**Symptom**: A call ends with the agent-ended outcome and reason
`unproductive_turns_exhausted` even though the caller was making good
faith requests.

**Cause**: `voice.idle.unproductive_phrases` matched the agent's reply
text on N consecutive turns where no function tool fired. Common false
positive: chit-chat or empathetic interjections containing one of the
default substrings (e.g. "I'm here to help" used as a greeting).

**Solution**:
1. Inspect the markdown transcript and compare the agent's replies with
   `voice.idle.unproductive_phrases`. Go does not write a separate log entry
   for each scored reply.
2. Trim the `voice.idle.unproductive_phrases` list to drop the noisy
   substring, or raise `voice.idle.unproductive_turn_threshold` (default 5).
3. To disable entirely, set `voice.idle.unproductive_hangup_enabled: false`.

### Agent hangs up with `agent_end_reason: max_duration_reached`

**Symptom**: Calls cut off at exactly the same elapsed time, regardless of
the caller's intent.

**Cause**: `voice.idle.max_call_duration_seconds` is set; the cap was
hit. This setting defaults to `null` (no cap).

**Solution**: Adjust or remove `voice.idle.max_call_duration_seconds`
to match the longest call your business reasonably needs.

### Caller shows as `Unknown` in call-end email or transcript

**Symptom**: A real phone call has CallerID, but call-end emails or
transcript headers show `Caller: Unknown`.

**Cause**: `internal/livekit/room.go` reads the caller identity and attributes
from the first remote participant it sees: when the worker lists existing room
participants, when a participant connects, or when a remote audio track is
subscribed. The session snapshots the phone number when the call starts.
Go does not update that snapshot if the trunk publishes attributes later.

Resolution checks (in order):
- attribute `sip.phoneNumber`
- attribute `sip.fromUser` (Telnyx setups)
- attribute `sip.from` (URI or full SIP FROM header)
- participant identity matching `sip_<digits>` (Asterisk BYOC pattern)

If `Unknown` still appears, the SIP trunk is not exposing CallerID through
any of those fields when the caller is first detected.

**Solution**:
1. If using BYOC/Asterisk, verify your trunk is forwarding caller ID into
   LiveKit. Some SIP setups need explicit caller-ID mapping or header
   forwarding.
2. Inspect the caller participant and its attributes in LiveKit during a test
   call. Check whether the `sip.*` attributes are present.
3. Ensure the running process is the newly built binary (check the start-up
   time against the deploy time).

### One-way audio (caller hears agent but agent does not hear caller, or vice versa)

**Symptom**: Audio flows in only one direction.

**Cause**: NAT traversal issue, firewall blocking UDP, or SIP codec mismatch.

**Solution**:
1. If self-hosting LiveKit, ensure `use_external_ip: true` is set in your LiveKit server config.
2. Open the required UDP port range (e.g., 50000-50200) on your firewall.
3. Check that both the LiveKit server and SIP trunk support common codecs (G.711 / OPUS).
4. For LiveKit Cloud: this is typically handled automatically; contact LiveKit support if it persists.

---

## Audio Quality Issues

### Robotic or distorted audio

**Symptom**: The AI's voice sounds robotic, glitchy, or unnaturally distorted.

**Cause**: Network latency, packet loss, or insufficient bandwidth between the agent and LiveKit/OpenAI.

**Solution**:
1. Check network quality between the agent and LiveKit server. High latency (>100ms) or packet loss will degrade audio.
2. Deploy the agent closer to the LiveKit server geographically.
3. Ensure the machine running the agent is not CPU-constrained (check CPU usage).
4. Verify there is sufficient bandwidth (~100 kbps bidirectional per call).

### Echo or feedback

**Symptom**: Caller hears their own voice echoed back.

**Cause**: Acoustic echo from the audio pipeline or the caller's device.

**Solution**:
1. Determine whether the echo occurs with more than one carrier, phone, or test client.
2. Check the PBX or carrier for echo cancellation settings.
3. The upstream LiveKit proprietary noise cancellation plugin is not ported to Go; see [PARITY.md](../PARITY.md).

### Background noise interfering with recognition

**Symptom**: Agent frequently misunderstands the caller or gets confused by background noise.

**Cause**: Caller is in a noisy environment. The Go port does not include the upstream LiveKit proprietary noise cancellation plugin (see [PARITY.md](../PARITY.md)).

**Solution**:
1. Try a test call from a quieter location to determine whether the caller's environment is the cause.
2. Use keypad capture (`input: dtmf`) for numeric intake fields, as described in [Intakes Setup](intakes-setup.md).
3. For extremely noisy environments, the caller may need to move to a quieter location.

## Agent Behavior Issues

### Long mid-call silences / agent stalls until the caller speaks again

**Symptom**: After the first minute or two of a call — often right after a
function tool runs (intake answers, sending a packet) — the agent goes silent.
The caller says "Hello?" one or more times before the agent finally responds.
Sometimes the call ends with no spoken goodbye.

**Cause**: The OpenAI Realtime API is rejecting the model's responses because
the account has exceeded its **tokens-per-minute (TPM) rate limit**. Realtime
counts audio as tokens, and the full system prompt is re-sent as context on
every turn, so a multi-turn call on a low tier (e.g. Tier 1 at 40,000 TPM)
exhausts the per-minute budget and every subsequent response is rejected with
`response failed: [tokens] rate_limit_exceeded`. A rejected response produces
no speech, so the caller hears dead air until their next utterance triggers a
fresh (sometimes-successful) attempt.

Look for `realtime error` warnings in the worker log to see the error
reported by OpenAI.

**Solution** (in order of impact):
1. **Raise the OpenAI usage tier.** This is the real fix — the June 2026
   dead-air incident was resolved by moving the account off Tier 1. The
   public model page lists 40k TPM for Tier 1, 200k for Tier 2 and 800k for
   Tier 3, but effective limits are account-specific: confirm yours in the
   OpenAI dashboard or from the `x-ratelimit-limit-tokens` response header
   (probe a real chat model or the realtime endpoint — `gpt-realtime*` slugs
   against `/v1/chat/completions` return a misleading `40000` placeholder).
2. **Cap response length.** Set `voice.max_response_output_tokens` (e.g.
   `1200`) so no single response can burn an outsized share of the per-minute
   budget.
3. **Reduce reasoning effort.** `voice.model: gpt-realtime-2.1` with
   `voice.reasoning_effort: low` can reduce latency and output-token usage
   relative to higher effort. Validate caller quality before changing it.
4. **Shorten the system prompt.** Trim FAQs/routing for the tenant; the prompt
   is re-sent every turn, so its size is a per-turn token multiplier.

The built-in safety net (`Call.recoverRealtime`, up to three attempts per call) speaks a brief "One moment." and
re-triggers the response on a recoverable realtime error, so the caller is not
left in total silence — but it is a mitigation, not a substitute for adequate
rate-limit headroom.

### Agent does not follow personality instructions

**Symptom**: The receptionist does not use the tone, style, or behavior described in the personality config.

**Cause**: Personality instructions may be too vague, or conflicting with other parts of the prompt.

**Solution**:
1. Make personality instructions more specific and directive.
2. Inspect the generated system prompt to verify the personality is included (see [Inspecting the Generated System Prompt](development-guide.md#inspecting-the-generated-system-prompt)).
3. Ensure personality does not conflict with behavioral rules at the end of the prompt.
4. Try more explicit instructions: instead of "be friendly," say "greet the caller warmly, use their name when possible, and express genuine interest in helping them."

### Agent provides incorrect business hours

**Symptom**: Agent tells the caller the wrong hours.

**Cause**: Timezone misconfiguration, or hours are not updated in the YAML config.

**Solution**:
1. Verify the `timezone` field uses the correct IANA timezone (e.g., `America/New_York`, not `EST`).
2. Check the hours in your YAML config match the actual business hours.
3. Remember that times are in 24-hour format: `17:00` is 5 PM, not 5 AM.
4. Test the `get_business_hours` tool by calling during known open and closed times.

### Agent cannot answer questions that are in the FAQs

**Symptom**: Caller asks a question that is clearly in the FAQ list, but the agent does not find it.

**Cause**: The `lookup_faq` tool uses substring matching, and the caller's phrasing does not contain any substring of the FAQ question.

**Solution**:
1. Review FAQ questions — they should contain common keywords callers would use.
2. Remember the LLM also has FAQ content in its system prompt, so it may answer without calling the tool.
3. Consider adding multiple FAQ entries with different phrasings for important questions:
   ```yaml
   faqs:
     - question: "What insurance do you accept?"
       answer: "We accept Delta Dental, Cigna, and Aetna."
     - question: "Do you take my insurance?"
       answer: "We accept Delta Dental, Cigna, and Aetna."
   ```

### Agent is too verbose or too terse

**Symptom**: Responses are either too long (caller gets impatient) or too short (not enough information).

**Cause**: Personality instructions do not specify response length, or conflicting instructions.

**Solution**: Add explicit length guidance to the personality field:

```yaml
personality: |
  Keep your responses concise — aim for 1-2 sentences per response.
  Only elaborate when the caller asks for more detail. Be efficient
  with the caller's time while remaining warm and helpful.
```

### Intake says it is having trouble recording answers

**Symptom**: During a structured intake, Riley says she is having trouble
recording answers or falls back to `take_message`. The transcript may show an
`Unknown tool: record_intake_answer` result, or the log may show
`persist partial intake failed` or `persist final intake failed`.

**Cause**: Intake tools are disabled for the selected business, or the intake
files cannot be written.

**Solution**:
1. Check the `handling call` log line to see which business configuration was used.
2. Validate that file with `aireceptionist config check <file>` and confirm `intakes.enabled: true`.
3. Run `aireceptionist tools` (it reads `configs/businesses/`) and confirm `record_intake_answer` and `finalize_intake` are listed. Go sends the complete tool list when the Realtime session starts.
4. Check that `intakes.submission.file_path` is writable by the worker.
5. If you are running a background worker, check `aireceptionist status`; stop it with `aireceptionist stop` and start it again with `aireceptionist serve --detach`. For a managed service, use `aireceptionist service status`.

The upstream Windows restart and status scripts and the development worker watchdog are not ported; see [PARITY.md](../PARITY.md).

### Intake-only line will not transfer calls

**Symptom**: Riley says the intake line cannot transfer and offers to take a
message instead.

**Cause**: This is expected when `agent.mode: intake_only`. The mode suppresses
receptionist transfer prompting and the `transfer_call` tool refuses before any
SIP transfer attempt.

**Solution**: Use `agent.mode: receptionist` for a general receptionist line
that can transfer. Keep `agent.mode: intake_only` for lines that should only
complete configured intakes or take callback messages.

---

## Message Delivery Issues

### Messages not being saved

**Symptom**: Agent confirms message was taken, but no file appears in the messages directory.

**Cause**: The messages directory does not exist, or the process does not have write permissions.

**Solution**:
1. Create the messages directory: `mkdir -p messages/`
2. Check file permissions: the process running the agent must have write access.
3. Check the `file_path` in your config matches the actual directory.
4. Look for `message dispatch failed` in the agent logs.

### Webhook delivery fails

**Symptom**: Agent confirms a message was taken, but the webhook endpoint does not receive it.

**Cause**: The webhook channel POST failed, exhausted retries, or could not reach its endpoint. Go only warns, rather than rejecting the config, when the URL points to a private or loopback IP address.

**Solution**: Use a public `http://` or `https://` URL and check `.failures/` beside the file message directory:

```yaml
messages:
  channels:
    - type: "file"
      file_path: "messages/"
    - type: "webhook"
      url: "https://your-app.com/api/messages"
```

### Info packet email is not sent

**Symptom**: Riley says she cannot send the packet, or the call-end summary
shows an info packet with `status: failed`.

**Cause**: Common causes are missing caller consent, unsupported `channel` value
(`email` is the only v1 channel), an invalid destination address, missing
top-level `email:` config, or an SMTP/Resend transport failure.

**Solution**:
1. Verify `info_packets.enabled: true` and at least one configured packet key.
2. Verify top-level `email:` sender config works for normal call-end emails.
3. Confirm the transcript shows Riley asked permission before the first
   `send_info_packet` call (`consent_confirmed=true` covers permission only;
   address confirmation is the separate round-trip in step 4).
4. A packet that is never sent after the caller gives an address usually means
   the confirmation round-trip didn't complete: the first `send_info_packet`
   call only returns the parsed address for read-back, and the model never
   called back with `destination_confirmed=true`. Check the transcript for the
   letter-by-letter read-back and the caller's explicit confirmation.
5. If the packet failed, check the `error` field of the corresponding
   `info_packet_sends` entry in the call metadata, and check the worker log for
   `email sender` errors.

### Call-end email has no Summary section

**Symptom**: The consolidated call-end email arrives, but the `Summary:` section
is missing.

**Cause**: The AI summary is best-effort by design — any failure (missing API
key, bad model slug, timeout, HTTP error) causes the email to be sent without a
summary. Unlike upstream, the Go summarizer does not log these failures. The
summary is also only generated in consolidated mode
(`email.triggers.on_call_end: true`).

**Solution**:
1. Verify `OPENAI_API_KEY` (or whatever env var `email.summary.api_key_env`
   names) is set on the worker host.
2. Run `aireceptionist model-check --business <slug>` to test the configured
   models. An invalid key or a misspelled or retired `email.summary.model`
   prevents summary generation.
3. Confirm `email.summary.enabled` is not set to `false` in the business YAML.
4. If requests may be timing out, increase `email.summary.timeout_seconds`
   (default 20 seconds).

### Call-end email never arrives after the caller hangs up

**Symptom**: A call ended, but no call-end email arrives.

**Cause**: The email sender failed to initialize, sending failed, or the worker
shut down before finalization completed.

**Solution**:
1. Check the worker log for `email sender`, `call-end email failed` and `drain timeout; cancelling running jobs`.
2. Run `aireceptionist messages list-failures`.
3. Confirm `email.triggers.on_call_end` is enabled.

Finalization in Go uses its own context with a 60-second timeout. On shutdown,
the worker waits up to 30 seconds for running calls. Message, intake and
transcript files can be used to recover information from affected calls.

### Message files have wrong timestamps

**Symptom**: Message file timestamps do not match the expected time.

**Cause**: Timestamps are always in UTC, which may differ from the business timezone.

**Solution**: This is by design. Message timestamps are stored in UTC for consistency. Convert to the business timezone when displaying:

```go
utcTime, err := time.Parse(time.RFC3339Nano, msg.Timestamp)
if err != nil {
	return err
}
loc, err := time.LoadLocation("America/New_York")
if err != nil {
	return err
}
localTime := utcTime.In(loc)
```

---

## Performance Issues

### High latency in agent responses

**Symptom**: Noticeable delay (>2 seconds) between the caller finishing speaking and the agent responding.

**Cause**: Network latency to OpenAI, slow config loading, or CPU or disk contention on the worker host.

**Solution**:
1. Check network latency to OpenAI API endpoints.
2. Deploy the agent in a region close to both LiveKit and OpenAI (US East is typically optimal for both).
3. Check that the storage used for messages, transcripts and recordings is responsive; local file writes happen while the message tool is running.
4. Check system resources — CPU and memory should not be at capacity.

### Agent becomes unresponsive during high call volume

**Symptom**: Agent stops handling new calls, or existing calls become degraded.

**Cause**: Too many concurrent calls for the available resources.

**Solution**:
1. Check resource usage (CPU, memory, network).
2. Scale horizontally by running additional agent instances (they automatically load-balance through LiveKit).
3. A single agent process can handle several concurrent calls, but the exact number depends on your hardware. Start with 5-10 concurrent calls as a baseline.

### Memory usage grows over time

**Symptom**: Agent process memory increases steadily, eventually leading to OOM or slowdowns.

**Cause**: Potential memory leak, or normal accumulation of session data that is not being released.

**Solution**:
1. Restart the agent process periodically (configure your process manager for periodic restarts).
2. Monitor memory usage over time and report specific patterns in a GitHub issue.
3. Collect a Go heap profile in a development build to investigate retained memory, or rebuild with a newer supported Go release.

---

## Development and Testing Issues

### Tests fail because dependencies are missing

**Symptom**: `go test ./...` reports missing modules or packages.

**Cause**: Go module dependencies have not been downloaded, or the command is not running in the repository root.

**Solution**:
```bash
# Download the modules listed in go.mod
go mod download

# Run tests
go test ./...
```

### Tests pass but agent fails to start

**Symptom**: The unit tests pass, but `aireceptionist serve` fails.

**Cause**: Tests do not require LiveKit/OpenAI credentials, but the agent does.

**Solution**:
1. Verify `.env` file exists in the working directory and contains all required variables.
2. Remember that existing environment variables override `.env`, and `.env` overrides the app config file selected with `--config`.
3. Try exporting the variables directly to isolate the issue:
   ```bash
   export LIVEKIT_URL=wss://...
   export LIVEKIT_API_KEY=...
   export LIVEKIT_API_SECRET=...
   export OPENAI_API_KEY=sk-...
   aireceptionist serve
   ```
4. If the log says `LiveKit audio requires a cgo build with libopus; rebuild with CGO_ENABLED=1`, install the audio development packages and rebuild:
   ```bash
   CGO_ENABLED=1 go build -o bin/aireceptionist ./cmd/aireceptionist
   ```

### Go version incompatibility

**Symptom**: The build fails because `go.mod` requires a newer Go version.

**Cause**: Running a Go release older than 1.27.3.

**Solution**:
1. Check your Go version: `go version`
2. Install Go 1.27.3 or later, as required by `go.mod`.

---

## Getting Help

If you cannot resolve your issue using this guide:

1. **Search existing issues**: Check the GitHub Issues page for similar problems.
2. **Reproduce offline**: Run `aireceptionist demo --scenario message -v`, or the scenario closest to the problem, to see scripted call behavior.
3. **Open a new issue**: Include the following information:
   - Go version (`go version`) and the repository commit (`git rev-parse --short HEAD`)
   - Operating system and version
   - Relevant log output (sanitize any API keys or sensitive data)
   - Steps to reproduce the issue
   - Configuration file (sanitize phone numbers and business details)
4. **Community discussions**: Use GitHub Discussions for questions, ideas, and general help.

---

_Adapted from [kirklandsig/AIReceptionist](https://github.com/kirklandsig/AIReceptionist) (AGPL-3.0) at `af66c9f`; modified for the Go port._

## Generic LLM endpoint issues

### `aireceptionist llm test` fails with 404 or connection refused

- Verify `llm.base_url` includes `/v1` for OpenAI-compatible servers (e.g. `http://localhost:11434/v1` for Ollama, `https://openrouter.ai/api/v1` for OpenRouter) and omits `/v1/messages` for Anthropic-compatible servers (e.g. `https://api.anthropic.com`).
- When running inside Docker and pointing at a local Ollama/LM Studio server on the host, use `http://host.docker.internal:11434/v1` instead of `localhost`.

### Missing API key or unexpected 401

- Check whether `llm.api_key_file` (takes precedence) or `llm.api_key_env` is set. Local servers like Ollama and LM Studio work with both unset.
- Run `aireceptionist config check` to verify the config parses and see warnings about missing env vars or key files.

### Cascaded mode responds in `llm test` but has no voice on live calls

- `llm test` exercises only the text LLM endpoint. Live calls with `llm.provider: openai` or `anthropic` also require working `llm.stt` and `llm.tts` endpoints (defaulting to OpenAI Whisper/TTS with `OPENAI_API_KEY`, or a local OpenAI-compatible speech server such as Speaches/LocalAI).

### Native speech adapter issues (Deepgram / ElevenLabs / Cartesia)

- **Deepgram dial fails with HTTP 401/400:** Verify `DEEPGRAM_API_KEY` (sent as `Authorization: Token <key>`) and that `llm.stt.language` is valid for `nova-3` (e.g. `en` or `multi`). If the WebSocket stream fails to open at call start while a batch fallback is available, the pipeline falls back to local energy VAD.
- **ElevenLabs fails with missing voice or 401:** ElevenLabs requires a valid `voice_id` in `llm.tts.voice` (not an OpenAI voice name like `alloy`) and `ELEVENLABS_API_KEY` (sent as `xi-api-key`).
- **Cartesia fails with 400/401:** Verify `CARTESIA_API_KEY` (`X-API-Key`), a valid Cartesia `voice_id`, a current model ID (e.g. `sonic-3.6` - Sonic 2 and Sonic Turbo were sunsetted), and `llm.tts.api_version` (default `2026-08-14`).
