# Penny

**A *Penny* for your thoughts?**

Penny is a cost-aware routing and load-balancing layer below OpenCode that prefers local LLMs when possible and only delegates to frontier models when it makes sense.

As coding agents become the norm, token usage compounds fast. Penny keeps those costs under control by routing simple prompts to a local LLM through Ollama or llama.cpp, then escalating complex tasks to Claude, Codex, or Gemini only when needed. A small local classifier decides which tier fits each request.

Penny exposes an OpenAI-compatible proxy for OpenCode. The server classifies each chat request, applies routing overrides, balances weighted model candidates, and streams the chosen backend as OpenAI-style SSE.

## Run

```powershell
go run .
```

The default server address is `http://localhost:3999/v1`.

For request-level debugging, start with verbose logging:

```powershell
go run . --verbose
```

Verbose mode prints requests, classifier prompts, routing decisions, downstream payloads, CLI adapter calls, and stream errors to stderr. You can also enable it with `ROUTER_VERBOSE=true`.

## Local Runtime

On startup, Penny inventories local hardware, chooses a classifier model unless `OLLAMA_CLASSIFIER_MODEL` is set, and checks local runtimes:

- `ollama`: installed binary, running `/api/tags`, classifier model availability, chat model list
- `llama.cpp`: installed binary hints, optional OpenAI-compatible server at `LLAMA_CPP_BASE_URL`

The automatic Ollama classifier policy is conservative: `qwen3:8b` for GPUs with at least 12GB VRAM, `qwen3:4b` for at least 6GB VRAM, and `phi3:mini` below that.

Startup detects GPU vendor, VRAM, and compute backends. NVIDIA GPUs require CUDA; AMD GPUs require ROCm/HIP or OpenCL. If a GPU is detected without its compute backend, startup exits instead of silently using CPU-only inference. Set `ROUTER_ALLOW_MISSING_GPU_COMPUTE=true` only when CPU-only inference is intentional.

Startup pulls and warms the selected classifier model through Ollama. Set `ROUTER_SKIP_WARMUP=true` to skip pull/warmup.

```env
OLLAMA_CLASSIFIER_TIMEOUT=15s
OLLAMA_KEEP_ALIVE=30m
```

If no local classifier runtime is ready, Penny logs a warning and keeps running. Classification falls back to the selected local chat runtime when available, otherwise Claude. Set `ROUTER_REQUIRE_LOCAL_CLASSIFIER=true` to fail startup instead. `ROUTER_REQUIRE_OLLAMA=true` is still accepted as an Ollama-specific alias.

If multiple local chat runtimes are running, Penny prompts you to choose one. In non-interactive runs it uses the first detected runtime.

```env
ROUTER_LOCAL_RUNTIME=ollama
ROUTER_NO_PROMPT=true
```

## Build

```powershell
go build -o penny.exe .
```

Claude routes use the local `claude` CLI by default. If you want Docker isolation instead, build the optional repo-owned image:

```powershell
docker build -t penny/claude-code:latest -f docker/claude-code.Dockerfile .
```

Then set:

```env
CLAUDE_CODE_IMAGE=penny/claude-code:latest
```

Dockerized AI tools do not have their own credential store. Penny reads API keys from the host environment and injects them into containers at runtime:

| Tool | Host env var | Injected as |
|------|-------------|-------------|
| Claude (`CLAUDE_CODE_IMAGE`) | `ANTHROPIC_API_KEY` | `ANTHROPIC_API_KEY` |
| Codex (`CODEX_DOCKER_IMAGE`) | `OPENAI_API_KEY` | `CODEX_API_KEY` |
| Gemini (`GEMINI_DOCKER_IMAGE`) | `GEMINI_API_KEY` | `GEMINI_API_KEY` |

## Test

```powershell
go test ./...
```

## Test With OpenCode

Start Penny from this repository:

```powershell
go run .
```

The included `opencode.json` points OpenCode at `http://localhost:3999/v1` with model `router/auto`. The provider key remains `router` so existing OpenCode model references keep working.

In another terminal, verify that OpenCode can see the Penny model:

```powershell
opencode models router
```

Run a simple prompt through Penny:

```powershell
opencode run "write a hello world function in python" --model router/auto
```

Force a provider with a leading hint:

```powershell
opencode run "@ollama write a one-line powershell echo command" --model router/auto
opencode run "@claude explain the architecture of this repo" --model router/auto
opencode run "@codex write a small unit test example" --model router/auto
opencode run "@gemini design the dashboard layout" --model router/auto
```

Watch the Penny terminal while each command runs. It logs the chosen backend as:

```text
[router] provider/model - reason
```

Check the endpoint directly:

```powershell
Invoke-RestMethod http://localhost:3999/v1/models
```

`http://localhost:3999` returning `404` is expected; only `/v1/models`, `/v1/usage`, and `/v1/chat/completions` are served.

## Configuration

Environment variables can be provided directly or through `.env`:

```env
ANTHROPIC_API_KEY=
OPENAI_API_KEY=
GEMINI_API_KEY=
CLAUDE_CODE_IMAGE=
CODEX_DOCKER_IMAGE=openai/codex
GEMINI_DOCKER_IMAGE=
OLLAMA_BASE_URL=http://localhost:11434
OLLAMA_CLASSIFIER_MODEL=
OLLAMA_CLASSIFIER_TIMEOUT=15s
OLLAMA_KEEP_ALIVE=30m
LLAMA_CPP_BASE_URL=
LLAMA_CPP_MODEL=
ROUTER_LOCAL_RUNTIME=
ROUTER_NO_COLOR=false
ROUTER_NO_PROMPT=false
ROUTER_OUTPUT_FORMAT=auto
ROUTER_REQUIRE_LOCAL_CLASSIFIER=false
ROUTER_REQUIRE_OLLAMA=false
ROUTER_SKIP_WARMUP=false
ROUTER_ALLOW_MISSING_GPU_COMPUTE=false
ROUTER_VERBOSE=false
ROUTER_PORT=3999
ROUTER_USAGE_DB=.penny/usage.sqlite
ROUTER_USAGE_WINDOW=1h
ROUTER_USAGE_SQLITE=true
```

Usage metrics are stored in SQLite at `ROUTER_USAGE_DB`. Set `ROUTER_USAGE_SQLITE=false` to keep metrics in memory. Penny falls back to memory if SQLite cannot be opened.

```powershell
Invoke-RestMethod http://localhost:3999/v1/usage
```

## Releases

Download builds from the GitHub releases page:

https://github.com/sasin91/penny/releases
