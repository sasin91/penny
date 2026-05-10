# AI Router

AI costs are rising. As coding agents become the norm, token usage compounds fast — context windows grow, multi-step tasks chain, and frontier model prices follow. For individuals, startups, and small teams without enterprise contracts, this adds up quickly.

AI Router cuts those costs by routing each request to the cheapest model that can handle it. Simple prompts go to a local LLM through Ollama or llama.cpp. Complex tasks escalate to Claude, GPT-4o, or Gemini only when needed. A small local classifier decides which tier fits each request.

OpenAI-compatible routing proxy for opencode. The server classifies each chat request with ollama, applies routing overrides, and streams the chosen backend as OpenAI-style SSE.

## Run

```powershell
go run .
```

The default server address is `http://localhost:3999/v1`.

The router records token usage and balances normal classifier-selected routes across weighted model candidates. Explicit provider hints and fallback routes remain hard routing decisions.

For request-level debugging, start with verbose logging:

```powershell
go run . --verbose
```

Verbose mode prints requests, classifier prompts, routing decisions, downstream payloads, CLI adapter calls, and stream errors to stderr. You can also enable it with `ROUTER_VERBOSE=true`.

On startup, the router inventories local hardware, chooses a classifier model unless `OLLAMA_CLASSIFIER_MODEL` is set, and checks local runtimes:

- `ollama`: installed binary, running `/api/tags`, classifier model availability, chat model list
- `llama.cpp`: installed binary hints, optional OpenAI-compatible server at `LLAMA_CPP_BASE_URL`

The automatic Ollama classifier policy is conservative: `qwen3:8b` for GPUs with at least 12GB VRAM, `qwen3:4b` for at least 6GB VRAM, and `phi3:mini` below that.

Startup detects GPU vendor, VRAM, and compute backends. NVIDIA GPUs require CUDA; AMD GPUs require ROCm/HIP or OpenCL. If a GPU is detected without its compute backend, startup exits instead of silently using CPU-only inference. Set `ROUTER_ALLOW_MISSING_GPU_COMPUTE=true` only when CPU-only inference is intentional.

Startup pulls and warms the selected classifier model through Ollama. Set `ROUTER_SKIP_WARMUP=true` to skip pull/warmup.

Classifier calls disable Qwen3 thinking mode, cap output to small JSON, and keep the model resident for `OLLAMA_KEEP_ALIVE`. Tune classifier latency with:

```env
OLLAMA_CLASSIFIER_TIMEOUT=15s
OLLAMA_KEEP_ALIVE=30m
```

If no local classifier runtime is ready, the router logs a warning and keeps running. Classification falls back to the selected local chat runtime when available, otherwise Claude. Set `ROUTER_REQUIRE_LOCAL_CLASSIFIER=true` to fail startup instead. `ROUTER_REQUIRE_OLLAMA=true` is still accepted as an Ollama-specific alias.

Startup output is color coded by default. Set `ROUTER_NO_COLOR=true` or `NO_COLOR=true` to disable ANSI colors.

When the router detects an AI harness or CI, it switches to JSONL output. Detection checks Codex, Claude Code, opencode, Cursor, GitHub Actions, and generic CI. Override output with:

```env
ROUTER_OUTPUT_FORMAT=auto
```

Supported values are `auto`, `pretty`, `plain`, and `jsonl`.

If multiple local chat runtimes are running, the router prompts you to choose one. In non-interactive runs it uses the first detected runtime. Override selection with:

```env
ROUTER_LOCAL_RUNTIME=ollama
```

or:

```env
ROUTER_LOCAL_RUNTIME=llama.cpp
```

Set `ROUTER_NO_PROMPT=true` to skip interactive selection.

To pin a classifier model, set:

```env
OLLAMA_CLASSIFIER_MODEL=phi3:mini
```

## Build

```powershell
go build -o ai-router.exe .
```

Claude routes use the local `claude` CLI by default. If you want Docker isolation instead, build the optional repo-owned image:

```powershell
docker build -t ai-router/claude-code:latest -f docker/claude-code.Dockerfile .
```

Then set:

```env
CLAUDE_CODE_IMAGE=ai-router/claude-code:latest
```

## Docker authentication

Dockerized AI tools do not have their own credential store. The router reads API keys from the host environment and injects them into containers at runtime:

| Tool | Host env var | Injected as |
|------|-------------|-------------|
| Claude (`CLAUDE_CODE_IMAGE`) | `ANTHROPIC_API_KEY` | `ANTHROPIC_API_KEY` |
| Codex (`CODEX_DOCKER_IMAGE`) | `OPENAI_API_KEY` | `CODEX_API_KEY` |
| Gemini (`GEMINI_DOCKER_IMAGE`) | `GEMINI_API_KEY` | `GEMINI_API_KEY` |

Set the relevant keys in `.env` or your shell before starting the router. Missing keys are passed as empty values and the tool inside the container will fail authentication.

## Test

```powershell
go test ./...
```

## Test with opencode

Start the router from this repository:

```powershell
cd C:\Users\Jonas\Code\ai-router; go run .
```

The included `opencode.json` points opencode at `http://localhost:3999/v1` with model `router/auto`. The `models.auto` entry is required because opencode resolves custom provider models from config, not live `/v1/models` discovery.

In another terminal, verify that opencode can see the router model:

```powershell
cd C:\Users\Jonas\Code\ai-router; opencode models router
```

Run a simple prompt through the router:

```powershell
cd C:\Users\Jonas\Code\ai-router; opencode run "write a hello world function in python" --model router/auto
```

Force a provider with a leading hint:

```powershell
cd C:\Users\Jonas\Code\ai-router; opencode run "@ollama write a one-line powershell echo command" --model router/auto
cd C:\Users\Jonas\Code\ai-router; opencode run "@claude explain the architecture of this repo" --model router/auto
cd C:\Users\Jonas\Code\ai-router; opencode run "@codex write a small unit test example" --model router/auto
cd C:\Users\Jonas\Code\ai-router; opencode run "@gemini design the dashboard layout" --model router/auto
```

Watch the router terminal while each command runs. It logs the chosen backend as:

```text
[router] provider/model - reason
```

Check the router endpoint directly:

```powershell
Invoke-RestMethod http://localhost:3999/v1/models
```

`http://localhost:3999` returning `404` is expected; only `/v1/models` and `/v1/chat/completions` are served.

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
ROUTER_USAGE_DB=.ai-router/usage.sqlite
ROUTER_USAGE_WINDOW=1h
ROUTER_USAGE_SQLITE=true
```

Usage metrics are stored in SQLite at `ROUTER_USAGE_DB`. Set `ROUTER_USAGE_SQLITE=false` to keep metrics in memory. The router falls back to memory if SQLite cannot be opened. Recent usage is available at:

```powershell
Invoke-RestMethod http://localhost:3999/v1/usage
```

## Local model runtime

The router expects external local runtimes to serve local models. Ollama is the classifier backend today. llama.cpp can be detected as an already-running OpenAI-compatible server by setting:

```env
LLAMA_CPP_BASE_URL=http://localhost:8080/v1
```

Bundling llama.cpp would require platform-specific binaries, model downloads, CPU/GPU build selection, process management, and model path configuration. Keeping runtimes external is simpler for now.
