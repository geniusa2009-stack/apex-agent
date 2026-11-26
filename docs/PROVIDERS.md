# Model providers: setup and routing

APEX talks to four provider families. Any subset can be configured; with none, deterministic tools still work (code validation/execution, browser control, search with extractive answers, memory) and answers say that no model was available.

## Setup

| Provider | Configure | Notes |
|---|---|---|
| Groq | `GROQ_API_KEY` (optional `GROQ_MODEL`, default `llama-3.3-70b-versatile`) | OpenAI-compatible API. Fast. |
| Google Gemini | `GEMINI_API_KEY` (optional `GEMINI_MODEL`, default `gemini-2.5-flash`) | Large context, strong Arabic. |
| Cohere | `COHERE_API_KEY` (optional `COHERE_MODEL`, default `command-a-03-2025`) | |
| Ollama (local) | Run Ollama; `ollama pull qwen2.5-coder:3b` (optional `OLLAMA_MODEL`, `OLLAMA_EXTRA_MODELS`) | Free, private, slower on 8 GB machines. Extra models are routed as `ollama/<model>`. |

Put keys in `.env` (never committed) or the environment. Keys are never logged, never stored, never returned by the API (`TestProvidersEndpointNeverExposesKeys`).

Check status: `GET /api/v1/providers`, or the **AI providers** panel in the dashboard, which also shows success rate by task type and has Enable/Disable buttons (`POST /api/v1/providers/{name}/enable|disable`).

## How a request is routed

For each model call the router ranks the providers that are configured, enabled, not circuit-open, fit the **context size** (estimated tokens ≤ the model's context) and are within `APEX_MAX_COST_CLASS`. The score combines:

1. **Capability prior for the task type**: code, reasoning, summarize/chat (reasoning + Arabic), classify.
2. **Difficulty weighting**: simple requests weight speed more; hard ones weight capability more.
3. **Measured success for this task type**: once a provider has at least 3 outcomes for a task type, its success rate moves the score; measurements override priors.
4. **Latency** (EWMA) and speed class.
5. **Health**: each consecutive failure lowers the score. After `FailureThreshold` failures the circuit opens; a 429 opens it until the `Retry-After` time; an auth failure opens it for longer.
6. The order in `APEX_PROVIDER_ORDER` breaks ties.

Invalid requests (`ErrInvalidRequest`, e.g. a malformed prompt) are not fanned out to other providers, because they would fail everywhere.

### Liveness

- Every attempt runs under its own deadline: the smaller of `APEX_LLM_CALL_TIMEOUT` and the provider timeout.
- Ollama streams. A call fails as `stalled` when no first token arrives within `OLLAMA_FIRST_TOKEN_TIMEOUT`, or when output stops for `OLLAMA_STALL_TIMEOUT`. A stream that ends early is `incomplete`.
- Failures are classified as timeout, rate limit, auth, server or invalid. Retries use jittered backoff (capped by `APEX_BACKOFF_MAX`), then fall back to the next provider.
- While a call is in flight, the task's `activity` shows `waiting` with the provider, model and attempt number; during backoff it shows `retrying`.

## Measured comparison

`go run ./cmd/apexeval providers` runs identical cases on every configured provider/model:
- JSON classification;
- Arabic restatement;
- code with hidden tests.

Results go to `docs/eval/PROVIDERS.md`. Providers without credentials are reported as **live testing unavailable**. Mock adapter tests (`internal/providers/*_test.go`) check the wire format only; they are never used as evidence of provider quality.
