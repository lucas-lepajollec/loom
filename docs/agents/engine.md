# Loom's agent engine: audit, design and maintenance

## Why

Loom's Agents module was an interface for an independent Codeman server.
Every change to sessions depended on Codeman's release cycle, and Loom only
saw what Codeman's API exposed. The engine replaces that dependency while
keeping the Agents interface exactly as it is.

## What Loom used from Codeman

Codeman 1.52 is about 150,000 lines of TypeScript with 306 routes and 163
event names. Loom's interface and server use a defined subset, which the
engine serves with the same JSON envelope (`{success, data}` /
`{success:false, error, errorCode}`):

| Area | Routes and events |
| --- | --- |
| Sessions | list, get, create, delete (`killMux`), `interactive`, `shell`, rename, unified history, reboot restore |
| Input and waits | `input` with `clientId`/`seq` and `wait`, `wait` (`idle`, `working`, `stop`, `blocked`, `exit`, `fresh`), `wait-output` (literal match, `from=buffer`) |
| Conversation | `last-response` (`context=full|turn`), `active-tools`, `run-summary`, `edits` and their diffs, subagents and their transcripts |
| Terminal | capture (`full`, `tail`, `lines`, `alt=recording`) and the WebSocket (`o`, `c`, `r`, `zc`, `ia` out; `i`, `z` in; close 4004/4009) |
| Workspace | Git status of every repository in the folder, diff, file tree, file content and raw files, attachments, uploads, folder browser |
| Requests | approvals list, answer, viewed |
| Schedules | jobs CRUD, enable, run now, runs |
| Settings | settings, CLIs (enable, install), model configuration, cases |
| Events | `session:*`, `approval:*`, `hook:stop`, `hook:prompt_submitted`, `transcript:complete`, `cron:*`, `subagent:*`, `sse:heartbeat` |

The Loom terminal WebSocket accepts `sync=1` with the capture options
`lines`, `tail`, and `alt`. It sends a screen and bounded scrollback frame
(`s`, with text in `d`, pane columns and rows in `c` and `r`, and the history
line count in `h`) before live output, after a pane resize, or when the
subscriber falls behind. A tmux redraw updates the visible pane at the handoff
to live output. The live stream also carries idle heartbeats (`h`).
The browser reconnects with backoff and applies the current pane geometry.
External Codeman sessions continue to use their existing WebSocket and HTTP
screen capture endpoints.

Codeman features Loom never exposed (respawn and Ralph loops, orchestrator
plans, Docker/remote cases, tunnels, voice, web tabs, multi-user) are not
part of the engine. Loom already has its own machines, voice, policy and
orchestration.

## Background tasks

The Loom engine serves `GET /api/codeman/v1/sessions/{id}/background` with
the usual session API envelope and `data.tasks`. Each running task has an
`id`, a `command` or `description`, `startedAt` in Unix milliseconds, and a `kind` of `shell`,
`agent` or `other`. Claude Code and Codex task state comes from the same
incremental transcript readers as the conversation. Sessions that have stopped
and CLIs without a background task reader return an empty array.

## Design choices

- **The CLI's own interface stays the source of truth.** Sessions run the
  normal TUI in tmux, so the terminal view, keyboard shortcuts and every CLI
  feature keep working. The conversation view is built from what the CLI
  writes to disk; it never drives the CLI through a second protocol. A
  headless protocol (stream-json, app-server, ACP) would have meant two
  writers on one conversation and a terminal that is no longer the same
  session.
- **Same contract, same interface.** The gateway forwards to the engine as
  it forwarded to Codeman, so the interface, notifications, quotas, schedules
  and MCP tools needed no parallel implementation.
- **Nothing written into projects.** Claude hooks and the status line are
  given with `--settings` for each launch.
- **Sessions survive Loom.** tmux runs on its own socket and, under systemd,
  in its own user scope. A restarted Loom re-attaches and continues.
- **Honest per-CLI fidelity.** Approvals are answered from Loom only where the
  keystroke contract is known (Claude). Other dialogs are shown with their
  screen and answered in the terminal.

## Compatibility and updates

`internal/loom/agentengine/compatibility.json` records the CLI versions the
build was verified with (Claude Code 2.1.334, Codex 0.172.0, Antigravity
1.5.22, OpenCode 2.4.2, Pi 1.8.0). Settings → Agents → Engine shows each installed version as verified,
newer or older. Two things make a CLI update visible instead of silently
breaking:

- Readers skip what they do not understand: unknown Antigravity step types
  are counted, unknown JSONL rows ignored, and the terminal stays available.
- `tools/check-agent-clis.sh` checks the installed CLIs against the baseline:
  version, the launch flags the profiles use, and the transcript formats on
  disk. Run it after updating a CLI. The Control Center maintenance task runs
  it on a schedule and prepares the fix when something changed.

When a CLI changes:

1. Run `tools/check-agent-clis.sh` and note what failed.
2. Update the profile in `profiles.go` (flag, working line, dialog), the
   reader (`transcript.go`, `antigravity.go`, `opencode.go`, `pi.go`) or the hooks.
3. Add a fixture reproducing the new format to the tests.
4. Update `compatibility.json` with the newly verified version.

## Verification

| Check | Covers |
| --- | --- |
| `go test -race ./internal/loom/agentengine` | Readers (Claude, Codex modern and legacy, Antigravity with WAL and overflow pages, OpenCode SQLite with WAL, Pi incremental JSONL), edits and diffs, dialogs, working lines, argv, schedules, the HTTP contract, and a real shell session in tmux including an engine restart |
| `go test ./internal/loom` | Backend selection, gateway routing, Codeman gateway behaviour |
| `make check-ui` | Interface modules and tests |
| `node tools/tests/ui-routes/agent-terminal.mjs bin/loom` | Chromium with an isolated Loom and tmux. Checks panel drags, pane geometry, scrollback, offline recovery, restart, and session switching. Run after `make build` and `npm ci --prefix tools/tests/ui-routes`, with Playwright Chromium installed. |
| `LOOM_REAL_TRANSCRIPT=<file> go test -run TestReal ./internal/loom/agentengine` | Readers against real transcripts, reporting counts only |
| `tools/check-agent-clis.sh` | Installed CLIs against the verified baseline |

Real sessions of Claude Code, Codex and Antigravity were run on an isolated
Loom: launch, workspace trust, a prompt that edits a file, conversation,
tool calls, file changes, terminal, restart of Loom without losing sessions.
