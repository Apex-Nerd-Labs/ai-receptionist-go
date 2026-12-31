# Development Guide

This guide covers local development setup, running the project, testing, code organization, coding standards, and how to contribute to AI Receptionist.

---

## Table of Contents

- [Development Environment Setup](#development-environment-setup)
- [Project Structure](#project-structure)
- [Running the Agent Locally](#running-the-agent-locally)
- [Testing](#testing)
- [Code Organization](#code-organization)
  - [internal/config](#internalconfig)
  - [internal/prompt](#internalprompt)
  - [internal/messaging](#internalmessaging)
  - [Worker and session](#worker-and-session)
- [Adding a New Function Tool](#adding-a-new-function-tool)
- [Adding a New Configuration Field](#adding-a-new-configuration-field)
- [Coding Standards](#coding-standards)
- [Dependency Management](#dependency-management)
- [Contributing](#contributing)
- [Common Development Tasks](#common-development-tasks)

---

## Development Environment Setup

### Step 1: Clone the Repository

```bash
git clone https://github.com/Apex-Nerd-Labs/ai-receptionist-go.git
cd ai-receptionist-go
```

### Step 2: Verify Go Version

Go 1.27.3 or later is required, as specified in `go.mod`.

```bash
go version
```

### Step 3: Install Audio Build Dependencies

Real calls use cgo with libopus, libopusfile and libsoxr.

```bash
# Debian/Ubuntu
sudo apt install gcc pkg-config libopus-dev libopusfile-dev libsoxr-dev

# macOS (Homebrew)
brew install pkgconf opus opusfile libsoxr
```

A build with `CGO_ENABLED=0` supports offline commands and `demo`, but cannot serve real calls.

### Step 4: Download Dependencies and Build

```bash
go mod download
go build -o bin/aireceptionist ./cmd/aireceptionist
export PATH="$PWD/bin:$PATH"
```

Main dependencies in `go.mod`:

| Dependency | Purpose |
|-----------|---------|
| `github.com/livekit/server-sdk-go/v2` | LiveKit rooms, SIP transfers and egress |
| `github.com/livekit/protocol` | LiveKit worker protocol messages |
| `github.com/livekit/media-sdk` | Audio encoding and decoding |
| `github.com/coder/websocket` | Worker and OpenAI Realtime WebSocket connections |
| `gopkg.in/yaml.v3` | YAML configuration file parsing |
| `github.com/spf13/cobra` | CLI commands |
| `github.com/spf13/viper` | Application settings |
| `github.com/charmbracelet/bubbletea`, `lipgloss` | Optional terminal UI and colored output |

Go connects to OpenAI Realtime through `internal/realtime`. The upstream LiveKit proprietary noise cancellation plugin is not ported; see [PARITY.md](../PARITY.md).

### Step 5: Configure Environment Variables

```bash
cp .env.example .env
```

Edit `.env` with your actual credentials:

```text
LIVEKIT_URL=wss://your-project.livekit.cloud
LIVEKIT_API_KEY=your-api-key
LIVEKIT_API_SECRET=your-api-secret
RECEPTIONIST_AGENT_NAME=receptionist
OPENAI_API_KEY=sk-your-openai-key
```

`OPENAI_API_KEY` is required for the Realtime API unless the business YAML sets another key source. Set `voice.auth.type: "api_key"` and `voice.model: "gpt-realtime-2.1"` in your business YAML. ChatGPT/Codex sign-in is not ported; see [PARITY.md](../PARITY.md).

**For testing without LiveKit/OpenAI**: Run the unit tests or `aireceptionist demo`. These do not need credentials.

### Step 6: Create a Business Configuration

```bash
cp configs/businesses/example-dental.yaml configs/businesses/my-test.yaml
aireceptionist config check configs/businesses/my-test.yaml
```

Edit `my-test.yaml` as needed. See [Configuration Reference](configuration-reference.md) for details.

---

## Project Structure

```text
ai-receptionist-go/
├── go.mod, go.sum                    # Go module and pinned dependencies
├── cmd/aireceptionist/               # CLI entry point and job handler
│   ├── main.go                       # Worker wiring and config selection
│   ├── cli.go                        # Cobra commands
│   ├── settings.go                   # Viper application settings
│   └── service.go                    # launchd and systemd service files
├── internal/
│   ├── config/                       # Business YAML loading and validation
│   ├── prompt/                       # System prompt construction
│   ├── session/                      # Call engine, tools and finalization
│   ├── realtime/                     # OpenAI Realtime client
│   ├── livekit/                      # LiveKit worker, audio, SIP and egress
│   ├── messaging/                    # File, webhook and email message delivery
│   └── ...                           # booking, dtmf, email, intakes, retention, transcripts, etc.
├── configs/businesses/               # Example and local business YAML files
├── docs/                             # Public documentation
├── PARITY.md                         # Ported, partial and omitted features
└── DECISIONS.md                      # Design decisions and behavior differences
```

Tests are named `*_test.go` and live next to the code they test.

---

## Running the Agent Locally

### Running in the Foreground

```bash
RECEPTIONIST_CONFIG=my-test aireceptionist serve
```

Rebuild and restart the binary after changing Go code; there is no hot reload. `dev` is an alias for `serve` and behaves identically. Upstream's development worker watchdog is not ported (see [PARITY.md](../PARITY.md)).

The worker registers as `receptionist` by default so it matches production dispatch rules. For local LiveKit Playground testing without named dispatch, run that process with an empty value:

```bash
RECEPTIONIST_AGENT_NAME="" aireceptionist serve
```

### Making Test Calls

To test the agent with actual phone calls:

1. Ensure your LiveKit server is running and SIP trunk is configured.
2. Start the agent with `aireceptionist serve`.
3. Call the phone number associated with your SIP trunk.
4. The agent will answer and you can test the conversation.

### Testing Without a Phone

For development without a full SIP setup, you can use:

1. **Offline demo**: `aireceptionist demo --scenario message -v` runs a scripted call with mocks.
2. **LiveKit Meet**: Connect to the same LiveKit room as the agent using a WebRTC client.
3. **LiveKit CLI**: Use `lk room join` to join the room as a participant.

---

## Testing

### Running All Tests

```bash
gofmt -l .
go vet ./...
go test ./...
go test -race ./...
```

`gofmt -l .` prints nothing when all files are formatted. Expected test output: all tests pass. The exact count changes as features are added.

### Running Specific Packages

```bash
# Config tests only
go test ./internal/config -v

# Prompt tests only
go test ./internal/prompt -v

# Messaging tests only
go test ./internal/messaging -v
```

### Running a Single Test

```bash
go test ./internal/config -run '^TestExampleConfigsLoad$' -v
```

### LiveKit Integration Test

Start a local LiveKit development server and run the opt-in integration test:

```bash
livekit-server --dev --bind 127.0.0.1 &
LIVEKIT_INTEGRATION=1 go test -tags integration ./internal/livekit -run Integration -v
```

### Test Coverage

The test suite covers config validation, prompt construction, call lifecycle, message channels, email senders/templates, Google Calendar booking, recording, retention, transcripts, and session tool behavior. To see coverage:

```bash
go test -cover ./...
```

### Writing New Tests

Place a `*_test.go` file next to the code under test. For example, save this as `internal/prompt/business_name_test.go`:

```go
package prompt_test

import (
	"strings"
	"testing"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/prompt"
)

func TestPromptIncludesBusinessName(t *testing.T) {
	cfg, err := config.Load("../../configs/businesses/example-dental.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Business.Name = "Test Business"

	result := prompt.BuildSystemPrompt(cfg)
	if !strings.Contains(result, "Test Business") {
		t.Errorf("prompt does not include the business name")
	}
}
```

**Testing guidelines**:
- Each test should verify one specific behavior.
- Use descriptive test names that explain what is being tested.
- Use `config.Load` or `config.Parse` for creating test configs, and `t.Setenv` for environment variables.
- Use mocks at provider boundaries (`realtime`, `telephony`, `email`, `booking`) instead of real services.
- Keep tests independent — no shared mutable state between tests.
- Test both happy paths and error cases.

---

## Code Organization

### internal/config

**Responsibility**: Define, load and validate configuration data structures.

**Key types and their relationships**:

```text
config.BusinessConfig (top-level)
├── Business: BusinessInfo
│   ├── Name: string
│   ├── Type: string
│   └── Timezone: string
├── Voice: VoiceConfig
│   └── VoiceID: string (default "marin")
├── Greeting: string
├── Personality: string
├── Hours: WeeklyHours
│   └── Monday..Sunday: *DayHours
│       ├── Open: string  (HH:MM)
│       └── Close: string (HH:MM)
├── AfterHoursMessage: string
├── Routing: []RoutingEntry
├── FAQs: []FAQEntry
└── Messages: MessagesConfig
    └── Channels: []MessageChannel
```

**Key patterns**:
- Struct fields carry YAML tags that map to business configuration keys.
- `config.Parse` expands environment references, decodes YAML, applies defaults and calls `Validate`.
- `config.Load` reads a file and calls `config.Parse`.
- Defaults and validation are in `internal/config/validate.go`. A `nil` day in `WeeklyHours` means closed.
- CLI application settings, separate from business YAML, are handled in `cmd/aireceptionist/settings.go`.

### internal/prompt

**Responsibility**: Transform a `config.BusinessConfig` into a comprehensive LLM system prompt.

**Key function**: `prompt.BuildSystemPrompt(c *config.BusinessConfig) string`

The prompt is constructed by assembling sections:
1. Role definition (business name and type)
2. Personality block
3. Hours schedule (formatted as a readable list)
4. After-hours instructions
5. Routing information (department names and descriptions)
6. Tool usage guidelines
7. FAQ knowledge base
8. Behavioral constraints

**Design notes**:
- The prompt is a plain string, built by concatenating sections.
- Each section is clearly delimited so the LLM can parse it reliably.
- FAQ content is duplicated in the prompt (in addition to being available via the `lookup_faq` tool) so the LLM can answer common questions without a tool call.

### internal/messaging

**Responsibility**: Model and deliver caller messages.

**Key components**:
- `messaging.Message`: message data recorded for a caller.
- `messaging.Dispatcher`: fans out to configured channels.
- `messaging.FileChannel`: writes JSON files.
- `messaging.WebhookChannel`: POSTs JSON with retry/failure recording.
- `messaging.EmailChannel`: sends message emails through `internal/email` (SMTP or Resend).

The CLI creates these channels in `buildDispatcher` (`cmd/aireceptionist/main.go`).

**Design notes**:
- File/webhook delivery occurs during `take_message`; email delivery can be deferred to call end to include the full transcript.
- Failed background channel delivery writes `.failures/` records. List them with `aireceptionist messages list-failures`.

### Worker and session

**Responsibility**: `cmd/aireceptionist` and `internal/session` orchestrate everything — load config, build prompt, connect to LiveKit and OpenAI, handle calls.

**Key components**:

1. **`selectConfig`**: Resolves which YAML config to use.
   - Checks job metadata for the `"config"` key.
   - Falls back to `RECEPTIONIST_CONFIG`.
   - Then falls back to the first YAML file alphabetically in the config directory.

2. **`session.Call`**: The call engine:
   - `Run`: Runs the call and finalizes it.
   - `ToolDefs`: Defines the function tools exposed to the model.
   - `execTool`: Dispatches tool calls such as `lookup_faq`, `transfer_call`, `take_message` and `get_business_hours`.
   - `transfer`: Initiates a SIP transfer through the telephony transport.
   - `finalize`: Stops recording, writes transcripts and sends call-end email.

3. **`runServe`**: Connects the LiveKit worker in `internal/livekit` to a handler that creates one `session.Call` per job.

4. **Entry point**: `aireceptionist serve`, defined as a Cobra command in `cmd/aireceptionist/cli.go`.

---

## Adding a New Function Tool

Function tools are defined in `internal/session/tools.go` and exposed to the OpenAI Realtime model. Here is how to add a new one:

### Step 1: Define the Tool

Add an entry to the initial list in `ToolDefs`. The description is sent to the LLM; make it clear and specific about when to use the tool.

```go
{Name: "get_business_name", Description: "Get the name of the business.", Parameters: obj(map[string]any{})},
```

### Step 2: Handle the Tool Call

Add a case to the `switch name` statement in `Call.execTool`:

```go
case "get_business_name":
	return "The business is called " + c.cfg.Business.Name + "."
```

Inside `execTool`, read string arguments with `s("argument_name")` and boolean arguments with `b("argument_name")`. For a conditional tool, omit it based on the business config, as `ToolDefs` does for calendar and intake tools.

### Step 3: Update the System Prompt

In `BuildSystemPrompt` in `internal/prompt/prompt.go`, add instructions for when and how the LLM should use the new tool. The function has separate prompts for normal and intake-only modes; update each one that should include the tool. For example, concatenate an additional block into the normal prompt's returned expression the same way `calendarBlock(c)` is included:

```go
func myToolBlock(c *config.BusinessConfig) string {
	return `
## My New Tool
Use the get_business_name function when the caller asks...
`
}
```

### Step 4: Add Configuration (if needed)

If the tool needs configuration data, add new fields to the appropriate struct in `internal/config/config.go`, as described in the next section. Update the YAML example and documentation accordingly.

### Step 5: Write Tests

Add tests to verify:
- The tool returns correct results for valid inputs.
- The tool handles edge cases and errors gracefully.
- The system prompt includes the tool instructions.
- Any new config fields validate correctly.

Run `aireceptionist tools` to list the tools exposed for each business.

---

## Adding a New Configuration Field

### Step 1: Add the Struct Field

In `internal/config/config.go`, add the field to `BusinessConfig` or to the relevant nested struct:

```go
type NewFeatureConfig struct {
	Enabled  bool   `yaml:"enabled"`
	SettingA string `yaml:"setting_a"`
	SettingB int    `yaml:"setting_b"`
}
```

```go
// Add to BusinessConfig:
NewFeature *NewFeatureConfig `yaml:"new_feature"`
```

Use a pointer for an optional section. Set defaults in `applyDefaults` and add validation to `Validate` in `internal/config/validate.go`. The decoder ignores unknown YAML keys, so a misspelled tag will not produce a load error; cover new fields with a test.

### Step 2: Update the YAML Example

Add the field to `configs/businesses/example-dental.yaml`:

```yaml
# ... existing config ...

new_feature:
  enabled: true
  setting_a: "custom_value"
  setting_b: 20
```

### Step 3: Use the Field

Reference the new field wherever it is needed (`internal/session`, `internal/prompt`, etc.):

```go
if c.NewFeature != nil && c.NewFeature.Enabled {
	// Use the new configuration: c.NewFeature.SettingA
}
```

### Step 4: Write Tests

In `internal/config/config_test.go`, add tests. For example, if the feature section above was added:

```go
func TestNewFeatureConfig(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "configs", "businesses", "example-dental.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.NewFeature != nil {
		t.Errorf("omitted section should be nil")
	}

	custom := append(b, []byte(`
new_feature:
  enabled: true
  setting_a: custom_value
`)...)
	cfg, err = Parse(custom)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.NewFeature == nil || !cfg.NewFeature.Enabled || cfg.NewFeature.SettingA != "custom_value" {
		t.Errorf("custom values were not loaded: %+v", cfg.NewFeature)
	}

	invalid := append(append([]byte(nil), b...), []byte(`
new_feature:
  setting_b: not-a-number
`)...)
	if _, err := Parse(invalid); err == nil {
		t.Error("expected an error for an invalid value")
	}
}
```

---

## Coding Standards

### Go Style

- Format all Go code with `gofmt` and run `go vet ./...`.
- Document exported functions and types with comments that begin with the name.
- Keep provider-specific code behind interfaces, as described in [DECISIONS.md](../DECISIONS.md) #7.

### Naming Conventions

| Kind | Convention | Example |
|------|-----------|---------|
| Exported functions and types | `PascalCase` | `BuildSystemPrompt`, `BusinessConfig` |
| Unexported functions and variables | `camelCase` | `selectConfig` |
| Packages | lowercase, short | `internal/config` |
| Files | lowercase | `finalize.go`, `finalize_test.go` |
| YAML configuration keys | `snake_case` | `away_seconds` |
| Config slugs | `kebab-case` or `snake_case` | `example-dental` |

### Error Handling

- Validate inputs early (at config load time, not mid-call).
- Sanitize error messages before returning them to the LLM (no stack traces, no internal paths).
- Pass `context.Context` to network and other blocking operations so calls can be cancelled.
- Log errors with enough context for debugging.

### Security

- Decode YAML into typed structs (`config.BusinessConfig`) rather than executing or trusting arbitrary input.
- Validate file paths and config slugs before use.
- Do not log sensitive data (API keys, caller phone numbers in production).
- Validate external input, including tool arguments received from the model.

---

## Dependency Management

Dependencies are defined in `go.mod`, with checksums in `go.sum`. Commit both files together.

### Adding a Dependency

1. Add the dependency, for example `go get gopkg.in/yaml.v3`, and use it in code.
2. Clean up the module files: `go mod tidy`
3. Verify tests still pass: `go test ./...`
4. Document why the dependency was added in your commit message.

### Dependency Philosophy

- Minimize dependencies. Each dependency is a maintenance burden and attack surface.
- Prefer well-maintained, widely-used packages.
- Review changes to `go.mod` and `go.sum` before upgrading a dependency, especially across major versions.

---

## Contributing

See [CONTRIBUTING.md](../CONTRIBUTING.md) for the project's contribution requirements.

### Getting Started

1. Fork the repository.
2. Create a feature branch: `git checkout -b feature/my-feature`
3. Make your changes.
4. Run all tests: `go test ./...`
5. Commit with a descriptive message.
6. Push and open a pull request.

### Pull Request Guidelines

- **One feature per PR**. Keep pull requests focused and reviewable.
- **Include tests** for new functionality.
- **Update documentation** if your change affects user-facing behavior.
- **Describe the "why"** in your PR description, not just the "what."
- **All tests must pass** before merging.

### Commit Message Style

```text
Add FAQ fallback behavior for unmatched questions

When lookup_faq finds no substring match, it now returns a message
that instructs the LLM to use its system prompt knowledge instead
of saying "I don't know."
```

- First line: imperative mood, under 72 characters.
- Blank line, then explanation of the change if needed.
- Focus on why the change was made, not just what changed.

### Areas for Contribution

The following areas are particularly welcome for contributions:

- **Additional message channels**: Add new `messages.channels` implementations as needed.
- **Call recordings**: Improve the LiveKit Egress recording integration.
- **Email notifications**: Add email delivery method for messages.
- **New SIP trunk providers**: Add setup documentation for providers beyond Twilio/Telnyx.
- **Test coverage**: Add more edge case tests.
- **Performance profiling**: Identify and optimize latency bottlenecks.
- **Admin dashboard**: Web UI for managing configurations and viewing call history.

---

## Common Development Tasks

### Resetting the Message Directory

```bash
rm -f messages/*.json
```

### Validating a Config File Without Starting the Agent

```bash
aireceptionist config check configs/businesses/my-business.yaml
```

### Inspecting the Generated System Prompt

Create `cmd/printprompt/main.go`:

```go
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/prompt"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: printprompt <business.yaml>")
	}
	cfg, err := config.Load(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(prompt.BuildSystemPrompt(cfg))
}
```

Run it from the repository root:

```bash
go run ./cmd/printprompt configs/businesses/example-dental.yaml
```

This small program reads the working environment and does not load `.env` itself.

### Running Tests with Output

```bash
go test ./... -v
```

---

_Adapted from [kirklandsig/AIReceptionist](https://github.com/kirklandsig/AIReceptionist) (AGPL-3.0) at `af66c9f`; modified for the Go port._
