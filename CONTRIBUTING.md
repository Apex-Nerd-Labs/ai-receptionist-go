# Contributing to ai-receptionist-go

This project is a Go port of [kirklandsig/AIReceptionist](https://github.com/kirklandsig/AIReceptionist) 0.3.0, originally written in Python by kirklandsig and contributors. It is an AI phone receptionist: a LiveKit agent worker that talks to callers through the OpenAI Realtime API. The Go module is `github.com/apex-nerd-labs/ai-receptionist-go`.

The CLI is in `cmd/aireceptionist/`, and the rest of the code is in `internal/`. See [README.md](README.md) for usage, [PARITY.md](PARITY.md) for feature status, and [DECISIONS.md](DECISIONS.md) for design decisions. [PLAN.md](PLAN.md) and [PROGRESS.md](PROGRESS.md) record the original rewrite.

## Prerequisites

- Go 1.27.3 or later (`go.mod` requires 1.27.3).
- Real calls (`serve`) need cgo and the libopus, libopusfile, and libsoxr development libraries.

On macOS:

```bash
brew install pkgconf opus opusfile libsoxr
```

macOS also needs a C compiler, such as the one provided by the Xcode Command Line Tools.

On Debian or Ubuntu:

```bash
sudo apt install gcc pkg-config libopus-dev libopusfile-dev libsoxr-dev
```

pkg-config (`pkgconf` on macOS) lets cgo find these libraries. Building with `CGO_ENABLED=0` produces a build for demo and offline commands only; `serve` returns an error in that build.

## Build and run the demo

```bash
go build -o bin/aireceptionist ./cmd/aireceptionist
./bin/aireceptionist demo                 # all scenarios
./bin/aireceptionist demo --scenario booking -v
./bin/aireceptionist demo --tui           # Bubble Tea progress view (terminal only)
./bin/aireceptionist demo --help          # flags for any command
```

The CLI is built with Cobra (`cmd/aireceptionist/cli.go`), app settings are loaded with Viper (`settings.go`), and terminal output uses Lip Gloss and Bubble Tea (`ui.go`). Background-mode commands are `serve --detach`, `status` and `stop` (`daemon_unix.go`). See the README for settings precedence.

The demo needs no keys, no network, and places no calls. Scenarios are `message`, `faq-transfer`, `dtmf-menu`, `intake-keypad-packet`, and `booking`. It writes its output to a temporary directory by default (or the directory given with `--out`) and exits non-zero if a check fails.

To build without cgo:

```bash
CGO_ENABLED=0 go build ./...
```

For real calls, follow [Run for real](README.md#run-for-real) in the README.

## Tests

Default tests run offline with mocks, `httptest`, and fake servers. Do not use real API keys or place real calls or send real messages from tests.

```bash
go test ./...
go test -race ./...
```

Add tests for new behavior and bug fixes.

### LiveKit integration test (optional)

This test needs cgo and a local LiveKit dev server (release binary from github.com/livekit/livekit):

```bash
livekit-server --dev --bind 127.0.0.1 &
LIVEKIT_INTEGRATION=1 go test -tags integration ./internal/livekit -run Integration -v
```

It uses only the server's built-in dev credentials and checks registration, explicit dispatch, room join, audio both ways, DTMF, caller disconnect, and hangup/room deletion. Stop the dev server when you are done.

## Code style

```bash
gofmt -l .
go vet ./...
go build ./...
go test -race ./...
```

`gofmt -l .` should print nothing. Format your Go files with `gofmt` before submitting.

The repository has no separate linter, Makefile, or CI workflow. Run these checks locally. Keep external providers behind the existing interfaces (`realtime`, `telephony`, `email`, `booking`) so they can be tested with mocks.

## Branches and commits

- Branch from an up-to-date `main` and keep branches short-lived.
- Name branches with a prefix: `feat/`, `fix/`, or `docs/`, for example `docs/contributing-templates`.
- Write commit subjects in the imperative mood. Conventional Commits such as `fix: handle caller disconnect` or `docs: clarify demo usage` are welcome. Keep each commit focused on one change.

## Pull requests

1. For larger changes, open an issue first to discuss the approach.
2. Run the checks above and the demo.
3. Push your branch and open a pull request against `main` using the pull request template. Summarize the change, link the issue, and fill in the checklists.
4. Address review feedback. A maintainer reviews and merges the pull request.

## Adding a business YAML

1. Copy `configs/businesses/example-dental.yaml` or `configs/businesses/example-workers-comp.yaml` to `configs/businesses/<name>.yaml` and edit it. Keep the upstream YAML schema unchanged. Top-level keys must start at column 0.
2. Reference credentials as environment variables (`${VAR}`), and add any new variable name to `.env.example` without a value. Put credential files in `secrets/`.
3. Validate it:

```bash
./bin/aireceptionist config check configs/businesses/*.yaml
```

Each variable referenced by the file must be set in the environment or in `.env`. For example, `configs/businesses/example-workers-comp.yaml` needs `EXAMPLE_RESEND_API_KEY`; a placeholder value is enough to check the example.

Do not commit a real business's private configuration. Only commit examples with synthetic data. If `serve` selects the first YAML file alphabetically and you add a file that sorts earlier, it changes which business is selected, so choose with `RECEPTIONIST_CONFIG` or job metadata when needed.

## Adding a feature or fixing behavior

- Keep the LiveKit and business YAML behavior compatible with upstream unless a change is intentional.
- Update [PARITY.md](PARITY.md) when a change affects a feature: add a row for a new feature (mark features not in upstream as `added`), or update the status (`ported`, `partial`, `not ported`) and implementation details.
- Update [DECISIONS.md](DECISIONS.md) when you make or change a design decision, and explain why.
- Update [README.md](README.md) for user-facing changes and `.env.example` when environment variables change.

## Secrets and caller data

Never commit `.env` or other `.env.*` files (only `.env.example`, with names and no values), anything in `secrets/`, API keys, tokens, or credentials. Never commit runtime caller data: messages, intakes, transcripts, recordings, or other files written by the service. Use synthetic data in tests and examples.

`.gitignore` excludes `.env`, `.env.*`, `/secrets/`, `/messages/`, `/transcripts/`, `/recordings/`, `/runtime/`, `/intakes/`, and `*.db`, as well as `/bin/` and `/original/`. Data written to custom locations is not necessarily ignored. Review `git status` and your changes before committing. If runtime ignore rules need to change, anchor them to the repository root so they do not hide source packages.

Report security vulnerabilities through [private vulnerability reporting](https://github.com/Apex-Nerd-Labs/ai-receptionist-go/security/advisories/new), not in an issue.

## License

This project is licensed under the GNU Affero General Public License v3.0 (AGPL-3.0), the same as upstream. See [LICENSE](LICENSE) and [NOTICE](NOTICE). By submitting a contribution, you agree that it is licensed under AGPL-3.0. Keep the upstream attribution in `NOTICE`.
