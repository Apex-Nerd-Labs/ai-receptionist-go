# ChatGPT OAuth Setup

The ChatGPT/Codex sign-in path for OpenAI Realtime is **not ported** to the Go version. Upstream deprecated it because, since 2026-06-03, the GA Realtime API no longer accepts ChatGPT/Codex OAuth tokens. See [PARITY.md](../PARITY.md).

Use a standard OpenAI API key instead. Set `OPENAI_API_KEY` in the environment or in `.env`, and use `api_key` authentication in the business YAML:

```yaml
voice:
  auth:
    type: api_key
    env: OPENAI_API_KEY
```

If no `voice.auth` is set, the worker also uses `OPENAI_API_KEY`. See [Configuration Reference](configuration-reference.md#voice).

---

_Adapted from [kirklandsig/AIReceptionist](https://github.com/kirklandsig/AIReceptionist) (AGPL-3.0) at `af66c9f`; modified for the Go port._
