# Docker deployment

Run ai-receptionist-go as a container with Docker Compose. The same [Dockerfile](../Dockerfile) is used by the release workflow (which publishes `ghcr.io/apex-nerd-labs/ai-receptionist-go`) and by local builds, so there is only one image definition.

The Compose files live in the repository root:

| File | Purpose |
|---|---|
| `compose.yml` | Production service `aireceptionist`. |
| `compose.local.yml` | Optional. Adds a `livekit/livekit-server --dev` container (profile `local`) and points the worker at it. |
| `compose.build.yml` | Optional. Builds the image from the local source instead of pulling from GHCR. |

`compose.local.yml` and `compose.build.yml` are never loaded automatically. Use them only when you pass `-f`.

## What the service does

- Runs `aireceptionist serve` as UID/GID 10001.
- Publishes no ports. The worker only makes outbound connections to LiveKit and the AI providers, so it does not need a reverse proxy. On servers that run Traefik on an external `proxy` network (for example racknerd-large), leave this service off that network unless an HTTP endpoint is added later.
- Restarts unless stopped, and rotates logs with the `json-file` driver (10 MB per file, 3 files).
- Has a healthcheck (see [Healthcheck](#healthcheck)).

## First-time setup

1. Get the Compose files, either by cloning the repository or by downloading `compose.yml` (and the optional files) from it.
2. Create the environment file and a business config:

   ```bash
   cp .env.example .env
   # edit .env: LIVEKIT_URL, LIVEKIT_API_KEY, LIVEKIT_API_SECRET, OPENAI_API_KEY, ...
   cp configs/businesses/example-dental.yaml configs/businesses/my-business.yaml
   # edit my-business.yaml, or set RECEPTIONIST_CONFIG=my-business in .env
   ```

   `.env` is optional for Compose itself (it is marked not required), but `serve` exits if the LiveKit settings are missing.
3. If a business uses credential files (for example Google Calendar), put them in `./secrets`. The directory is mounted read-only at `/app/secrets`. If `./secrets` does not exist, Docker creates it.
4. While the GHCR package is private, log in first: `docker login ghcr.io` with a token that has `read:packages`.
5. Start it:

   ```bash
   docker compose pull && docker compose up -d
   docker compose ps
   ```

## Data and ownership

| Host | Container | Mode |
|---|---|---|
| `./configs/businesses` | `/app/configs/businesses` | bind mount, read-only |
| `./secrets` | `/app/secrets` | bind mount, read-only |
| named volume `messages` | `/app/messages` | read-write |
| named volume `transcripts` | `/app/transcripts` | read-write |
| named volume `recordings` | `/app/recordings` | read-write |
| named volume `intakes` | `/app/intakes` | read-write |
| named volume `runtime` | `/app/runtime` | read-write (heartbeat file, model status) |

New named volumes are created with the ownership of the image directory, which is 10001:10001, so no manual `chown` is needed.

If you replace a named volume with a bind mount, for example `./data/messages:/app/messages`, create the directory and give it to UID 10001 first:

```bash
mkdir -p data/messages data/transcripts data/recordings data/intakes data/runtime
sudo chown -R 10001:10001 data
```

The business YAML files can point message, transcript, recording and intake paths elsewhere. If they do, mount those paths too and give them to UID 10001.

## Updating to a new version

Pin the version in the shell or in a `.env` file next to `compose.yml` (Compose reads `AIRECEPTIONIST_VERSION` from there for image interpolation; the container environment comes from the `env_file`). Without a pin, `latest` is used.

```bash
export AIRECEPTIONIST_VERSION=0.1.0
docker compose pull
docker compose up -d
docker compose ps
```

Image tags have no `v` prefix. `docker compose up -d` recreates the container only when the image changed. Volumes are kept.

## Logs

```bash
docker compose logs -f aireceptionist
docker compose logs --since 1h aireceptionist
```

## Backup

Stop the service first so files are not copied while they are written, then archive each volume:

```bash
docker compose stop aireceptionist
for v in messages transcripts recordings intakes runtime; do
  docker run --rm -v "aireceptionist_${v}:/data:ro" -v "$PWD/backup:/backup" debian:trixie-slim \
    tar -czf "/backup/${v}.tar.gz" -C /data .
done
docker compose start aireceptionist
```

The volume names use the Compose project name, `aireceptionist` by default (`docker volume ls`). Also back up `.env`, `configs/businesses` and `secrets` securely; they contain credentials.

## Generic LLM environment variables

By default the container uses OpenAI Realtime (`OPENAI_API_KEY`). To use an OpenAI-compatible or Anthropic-compatible endpoint instead, configure `llm:` in your business YAML or pass environment variables in `.env`:

| Variable | Description |
|----------|-------------|
| `AIRECEPTIONIST_LLM_PROVIDER` | `realtime` (default), `openai`, or `anthropic` |
| `AIRECEPTIONIST_LLM_BASE_URL` | Custom base URL (e.g. `https://openrouter.ai/api/v1`, `http://host.docker.internal:11434/v1`) |
| `AIRECEPTIONIST_LLM_MODEL` | Model name |
| `AIRECEPTIONIST_LLM_API_KEY_ENV` | Env var holding the API key (e.g. `ANTHROPIC_API_KEY`, `OPENROUTER_API_KEY`) |
| `AIRECEPTIONIST_LLM_API_KEY_FILE` | File inside the mounted `/app/secrets` directory (e.g. `/app/secrets/anthropic.key`) |
| `AIRECEPTIONIST_LLM_TIMEOUT` | Request timeout in seconds |
| `AIRECEPTIONIST_LLM_MAX_TOKENS` | Max output tokens |
| `AIRECEPTIONIST_LLM_TEMPERATURE` | Sampling temperature |

| `AIRECEPTIONIST_STT_PROVIDER` | `openai` (default) or `deepgram` |
| `AIRECEPTIONIST_STT_MODEL` / `AIRECEPTIONIST_STT_LANGUAGE` | STT model (e.g. `nova-3`) and language code |
| `AIRECEPTIONIST_TTS_PROVIDER` | `openai` (default), `elevenlabs`, or `cartesia` |
| `AIRECEPTIONIST_TTS_MODEL` / `AIRECEPTIONIST_TTS_VOICE` | TTS model (e.g. `eleven_flash_v2_5`, `sonic-3.6`) and voice ID |
| `DEEPGRAM_API_KEY` / `ELEVENLABS_API_KEY` / `CARTESIA_API_KEY` | Provider API keys (or mount files under `/app/secrets`) |

Smoke-test the configured endpoints inside the container:

```bash
docker compose run --rm aireceptionist llm test --business example-llm-anthropic --tools
docker compose run --rm aireceptionist stt test --business example-llm-deepgram-cartesia --file /app/runtime/in.wav
docker compose run --rm aireceptionist tts test --business example-llm-deepgram-cartesia --text "Hello!" --out /app/runtime/sample.wav
```

## Check configuration in the container

```bash
docker compose run --rm aireceptionist config check configs/businesses/my-business.yaml
docker compose run --rm aireceptionist demo
docker compose run --rm aireceptionist version
```

`config check` needs every `${VAR}` referenced by the YAML to be set, from `.env` or `-e`.

## Healthcheck

The worker does not expose an HTTP endpoint. Instead, `serve` writes the heartbeat file `runtime/aireceptionist.health` as soon as it registers with LiveKit and refreshes it every 10 seconds while that connection stays registered. It removes the file when it shuts down cleanly.

`aireceptionist health` exits 0 when the file exists and is at most 45 seconds old, and 1 otherwise. The Dockerfile `HEALTHCHECK` and `compose.yml` run it every 30 seconds, with a 30 second start period and 3 retries, so the container turns `unhealthy` about two minutes after the worker loses LiveKit.

```bash
docker compose ps                                  # STATUS shows (healthy) or (unhealthy)
docker inspect --format '{{.State.Health.Status}}' "$(docker compose ps -q aireceptionist)"
docker compose exec aireceptionist aireceptionist health
```

Docker does not restart an unhealthy container by itself; `restart: unless-stopped` only restarts a container that exits. An unhealthy container usually means LiveKit is unreachable or the credentials are wrong; check the logs.

Change the file location with `AIRECEPTIONIST_HEALTH_FILE`, and the age limit with `aireceptionist health --max-age`.

## Local development with a dev LiveKit server

```bash
docker compose -f compose.yml -f compose.local.yml --profile local up -d --build
docker compose -f compose.yml -f compose.local.yml --profile local ps
docker compose -f compose.yml -f compose.local.yml --profile local down
```

Add `compose.build.yml` as well to build from source (see below). The override sets `LIVEKIT_URL=ws://livekit:7880` and the dev server's built-in credentials `devkey` / `secret`, which override `.env`. The dev server's port 7880 is published on `127.0.0.1` only, for local tools. To place a test call you still need SIP configuration; see the telephony docs.

## Build from source

```bash
docker compose -f compose.yml -f compose.build.yml up -d --build
```

This builds `ai-receptionist-go:${AIRECEPTIONIST_VERSION:-local}` from the local `Dockerfile` and does not pull from GHCR.
