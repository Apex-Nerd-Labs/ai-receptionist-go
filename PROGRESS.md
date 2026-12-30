# Progress

Status: **done**, including the second verification loop (2026-12-30).

## Done

- INVENTORY.md and PLAN.md written. Source: public GitHub fork at `af66c9f` (artimus was offline, so local-only changes there were not checked).
- M0 repo skeleton, LICENSE (AGPL-3.0), NOTICE.
- M1 config loader compatible with upstream YAML.
- M2 prompt, hours, FAQ.
- M3 messaging channels, dispatcher, retries, failures.
- M4 SMTP/Resend senders, templates, summarizer.
- M5 transcripts, intakes, DTMF buffer, retention, call metadata. (Committed after M10 because `.gitignore` had an unanchored `intakes/` rule that hid `internal/intakes`; fixed by anchoring runtime dirs to the repo root.)
- M6 booking and Google Calendar client.
- M7 OpenAI Realtime client and mock.
- M8 session engine. Later review added away-based silence hangup and realtime error recovery.
- M9 LiveKit worker, room transport, SIP transfer, egress.
- M10 model check, CLI, offline demo mode (5 scenarios).
- M11 parity review, docs (README, .env.example, DECISIONS.md, PARITY.md), full verification.

## Verification (last run)

- gofmt -l: clean
- go vet ./...: clean (cgo and CGO_ENABLED=0)
- go build ./...: ok (cgo and CGO_ENABLED=0)
- go test -race -count=1 ./...: all packages pass
- `aireceptionist demo`: 5/5 scenarios PASS
- `config check` on both example YAMLs: OK (workers-comp example needs EXAMPLE_RESEND_API_KEY set, as upstream documents)

## Resume notes

Nothing left for the definition of done. Optional follow-ups: compare against any local-only artimus changes; run a real test call once LiveKit/OpenAI credentials are supplied.

## Second verification loop (2026-12-30)

- Real `livekit-server --dev` v1.14.1 run locally; opt-in integration test `internal/livekit/integration_test.go` passes (register, explicit dispatch, agent join, audio both ways, DTMF, caller disconnect, hangup/room deletion, job lifetime). Server stopped afterwards.
- Worker robustness fixed: jobs independent of control socket, termination cancels jobs, status success/failed/cancelled, backoff reset, go-away handling, shutdown drain. Tests in `worker_robust_test.go`.
- Realtime client checked against current GA docs: barge-in truncation wired (`conversation.item.truncate`), audio `item_id` captured, transcription model changed to `gpt-live-transcribe`. Sample rates are 24 kHz on both sides; LiveKit paces playback in frames.
- `booking setup` ported and tested against fake endpoints.
- DECISIONS #1 fork name corrected to `Apex-Nerd-Labs/AIReceptionist`; fork has only `main`.
- artimus still offline on retry; local-only changes there remain unchecked.
