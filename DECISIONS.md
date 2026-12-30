# Decisions

| # | Decision | Why |
|---|---|---|
| 1 | Source is the public GitHub fork `christianjbrown/AIReceptionist` at `af66c9f`, which matches upstream `kirklandsig/AIReceptionist` main. | artimus was offline on every attempt, so local-only changes on artimus could not be checked. |
| 2 | License stays AGPL-3.0; `LICENSE` copied, `NOTICE` names upstream and commit. | A port is a derivative work of AGPL code. |
| 3 | `original/` is gitignored and kept read-only on disk. | Keeps the copied upstream out of this repo's history. |
| 4 | Keep LiveKit as the telephony layer and the upstream YAML schema unchanged. | Drop-in compatibility with existing configs and SIP setup. |
| 5 | No official LiveKit Agents Go SDK exists, so the worker speaks the agent worker websocket protocol directly (`/agent`, protobuf `WorkerMessage`/`ServerMessage`) and uses `server-sdk-go` for room media, SIP transfer, room service and egress. | Smallest dependency that matches upstream behavior. |
| 6 | Room audio uses `livekit/media-sdk` (Opus via cgo). Non-cgo builds compile with a stub transport that returns an error, so `demo` and offline commands still work without cgo. | Opus needs libopus. |
| 7 | Provider boundaries are interfaces (`realtime.Dialer/Session`, `telephony.Transport/Recorder`, `email.Sender`, `booking.Calendar`) with real adapters and mocks. | Real adapters are tested against httptest / fake websocket / fake SMTP servers; mocks power demo mode and tests. |
| 8 | Silence hangup: the Go port has no LiveKit `user_state`, so "away" is derived locally. After `away_seconds` without caller speech (speech_started, final caller transcript or keypad input), the grace timer starts; caller activity cancels it. The absolute-silence fallback is unchanged. | Matches upstream's away + grace semantics (default 15 s + 30 s). |
| 9 | Realtime error recovery ported: recoverable errors (rate_limit, response failed, server_error, active response) trigger "One moment." plus a new response, bursts collapse, max 3 per call. A closed model connection finalizes and hangs up. | Inventory feature 20. |
| 10 | Demo mode sets placeholder values only for unset `${VAR}` references in example configs and uses in-memory email and a mock calendar. | Runs offline without reading any real secret. |
| 11 | Not ported: interactive Google OAuth consent (`booking setup`), deprecated Codex OAuth voice auth, LiveKit BVC noise cancellation, Windows PowerShell scripts, dev worker watchdog. | See PARITY.md. |
