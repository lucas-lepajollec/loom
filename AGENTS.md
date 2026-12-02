# Loom agent guide

Public guidance: inspect branch, working tree, code and documentation before
editing; preserve unrelated changes. Local notes belong in ignored
`AGENTS.override.md` or `.project-local/`. Never commit credentials, private
machine paths, model files or local state.

## Product boundaries

Loom is a local-first workspace with two kinds of sessions in one list:
discussions with a Local or Cloud model, and agent sessions run by Loom's
agent engine. Folders only group sessions; no folder or project context is sent
to models. It also manages engines, machines, voice and activity. Brain is
being retired: do not add new Brain, project-context or shared-preference
features. The earlier harness adapters stay retired: do not restore ACP, agent
SDKs, model catalogs or account login for agents. Existing transcripts and
display events remain readable for migration; see [migration](docs/harness-retirement.md).

The Agents module runs each native CLI's own interface in tmux and builds the
conversation from what the CLI writes (transcripts, hooks, its screen). Keep the
CLI's TUI the source of truth: no headless protocol driving a session, no model
calls for agents, no change to the user's CLI settings; only files the user
attaches are saved, in the session folder's ignored `.loom-uploads`.
CLI-specific knowledge lives in `internal/loom/agentengine` profiles and readers,
with `compatibility.json` and `tools/check-agent-clis.sh` tracking verified
versions. An external Codeman server remains an optional backend behind the same
gateway. See [Agents architecture](docs/agents/architecture.md) and
[the engine](docs/agents/engine.md).

Loom controls external engines without reimplementing inference. Keep engine
and model state separate; llama.cpp router model changes use its API rather
than restart the server. Remote nodes expose only engine, terminal, observe and
optional voice modules. Cloud providers use explicit credentials and consent.
MCP clients are configured manually; Loom never writes native client settings.
The capabilities folder (Connections page) is user-owned: Loom reads its
`skills/` and `tasks/`, never edits them, and on explicit request only creates
symbolic links in user skill folders, never replacing what is there.
Preserve current voice/Jarvis, policy and notifications behavior within this
scope.

## Working method

- Inventory local/cloud, engine/node and UI callers before changing contracts.
- Reuse existing packages and official protocols before adding dependencies.
- Test regressions with deterministic fixtures and no paid model calls.
- Distinguish implemented, verified and actually observed behavior.
- Preserve the current Loom design and responsive components; no alternate chat.
- Keep secrets server-side, enforce auth/origin protection and preserve policy
  checks for tools, terminals, external sharing and sensitive operations.

## Development

Use Go 1.26.11 or newer compatible toolchain and Node for UI tests.
`make build` embeds `internal/loom/ui/next`; `make check-ui` checks modules and
runs free UI regressions. `go test -short ./...` covers Go behavior. Validate
changed docs with `python3 tools/check-doc-links.py`.

`make dev` uses isolated `.project-local/runtime`, port2594. LAN phone testing
requires an access password; see [contributing](CONTRIBUTING.md). Rebuild after
UI changes. Never overwrite production data to test a checkout.

PWA caches only the public offline fallback and listed brand icons, never
conversations, credentials, API/SSE traffic or queued sends. External context
sharing requires confirmation. Unknown usage stays unknown; refresh cannot
start generation. Model output escapes raw HTML.

Update focused docs and CHANGELOG for changed public contracts. Follow
CONTRIBUTING and SECURITY, plus the maintainer's public review/release process.
