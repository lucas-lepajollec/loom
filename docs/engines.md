# Local and linked engines

Loom controls external inference engines; it does not implement inference.
llama.cpp remains the common local engine on Linux, macOS and Windows. A
router-capable llama-server starts once and loads models through its API.
The existing llama.cpp parameter/preset and automatic-update workflows are
unchanged.

## Install and start on any supported machine

Open **Engines** in Discussions. Choose **This machine**, a paired Loom Node,
or a saved Linux SSH machine. Loom probes the target OS, architecture, memory,
GPU, and available tools. The engine picker shows **Install and start** with
a recommended model on compatible targets. Other selections show the target's
prerequisites and a guide.

**Install and start** installs the engine and starter model, waits for the
model to be ready, and saves the connection. **Start a discussion** opens the
selected model. **Local** remains the model library, including the Hub.
**Machines** links to Engines with the machine preselected. Existing
`#/engine`, `#/local/engine` and `#/settings/engine` bookmarks redirect to
`#/engines`.

| Engine | Guided targets and starter format |
| --- | --- |
| llama.cpp | Linux, macOS, Windows on supported architectures. Qwen2.5 GGUF. |
| llama.cpp PrismML | Linux, Windows and macOS on supported architectures. PrismML's CUDA, Metal or CPU release, with a pinned CMake fallback. Ternary Bonsai 2.5 27B, or Bonsai 2 9B/4B according to memory. [PrismML releases](https://github.com/PrismML-Eng/llama.cpp/releases/tag/prism-b12128-d7b2896) |
| ik_llama.cpp | Linux, macOS and Windows with Git, CMake and a C++ compiler. On Windows, run Loom with the MSVC compiler on PATH. The official fork currently has source-only releases. Loom builds a pinned revision with the llama.cpp CMake planner, using a CPU build on Windows. Qwen2.5 GGUF. |
| vLLM, SGLang | Linux with a supported CUDA or ROCm GPU and Python or uv. Qwen2.5 safetensors. |
| MLX | Apple Silicon with Python or uv. Qwen2.5 MLX. |
| Ollama | Linux x86-64/ARM64 with tar and zstd, macOS 14+, and Windows x86-64/ARM64. Qwen2.5 tags with checked manifest digests. [Official Linux installation](https://docs.ollama.com/linux#manual-install) · [Official packages](https://github.com/ollama/ollama/releases/tag/v0.40.19) |
| KoboldCpp | Linux x86-64 (glibc 2.28+), Windows x86-64, and Apple Silicon. Loom selects a published CUDA, Vulkan, Metal or CPU build. Qwen2.5 GGUF. [Official binaries](https://github.com/LostRuins/koboldcpp/releases/tag/v1.125.1) |
| TabbyAPI | Linux x86-64, glibc 2.28+, NVIDIA compute capability 8.0+, driver 570+, at least 4 GiB VRAM, Git, and uv or Python 3.12 with venv. Private CUDA 12.8 environment and a Qwen3 EXL3 starter. [TabbyAPI](https://github.com/theroyallab/tabbyAPI) |
| mistral.rs | Linux x86-64/ARM64 (glibc 2.35+) with CPU or a matching CUDA binary, Windows x86-64 CPU, and Apple Silicon on macOS 15+ with Metal. Qwen2.5 GGUF. [Official binaries](https://github.com/EricLBuehler/mistral.rs/releases/tag/v0.9.5) |
| Lemonade | Embeddable package on Linux x86-64/ARM64 (glibc 2.39+), Windows x86-64 and Apple Silicon on macOS 15+. Qwen2.5 GGUF via Lemonade's release-pinned llama.cpp backend, using CPU on Linux/Windows and Metal on Mac. [Embeddable Lemonade](https://github.com/lemonade-sdk/lemonade/tree/v2026.48.3/docs/embeddable) |

Choose **Installation folder** to point Loom at an absolute directory on
that machine. Loom creates a child named after the engine, for example
`llama.cpp`, `ollama` or `prismml-llama.cpp`. New guided installations use
`LOOM_HOME/engine-installs` by default. Loom puts portable binaries, managed
Python environments and guided model downloads beneath the engine's child
folder. It remembers the chosen base per engine on the target. Existing native
binaries and Python environments remain available for installations made before
this workflow. The folder browser works locally and on paired Nodes with the
files module. SSH machines accept a typed path and validate it on the paired
Node. Loom rejects paths into system directories, `..` and pre-existing
engine folders without its ownership marker.

### PrismML and Bonsai

Loom selects a compatible official asset by platform, architecture, CUDA driver
capability and GPU compute capability. Blackwell SM 120 requires CUDA 12.8 or
newer. In the absence of a suitable accelerator, the picker shows a CPU warning.
The 27B recommendation starts at 10 GiB VRAM for NVIDIA, 16 GiB of unified memory
for Metal, or 12 GiB system RAM for CPU. Loom recommends the official Bonsai 2
9B or 4B below those thresholds. PrismML shares llama.cpp's native service and
library, with its own `BIN`. [Backend support](https://github.com/PrismML-Eng/Bonsai-demo/blob/main/BACKEND-SUPPORT.md)

The 27B uses `PTQ1_0` on NVIDIA and CPU, and `PQ2_0` on Metal. The optional MTP
checkpoint replaces the standard file. Both MTP variants are in the same
[official GGUF repository](https://huggingface.co/prism-ml/Ternary-Bonsai-2.5-27B-GGUF).
The MTP preset uses `--spec-type draft-mtp --spec-draft-n-min 0 --spec-draft-n-max 3 --spec-draft-p-min 0.1`.

Loom saves **Thinking** and **Direct** presets. Both use a 32,768-token context,
flash attention, Jinja, top-k 20 and explicit min-p 0. GPU variants offload 99
layers. Thinking uses temperature 1.0 and top-p 0.95. Direct disables reasoning
and uses temperature 0.7, top-p 0.8 and presence penalty 1.5. The local model
inspector reads the configured values and the flags the binary reports.

Loom installs the additional runtimes under `LOOM_HOME/engines` with private
loopback listeners. Ollama uses the official standalone archives and Linux
manual-install layout. Its upstream `install.sh` manages root-owned paths and
can restart the system service. Loom starts its own `ollama serve` and pulls
into its own model store. Ollama and Lemonade preload weights through native
APIs. Downloads and readiness checks run without sending an inference prompt.

The starter estimate leaves headroom for the app, engine and context. It uses
GPU memory, system RAM for CPU, and unified memory for Apple Silicon. Guided
checks also require free disk space, network access to official sources and
working drivers. The new release recipes verify published SHA-256 digests
before unpacking. Pinned GGUF and EXL3 weights are checked against published
hashes. Loom reuses completed installs and model files on retry. TabbyAPI also
resolves its ordinary Python dependencies within its virtual environment.

A Loom Node runs on Linux. A saved SSH machine must support the existing Node
installer and its systemd user service. Confirming the action installs and pairs that service
using the saved SSH connection. Both the main and the node must support the
guided engine API. The main uses the existing machine approval rules for
`node.install`. The node applies its own installation policy as well. The
node's authenticated listener reaches loopback inference on that machine.
See [Loom Node](engine-node.md#ssh-migration-api).

The job shows the current phase and progress when the upstream reports bytes.
Cancellation interrupts the operation and keeps completed downloads and installs.
Cancellation during SSH provisioning may leave an installed Node service. The
new headless recipes keep the current connection while preparing the next model.
Both engines may need memory during the transition. Loom switches the connection
after the model is ready and stops the previous guided subprocess after the
switch. The earlier native workflows may stop an active native or managed
Python process to switch engines. A worker's selection can finish just before
the main instance loses its authenticated stream. The main saves its selected
profile atomically after receiving readiness.

## Find and link an engine

Select an engine in **Install an engine** to see the guide for the selected
machine. The guide provides prerequisites, a copiable command and the official
instructions. Start a model at the default port, then choose **Scan** and
**Connect running engine** on this machine or a paired Node. On Linux SSH,
**Connect running engine** confirms pairing a Node that can discover and link
the server on its loopback address. For custom ports, addresses or API keys,
use **Link** in the Engine catalog and choose a model.

| Engine | Guided manual setup |
| --- | --- |
| LM Studio | Install [llmster](https://lmstudio.ai/docs/developer/core/headless) or the desktop app. Select a runtime, download and load a model, then start the API on port `1234`. The headless bootstrap and runtime selection are managed by LM Studio. |
| Strata | Follow the [desktop or terminal setup](https://github.com/Niko1221/Strata/blob/main/docs/INSTALL.md) and run `strata launch`. The launcher selects its own engine assets and compatible model packs. Port `8080`. |
| Basalt | Choose the [Blackwell build](https://github.com/jesdga95/basalt/blob/main/docs/platforms.md) and a matching `.basalt` pack, or the [Apple Silicon build](https://github.com/goodmai/basalt/blob/main/docs/install.md) and an MLX or GGUF model. Use the documented server command on port `8080`. |
| KTransformers | Follow the [standalone setup](https://github.com/kvcache-ai/ktransformers/blob/main/doc/en/install.md) for the appropriate Python, CUDA and backend combination. Supply compatible base weights and GGUF files, then run on port `10002`. |
| exo | Follow the [macOS app or source setup](https://github.com/exo-explore/exo). The source installation requires uv, Node and Rust. Confirm cluster settings and start a model instance from the dashboard. Port `52415`. |
| OpenAI-compatible | Launch your server and use **Link** with its address and optional key. |

The catalog also scans standard loopback ports for Ollama, SGLang, TabbyAPI,
KoboldCpp, mistral.rs, Lemonade and ik_llama.cpp. Engines sharing a port are
identified by their API responses. The catalog highlights the Basalt Blackwell
build on hosts that report compute capability 12.0 or 12.1.

The Engines page has three tabs:

- **My engines** shows the engine serving conversations, with its model, GPU
  and system memory, and the inference machine. Below it, every engine ready
  to take over is listed under its machine: each llama.cpp build (the default
  one, the ones found on the machine and the ones a preset runs), each engine
  linked by its address and each engine Loom installed. **Use** switches to it.
  **Add** installs from the library or links a running server.
- **Library** lists the engines Loom can install, guide or link on the
  inference machine, with a search and filters. Installation opens in a side
  panel that asks for a name and a folder.
- **API** holds the OpenAI-compatible address, keys and coding-client setup.

For a linked engine, the serving card and the discussion's Parameters panel
show what its server reports: model loaded or asleep, inputs, context,
parallel requests, default sampling values, version and address
(`GET /api/engine/details`). Each llama.cpp build is named after its release,
read from `llama-server --version` (`versions` in `GET /api/llamacpp`), and
shows its origin, the presets that run it and whether it is the default.

An engine can be installed or linked several times. Each saved engine needs
its own name and address, and Loom refuses a name or an address already in
use. A second guided installation of the same engine on this machine needs
another folder. Renaming keeps the engine's settings.
Activating a saved link switches inference. Unlinking returns to the machine's
native engine and keeps the saved profile. Removing the active profile unlinks
it. Active direct links survive a restart. Loom-owned headless and Python servers run on temporary loopback ports for
the lifetime of the process. Their saved profiles can start them again.

`GET /api/engines/catalog` returns `host`, `engines`, `connections` and
`active_engine`. `GET /api/engines/connections` returns the saved profiles
and active selection. POST actions are `save` with `name`, `url`, `key`,
`model` and `activate`, `activate` with `id` and an optional `model`,
`rename` with `id` and `name`, `unlink`, or `delete` with `id`. `save` and
`rename` answer `409` when the name or the address is already saved. Credentials are encrypted in BoltDB.
Responses indicate whether a credential is set. The existing direct-link
action on `/api/engine/node` also saves the link.

The Models library lists every model of the inference machine in one place:
presets and GGUF files with the llama.cpp build that runs them, then the
models served by linked engines with their engine and machine. GGUF files stay
listed while a linked engine serves. Loading one returns to llama.cpp, and
**Use** on a linked engine's model switches to that engine. The conversation
model picker groups models the same way.

When Ollama is active, the library shows reported model sizes, quantization
and loaded state. **Download model** and **Unload** call the selected saved
Ollama server via `POST /api/engines/ollama/pull` and `/unload`, with
`{"model":"qwen3:8b"}`. Pull observes the machine's installation policy.
LM Studio model rows show reported state, architecture and context length.

GET `/api/engines/deploy/target?machine=<id>` returns the target hardware and
each engine's recommendation or guide and reason code. Options can include a remembered `directory`, and the target can return its
`install_root`. Guide entries can include the default port, detection state and a command. GET
`/api/engines/deploy` reports the latest job. POST accepts
`{action:"start",machine:"local",kind:"llama.cpp",model:"…"}`, or
`{action:"start",connection_id:"…"}` to restore a saved guided selection.
Supply an optional absolute `directory` for the installation base. Omitting
the model picks the current hardware recommendation. Use
`{action:"link",machine:"local",kind:"lmstudio"}` to save and activate a
model already serving on a detected engine's default port. Cancel with
`{action:"cancel",job_id:"…"}`. The control-plane registry owns saved connections
even when a node provides inference. Managed profiles store a machine ID and starter model, with `served_model`
when the native model ID differs. Detected profiles can be reactivated without
reinstalling the runtime. Use `GET /api/engines/connections?scope=main` to list those profiles
while connected to a node. Node credentials remain in the encrypted machine connection.

## Discussion inspector

The inspector follows the selected model and engine, including an unloaded
GGUF selected in the picker. llama.cpp uses the installed flags and GGUF
metadata for the context limit, reasoning and vision. Managed vLLM and SGLang
reuse their per-model context and memory settings. Linked servers report
read-only metadata when their model list includes it.

In **Cloud**, refresh the provider's model catalog explicitly to retrieve
capabilities. Loom only offers generation parameters reported for the selected
model by that provider. Output limits use the reported context. Reasoning effort
requires both the parameter and its accepted levels. Saved settings apply to
that discussion and are checked again when preparing a request. Providers
without such metadata can still serve text. Image capabilities alone do not
enable sending images through the Cloud discussion connector.

## SGLang and MLX

`GET/POST /api/engines/sglang` and `/api/engines/mlx` expose installation,
update, start and stop. Loom installs each within its own Python environment
under `LOOM_HOME/engines`, using uv or a system Python venv. A GPU and matching
drivers are required. The Linux AMD SGLang build uses the upstream ROCm 7.2
Python 3.10 wheels for x86-64. Other ROCm setups can use a separately running
server and link it by address. [SGLang installation](https://docs.sglang.io/docs/get-started/install) ·
[Upstream ROCm package](https://github.com/sgl-project/sglang/blob/main/3rdparty/amd/wheel/sglang/pyproject.toml) ·
[MLX LM server](https://github.com/ml-explore/mlx-lm/blob/main/mlx_lm/SERVER.md)

**Local › Library** and **Hub** share one Hugging Face cache for vLLM and
SGLang. Pick SGLang to load a cached model or edit its native settings.
`GET/POST /api/engines/sglang/params` uses the same per-model parameter contract
as vLLM below. SGLang's memory fraction defaults to 0.85. RadixAttention
prefix caching is enabled by default, and executing model repository code is
off by default. Starting a model launches the native server and selects it
once ready. Stop or unload releases its process. To start an MLX model, enter
its Hugging Face ID in the MLX engine settings.

## External coding clients

Open **Engines › API › Connect an external coding client** to copy a
configuration for OpenCode, Codex, Claude Code, Pi, Continue or a generic
OpenAI client. `GET /api/engines/harness-snippets` returns the loopback
address, any exposed LAN address, the model ID and the snippets. Use a Loom
inference key when the snippet shows `<LOOM_API_KEY>`. For linked engines,
the address uses Loom's web listener, which relays supported inference paths
with the saved upstream credential.

Codex requires an engine that serves OpenAI Responses. Claude Code uses
Anthropic Messages. If the selected engine only exposes OpenAI chat, use a
separate Anthropic-compatible bridge for Claude Code. The snippets are for
manual client setup. [OpenCode providers](https://opencode.ai/docs/providers/) ·
[Codex configuration](https://developers.openai.com/codex/config-reference) ·
[Claude Code gateways](https://code.claude.com/docs/en/llm-gateway)

### Publishing Loom models to local agent harnesses

Compatible coding agents installed on the Loom server machine (**OpenCode** and
**Pi**) can be configured in one click without copying snippets. Enabling a
harness registers a `loom` provider pointing to Loom's loopback `/v1` endpoint
with the selected models from `/v1/models`:

- **OpenCode**: merges `providers.loom` (`@opencode/ai/providers/openai-compatible`)
  into `~/.config/opencode/opencode.json` or `opencode.jsonc` (preserving JSONC
  comments and cleaning any legacy `provider.loom` entry). When an API key is
  required, Loom writes it to `LOOM_HOME/harness-api-key` (`0600`) and
  references it with `{file:...}`.
- **Pi**: merges `providers.loom` (`api: "openai-completions"`) into
  `~/.pi/agent/models.json`. When an API key is required, Unix installs
  reference `LOOM_HOME/harness-api-key` via `!cat`; Windows falls back to an
  inline key stored with `0600` permissions.

Existing settings and sibling providers stay untouched, writes are atomic, a
one-time `.loom-backup` copy is saved next to the file before the first edit,
and invalid or unexpected JSON structures are refused without modifying disk.
Use **Refresh** (or the optional per-harness **Keep in sync** setting, off by
default) to update the published model list when Loom's catalog changes.

| Endpoint | Request / response |
| --- | --- |
| `GET /api/models/harnesses` | `{base_url,key_required,models:[{id,kind}],harnesses:[{id,label,installed,config_path,enabled,models,all_models,auto_sync,key_storage,in_sync}]}` |
| `POST /api/models/harnesses/apply` | `{id,all?,models?,auto_sync?}` → merges the `loom` provider and returns the updated status snapshot. |
| `POST /api/models/harnesses/remove` | `{id}` → removes the `loom` provider from that harness config and returns the updated status snapshot. |
| `POST /api/models/harnesses/sync` | `{id?}` → refreshes one enabled harness (or all enabled harnesses when `id` is omitted) with the current `/v1/models` list. |

## vLLM installation and lifecycle

`GET /api/engines/vllm` reports `installed`, `version` (empty if unknown),
`missing`, `running`, `model`, `job`, `error`, `dir`, the bounded `log` and
`auto_update` state. `POST` accepts `{"action":"install"}`, `update`, `stop`,
or a start request:

```json
{"action":"start","model":"Qwen/Qwen3-8B","params":{"max-model-len":"8192","gpu-memory-utilization":"0.85"}}
```

Loom installs into `LOOM_HOME/engines/vllm`, preferring uv with Python 3.12 and
otherwise using a system Python venv/pip. Updates use `uv pip install --upgrade`
or the environment's `python -m pip install --upgrade`. AMD installation and
updates require uv and use the official ROCm wheel index. A supported ROCm
driver/runtime and compatible GPU must already be installed; the backend does
not install drivers or promise that every AMD GPU works. See the upstream
[GPU installation requirements](https://docs.vllm.ai/en/stable/getting_started/installation/gpu/).

Install/update refuse with HTTP 409 while serving, loading, stopping or another
action is in progress, before changing logs or the Python environment. Start
applies saved model settings, then temporary `params` overrides; it does not
save overrides. Legacy `gpu_memory_utilization` and `max_model_len` numeric
fields remain accepted, with validation. Stop can cancel a model still loading.
The process serves on loopback and retains the existing direct-engine link,
health wait and log/state workflow. Usage telemetry remains disabled.

`GET/POST /api/engines/vllm/auto-update` returns `{ok,state}` or accepts
`{"auto":true}`. This per-engine option is off by default and persists across
restarts. Checks run every 30 minutes, with upstream version checks at most
every six hours; updates reserve the same lifecycle action as manual upgrades
and run only while stopped. The state records check/result timestamps, source
and actual installed versions, pending version and errors. Checking/updating
never starts generation. llama.cpp's separate auto-update option is preserved.

## Parameters saved per model

`GET /api/engines/vllm/params?model=Qwen%2FQwen3-8B` returns
`{ok,engine_id,model,params,values,gpu_count}`. Omit `model` for the catalog alone.
`GET /api/engine/params?engine=vllm` also returns the shared `ParamSpec` catalog;
the existing route without this query still describes llama.cpp.

`POST /api/engines/vllm/params` replaces that model's remembered settings:

```json
{"model":"Qwen/Qwen3-8B","values":{"max-model-len":"8192","dtype":"auto","reasoning-parser":"auto","enable-auto-tool-choice":"on","tool-call-parser":"auto","trust-remote-code":"off"}}
```

Keys match the catalog `id`/`key`. Values are strings, as in the llama.cpp
editor. Empty/missing values defer to native defaults; `{}` resets remembered
settings. Booleans accept `on`/`off` or `true`/`false`. Unknown keys, nonfinite
numbers, invalid bounds/fractional integers, invalid enum values and malformed
parser names return HTTP 400 without changing saved settings. Tensor parallel
size appears only for more than one detected GPU and cannot exceed that count.

Controls cover context length, GPU memory fraction, tensor parallelism, weight
dtype/quantization, KV dtype, prefix caching, simultaneous sequences, eager
execution, CPU offload, swap space, reasoning/tool parsers, automatic tool
choice and remote code. The launch uses argument arrays without a shell.
All changes require a new start; saving alone does not restart a live model.

`reasoning-parser` defaults to `auto` using the existing Qwen/QwQ, DeepSeek R1,
GPT OSS and GLM family mapping. `none` disables it; an explicit parser name
overrides it. Tool choice is off by default. When enabled, `tool-call-parser`
defaults to family selection (Qwen/Hermes, Qwen3 Coder, Llama 3.1–3.3,
Mistral/Mixtral, GPT OSS, GLM 4.5–4.6, DeepSeek V3.1). An unknown family must
specify a parser. These mappings are hints, not architecture/chat-template
compatibility guarantees; the installed vLLM validates supported parsers and
flags. Some families require a suitable model-provided chat template; see
[upstream tool calling](https://docs.vllm.ai/en/stable/features/tool_calling/).

**`trust-remote-code` is off by default**, with `dangerous:true` and an explicit
catalog tip: enabling it executes repository Python code with Loom's rights.
Downloading `.py` files into a snapshot does not execute them.

## Hugging Face model library

All these endpoints require the Loom control key and return `Cache-Control:
no-store`. They are forwarded when the engine is another linked Loom. A direct
inference-server link does not provide remote cache/package management.

| Endpoint | Behavior |
| --- | --- |
| `GET /api/engines/vllm/models` | `{ok,cache,models:[{id,size,servable,snapshots}]}` |
| `GET /api/engines/vllm/hub/search?q=Qwen&quantization=awq` | Text-generation repositories with root safetensors and `config.json`; optional `awq`, `gptq` or `fp8` filter. Returns models and machine GPUs. |
| `POST /api/engines/vllm/download` | `{"model":"org/model"}` starts an asynchronous prefetch (202); one at a time (409 if busy). |
| `GET /api/engines/vllm/download` | `{ok,download}` with model/revision/file, `done`/`total` bytes, completion/cancellation/error and start time; null before any download. |
| `POST /api/engines/vllm/download/cancel` | `{"model":"org/model"}` cancels the matching transfer. Partial files remain resumable. |
| `POST /api/engines/vllm/models/delete` | `{"model":"org/model"}` removes that repository's cache; refuses while it is serving/loading or downloading. |

The cache location honors `HF_HUB_CACHE`, then `HF_HOME/hub`, then
`XDG_CACHE_HOME/huggingface/hub`, otherwise `~/.cache/huggingface/hub`.
Repository folders use HF's `models--org--model`, `snapshots/<commit>` and
`refs/main` layout. Existing snapshot-to-blob symlinks are supported within
the repository. Sizes count regular files once (including partial files);
missing caches return an empty list. `servable` is a heuristic, requiring a
complete-looking snapshot with config and weights, all shards listed by a
safetensors index, and no pending Loom prefetch marker. It does not prove vLLM
supports the architecture. A cache entry can be present with `servable:false`.
Deleting a repository also removes its cached revisions used by other HF
applications; external processes are not tracked or killed.

Prefetch pins the Hub's commit SHA and downloads root safetensors plus config,
tokenizer, vocabulary, chat-template and Python files; it excludes alternative
binary/GGUF weights and nested exports. Snapshot files are ordinary files,
which HF accepts without symlink support. `refs/main` is published only after
successful completion. Repeating the request skips completed files and resumes
`.loom-incomplete` files with HTTP Range, including after Loom restarts; a
source ignoring Range triggers a fresh transfer. Transient failures retry up
to four attempts. Paths and immutable revisions are validated and filesystem
operations remain confined to the repository. No user-supplied download URL
or shell command is accepted.

Authentication reuses the existing `HF_TOKEN` environment setting, or the
existing HF token file (`HF_TOKEN_PATH` or `HF_HOME/token`); tokens never enter
progress responses, saved settings or logs. Gated repositories require a token
and HF's access approval. This follows
[HF environment/cache conventions](https://huggingface.co/docs/huggingface_hub/package_reference/environment_variables).

Search returns nullable `size` and `estimated_vram_mb`, `quantization`,
`estimate_only:true`, and `verdict` (`fits`, `tensor_parallel`, `no`, `unknown`).
Sizing uses reported weight bytes when available, otherwise reported parameter
counts or a name-based estimate, with a rough runtime/KV allowance. It compares
against GPU total memory at a default 90% budget, with conservative equal
partitions for multiple GPUs. Unknown weight/VRAM data stays unknown. Actual
requirements depend on context, concurrency, hardware, dtype and quantization;
the estimate is advisory and does not apply tensor parallelism automatically.

## Installation permissions

Engine installations stay in user-owned Loom directories; vLLM uses a private Python environment, never global pip. A read-only linked llama.cpp source/build or managed engine directory is rejected before fetching/building. Repair ownership with an administrator or install in a new user-owned location; do not run the interface as root. Missing system build dependencies may require administrator installation. In a noninteractive service, package-manager sudo uses `-n` and fails instead of waiting for a password.

For a GPU machine without a second full control plane, use [Loom node](engine-node.md). Direct servers and legacy full-Loom engine links remain compatible.

## Engine as a service

On a Loom node, an inference request (`POST /v1/...`) that finds the local llama.cpp engine stopped starts it and waits up to 90 seconds for it to listen; the requested model then loads as usual. A failed start answers 503 with the reason and is not retried for 30 seconds. In router mode, engine health and `/api/status` report the model an application actually loaded when it differs from the saved selection.

Loom's llama.cpp front accepts external OpenAI-compatible clients and Loom's
native chat, Brain and Bench requests through the same inference endpoint.
A request keeps its native model section for its entire response, including
streaming. Model selection and temporary API parameters are resolved per request;
router requests do not replace the discussion's saved model selection.
llama-server continues to own slots, batching, sampling and token generation.

When loading would evict a resident model, Loom waits for its in-flight requests
to finish. Swap targets are FIFO: new requests for the old model wait behind a
queued swap, while later requests for the next target join that target's batch.
With `MODELS_MAX > 1`, loads into free capacity need no drain; possible evictions
wait for all resident requests to finish because the native router chooses its
victim. `MODELS_MAX=0` retains the native unlimited setting. A queued request waits
at most `ENGINE_SWAP_WAIT` seconds (default **300**), then receives HTTP **503**
with `{"error":{"code":"model_busy",...}}` and `Retry-After: 1`. Cancelling a
waiting request removes it from the queue. Running streams are never stopped to
make room for a queued request.

Clients can send `X-Loom-Priority: interactive` or `background`; the default is
interactive. A named key configured as background cannot promote itself through
the header. Brain continuity, consolidation/distillation and semantic requests
use background priority. Existing CLI, one-shot and queue Bench entry points are
explicit user launches and use interactive priority; Bench sends each row's model
in its inference request rather than preloading it outside the drain policy.
Background requests use an already resident model, or load only when nothing is
resident and there has been no interactive use for `ENGINE_INTERACTIVE_GRACE`
minutes (default **15**). Otherwise they immediately receive `503 model_busy`.
Continuity records `skipped_reason: "engine model_busy"`; consolidation and
distillation return that skip reason without retrying a busy engine as an error.

`ENGINE_IDLE_UNLOAD` defaults to **30 minutes**; **0** disables it. After that
interval with no inference activity, no in-flight request and no pending swap,
Loom releases VRAM. Router mode unloads all resident sections through the native
API. Historical single-model mode stops only Loom's owned llama-server child,
keeping the front and saved selection alive. The next inference loads on demand,
including native chat and Bench after an idle unload. Native generation leases
also protect pauses between tool calls across the web/serve processes; leases
expire after a crashed caller. The idle check runs every 15 seconds. Observations,
model listings and key management do not renew inference activity.

The control-plane endpoints below require the same browser session/control key
as other engine routes, return `Cache-Control: no-store`, and forward to a linked
Loom engine. A direct inference-server link has no Loom service-management API.
The inference process owns live queue/count observations even when the web or node
control plane runs in a separate process.

| Endpoint | Request / response |
| --- | --- |
| `GET /api/engine/service` | `{idle_unload_minutes,swap_wait_seconds,interactive_grace_minutes,models_max,resident:[{model,in_flight,since,last_used}],queue:[{model,waiting,since}],last_activity,idle_unload_at}` |
| `POST /api/engine/service` | Partial `{idle_unload_minutes?,swap_wait_seconds?,interactive_grace_minutes?,models_max?}`; returns the service snapshot. |
| `GET /api/engine/openai` | `{models:[{id,kind}],exposed,port,firewall,hint,url_local,url_lan,key_required,worker}`: what an OpenAI client needs; ids match `/v1/models`. No secret. Shown in Settings → API. |
| `GET /api/engine/keys` | `{keys:[{id,name,created_at,last_used_at,allowed_models,max_concurrency,requests_per_minute,priority,usage:{requests,prompt_tokens,completion_tokens,last_error}}],endpoint}` |
| `POST /api/engine/keys` | `{name,allowed_models?,max_concurrency?,requests_per_minute?,priority?}` → `{key:{…},secret:"sk-loom-…"}` |
| `POST /api/engine/keys/update` | `{id,…changed fields}` → `{key:{…}}` |
| `POST /api/engine/keys/delete` | `{id}` → `{ok:true}` |
| `POST /api/engine/keys/rotate` | `{id}` → `{secret:"sk-loom-…"}` |

Service settings accept integer idle/grace intervals from **0 to 10080 minutes**,
swap waits from **1 to 3600 seconds**, and model limits from **0 to 64**. Validation
is complete before saving any field. Settings persist across preset changes.
`models_max` writes `MODELS_MAX`. When an owned router is running, changing this
launch parameter queues a control barrier, drains inference and restarts only
that child with the new capacity, then restores resident sections through the
native API (the new limit may evict older sections). Model switches themselves
never restart a router. If no engine is running, the setting applies on its next
start. While the change is pending, admission uses the smaller finite limit of
the configured value and running capacity. A timed-out control barrier leaves the
saved setting for a later start; an already started reconfiguration may finish
after its caller's timeout. The snapshot reports the configured limit. Resident `model` values are native
router section IDs; timestamps are RFC 3339 UTC strings. `since` is the oldest
in-flight request's start (zero time when none); `idle_unload_at` is null when
unloading is disabled or no model is resident. The initial activity time is the
service's startup baseline; later observations report inference start/end times.
The projected idle deadline is deferred while inference/native generation runs.

Named client secrets are random, shown once on creation/rotation and stored only
as SHA-256 hashes using the control-key hash helper. Names are required (up to
128 bytes). `allowed_models: []` permits all models; otherwise inference outside
the permitted selection receives **403 `model_not_allowed`**, including attempts
through the current-model alias. `max_concurrency: 0` and
`requests_per_minute: 0` mean unlimited; finite limits count queued and active
inference requests and use a rolling one-minute window. Exceeding a limit returns
**429** with `Retry-After`. Limits are local to the running inference process and
reset on restart; usage counters persist. Revocation/rotation affects subsequent
requests and leaves already admitted streams intact. Deleting the last named
key does not reopen a previously keyless loopback front; create another key or
configure the legacy secret through the control plane.

The legacy inference secret remains identity **`default`**, with editable limits
and usage. Rotating it updates the legacy secret; removing it still follows the
existing protection against keyless LAN exposure. Loom's local internal calls
use identity **`loom`**, outside the named-key list and its quotas, authenticated
with a private installation capability shared by the web/serve processes. That
capability is never forwarded to an external provider or linked engine. Linked
engines receive their explicitly configured inference credential and priority.

`usage.requests` counts admitted inference attempts, including engine-busy and
backend failures. Token counters add only values reported in a non-stream JSON
`usage` object, an SSE usage chunk (request `stream_options.include_usage`), or
llama.cpp `timings` when no usage is reported. Usage takes precedence over timings;
unreported tokens are not estimated. `last_error` is a bounded error code from
the latest completed request, cleared by success. Key lists never return hashes
or secrets. `endpoint` is the OpenAI base URL clients should use, including `/v1`
(and the node's public origin for a Loom node).

## Repairing llama.cpp acceleration

**Engine → Acceleration** reports devices observed from the configured
`llama-server --list-devices`, or **none** when enumeration succeeds without
GPU devices. A failed or missing binary is **unknown**, with the failure shown
alongside it. **Planned build backend** describes the compiler plan separately.
For an unhealthy source installation, **Rebuild** requests a clean build through
`POST /api/llamacpp/update` with `{"clean":true}`. Official binaries use the
release download/update action instead of the source update route.

An ordinary source update checks the binary and CMake cache even when Git has
no new commits. A missing binary, missing planned CUDA/ROCm/Metal/Vulkan device,
failed device probe, or mismatched/relocated CMake cache triggers a clean build.
Successful GPU repairs report **rebuilt to restore GPU support**. A healthy
current checkout stays **already up to date**. Completed jobs refresh the
acceleration display. Builds are verified before Loom reports success; an
incremental build failing verification gets one clean retry.

These checks apply to the web update job, CLI `loom llamacpp update`, existing
CLI/web source installs and custom forks in `backends/<name>`. CLI
`--dir`/`--no-switch` and custom per-model engine selection retain their scope.
For official releases, a same-version install verifies the selected release
variant and reinstalls an unhealthy binary. Opt-in automatic source/release
checks also recognize repairs, retaining their existing idle-only application
policy. Device observations bypass saved lists so replacement of a binary at
the same path cannot preserve an old acceleration claim.

`GET /api/llamacpp`, source `POST /api/llamacpp/check`, and
`POST /api/llamacpp/prebuilt/check` include an additive `health` object:
`{healthy,observed,devices,error?}`. `observed:false` means the device command
could not complete, rather than a proven absence of acceleration. Check routes
include unhealthy binaries in `needs_rebuild`/`update` advice. Sampling/preset,
model, discussion and inference API contracts are unchanged.

vLLM installation/update verifies that its environment can import vLLM and
PyTorch and enumerate a GPU using the expected CUDA or ROCm build. Same-version
automatic checks also report a broken environment in `auto_update.last_error`;
the Engine page displays it. These probes load no model and generate no tokens.
vLLM reports environment failures for explicit repair; it does not silently
reinstall a multi-gigabyte environment. A directly linked inference server
continues to own its installation; Loom can observe endpoint health but cannot
inspect its remote binary, CMake cache or Python environment.
