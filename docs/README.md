# AI Receptionist — Documentation

> These documents are adapted from the documentation of [kirklandsig/AIReceptionist](https://github.com/kirklandsig/AIReceptionist) at upstream commit `af66c9f` ([full commit](https://github.com/kirklandsig/AIReceptionist/tree/af66c9f38d3e6e50bedaa320f65f9e1fc0bcd6e2)), licensed under AGPL-3.0. They have been modified for the Go port. See [LICENSE](../LICENSE), [NOTICE](../NOTICE) and [PARITY.md](../PARITY.md) for features that differ or were left out.

Run the commands in these documents from the repository root after building the binary:

```bash
go build -o bin/aireceptionist ./cmd/aireceptionist
```

The examples below call `aireceptionist`, which assumes the binary is on your `PATH`; otherwise use `./bin/aireceptionist`. All commands accept the global flags `--config` (app config file, default `./aireceptionist.yaml` if present) and `--tui` (optional terminal UI). See the [project README](../README.md#app-settings) for settings precedence.

An open-source, high-fidelity AI phone receptionist built on the **OpenAI Realtime API** (speech-to-speech) and **LiveKit**, implemented in Go. Designed for small businesses — dental offices, law firms, medical clinics, and more — that need reliable inbound call handling with FAQ answering, call transfers, and message taking.

---

## Why AI Receptionist?

Traditional IVR systems frustrate callers with rigid menus. Human receptionists are expensive and unavailable 24/7. AI Receptionist bridges the gap:

- **Natural conversation** — powered by OpenAI's speech-to-speech Realtime API, callers interact with a human-sounding voice, not a robotic menu.
- **Config-driven** — every aspect of the receptionist's behavior (greeting, personality, hours, FAQs, routing) is defined in a single YAML file. No code changes needed.
- **Multi-business** — run one deployment that serves multiple businesses, each with its own configuration and phone number.
- **Open-source** — AGPL-3.0 licensed, extensible, and built on well-supported foundations (LiveKit, OpenAI, Go).

---

## Documentation Map

| Document | Description |
|----------|-------------|
| [Architecture](architecture.md) | How the system works end-to-end: call flow, component responsibilities, data model, and design decisions. |
| [Configuration Reference](configuration-reference.md) | Complete reference for the YAML business configuration file — every field, every validation rule, every default. |
| [ChatGPT OAuth Setup](chatgpt-oauth-setup.md) | **Not ported.** Upstream's deprecated ChatGPT/Codex login path. Use a standard OpenAI API key. |
| [Deployment Guide](deployment-guide.md) | Step-by-step instructions for deploying with LiveKit Cloud or self-hosted LiveKit, including SIP trunk setup with Twilio and Telnyx. |
| [Docker Deployment](docker-deployment.md) | Run the worker with Docker Compose: first-time setup, updates, logs, backups and the healthcheck. |
| [Telephony Setup](telephony-setup.md) | Trade-offs between porting your number to a SIP trunk provider (Path A), bringing your own carrier via BYOC (Path B), and keeping a copper landline via an FXS gateway + on-prem PBX (Path C). |
| [Telephony Automation Research](telephony-automation-research.md) | Research on automating telephony onboarding, with a proposed phased plan for each telephony path. |
| [RingCentral + Twilio Setup](ringcentral-setup.md) | Reception-group deployment using a Twilio DID as the RingCentral external member and LiveKit SIP bridge. |
| [Development Guide](development-guide.md) | Local development setup, running tests, code organization, and contribution guidelines. |
| [Function Tools Reference](function-tools-reference.md) | Detailed reference for each agent function tool: `lookup_faq`, `transfer_call`, `take_message`, `get_business_hours`, calendar booking, intake tools, and info packets. |
| [Intake Setup](intakes-setup.md) | Configure structured new-client intakes by phone, including per-case-type question scripts, Spanish-language calls, intake email delivery, and optional post-intake packet emails. |
| [Troubleshooting](troubleshooting.md) | Common issues, error messages, and their solutions. |
| [Multi-Business Setup](multi-business-setup.md) | How to run a single deployment that handles calls for multiple businesses with different phone numbers and configurations. |
| [Google Calendar Setup](google-calendar-setup.md) | Configure Google Calendar appointment booking with a service account or OAuth. |
| [Changelog](changelog.md) | History of the upstream project through version 0.3.0. |

---

## Quick Start

```bash
# 1. Clone the repository
git clone https://github.com/Apex-Nerd-Labs/ai-receptionist-go.git
cd ai-receptionist-go

# 2. Build
go build -o bin/aireceptionist ./cmd/aireceptionist

# 3. Try the offline demo (no keys needed)
./bin/aireceptionist demo

# 4. Configure environment variables
cp .env.example .env
# Edit .env with your LiveKit and OpenAI credentials

# 5. Create your business config
cp configs/businesses/example-dental.yaml configs/businesses/my-business.yaml
# Edit my-business.yaml to match your business

# 6. Validate and run
./bin/aireceptionist config check configs/businesses/my-business.yaml
RECEPTIONIST_CONFIG=my-business ./bin/aireceptionist serve
```

See the [Deployment Guide](deployment-guide.md) for production setup and the [Configuration Reference](configuration-reference.md) for full config details.

---

## Technology Stack

| Component | Technology | Role |
|-----------|-----------|------|
| Voice AI | OpenAI Realtime API | Speech-to-speech conversation (no separate STT/TTS) |
| Agent Worker | Go (`internal/livekit`, `internal/session`) | LiveKit agent worker protocol, call sessions, SIP integration |
| Configuration | Go structs + `gopkg.in/yaml.v3`; Cobra and Viper for app settings | Typed business config with validation; CLI and app settings |
| Transport | LiveKit Server + SIP | WebRTC-based media transport with PSTN bridging |
| SIP Trunking | Twilio / Telnyx | Connects PSTN phone numbers to LiveKit |

---

## Cost Estimate

| Component | Cost | Notes |
|-----------|------|-------|
| OpenAI Realtime API | ~$0.20-0.30/min | Speech-to-speech model usage |
| SIP Trunking | ~$0.01-0.02/min | Twilio or Telnyx per-minute rates |
| LiveKit Cloud | Varies | Free tier available; pay-as-you-go beyond that |
| **Typical dental office** | **~$450/month** | 30 calls/day, 2 min average call duration |

---

## Requirements

- **Go 1.27.3+**. Real calls need cgo and libopus, libopusfile and libsoxr development libraries: `brew install pkgconf opus opusfile libsoxr` on macOS, or `sudo apt install gcc libopus-dev libopusfile-dev libsoxr-dev` on Debian/Ubuntu. Offline commands and `demo` also build with `CGO_ENABLED=0`.
- **LiveKit Server** — Cloud account or self-hosted instance
- **OpenAI auth** — an OpenAI API key (`sk-...`) with Realtime API access. (The upstream [ChatGPT OAuth](chatgpt-oauth-setup.md) path is not ported.)
- **SIP Trunk** — Twilio or Telnyx account for phone number connectivity

---

## Project Structure

```text
ai-receptionist-go/
├── README.md                         # Project readme
├── go.mod, go.sum                    # Go module and dependencies
├── .env.example                      # Environment variable template
├── cmd/aireceptionist/               # CLI and worker entry point
├── internal/                         # Session engine, LiveKit, Realtime, config, delivery
├── configs/businesses/
│   ├── example-dental.yaml           # Example business configuration
│   └── example-workers-comp.yaml     # Example intake business configuration
└── docs/                             # This documentation
```

Tests are `*_test.go` files next to the code they test. See [Architecture](architecture.md) for the internal packages.

---

## License

This project is open-source. See the [LICENSE](../LICENSE) file in the repository root for details.

---

## Getting Help

- **Issues**: Open a GitHub issue for bugs or feature requests.
- **Discussions**: Use GitHub Discussions for questions and ideas.
- **Contributing**: See the [Development Guide](development-guide.md) and [CONTRIBUTING.md](../CONTRIBUTING.md) for contribution guidelines.
