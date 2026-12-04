# Agents module architecture

Loom runs agent sessions itself. Its engine starts the native coding CLIs
(Claude Code, Codex, Antigravity, OpenCode, Pi, a shell…) in persistent tmux
panes on the machine where Loom runs, and reads their conversations from the
files and hooks the CLIs themselves provide. No SDK, model API or agent
protocol is involved: every turn runs in the CLI the user installed and signed
in to, with its own subscription.

The interface talks to one session API. The engine serves it; an installation
that was connected to an external [Codeman](https://github.com/Ark0N/Codeman)
server can keep using that server until it switches ([migration](#codeman)).

```
browser ── Loom auth + origin check ──▶ Loom gateway /api/codeman/* ─▶ engine (unix socket)
   │                                         │ JSON envelope, SSE, terminal WS      │
   └── same-origin WebSocket ──────────────▶ │                                      ├─ tmux server (own socket, own scope)
                                                                                    │    └─ panes: claude │ codex │ agy │ …
CLI hooks ── `loom agent-hook <event>` ───────────────────────────────────────────▶ └─ transcripts: JSONL, rollout, SQLite
```

## Engine: `internal/loom/agentengine`

| File | Role |
| --- | --- |
| `engine.go`, `session.go` | Sessions, their persisted state (`<LOOM_HOME>/agent-engine/state.json`), launch, the PTY attach client that streams a pane to every terminal view, input delivery |
| `tmux.go`, `detach.go` | tmux commands on the engine's socket (`loom-agents-<hash of LOOM_HOME>`). Under systemd the tmux server starts in its own user scope, so restarting the Loom service never stops a session |
| `profiles.go` | One profile per CLI: binary, argv (model, effort, resume, permission flags), working line, prompt marker, dialogs, workspace-trust dialog |
| `monitor.go` | Once a second per running pane: exit, working/idle from the CLI's own working line, dialogs on screen, conversation identity |
| `hooks.go` | Claude Code hooks and status line, passed with `--settings` for that launch only. Nothing is written into the project or the user's Claude settings |
| `transcript.go`, `conversation.go` | Incremental readers: Claude JSONL (prompts, answers, tool calls and results, queued prompts), Codex rollout (messages, commands, file changes, turn errors) |
| `antigravity.go`, `sqlite.go` | Antigravity conversations: a read-only SQLite reader in Go (with the WAL) and a protobuf wire decoder for the `steps` table |
| `opencode.go` | OpenCode conversations: reads `session_v2`/`session_message`/`session_part` (and legacy 1.x tables) from `opencode.db` with WAL support, tool calls, reasoning, edits, compaction, errors and model |
| `pi.go` | Pi conversations: incremental JSONL reader for `~/.pi/agent/sessions`, covering prompts, answers, reasoning, tool calls, `!` commands, compaction, errors, interruptions and model |
| `edits.go`, `inspect.go`, `extras.go` | File changes with diffs, Git status of every repository in the folder, file tree and preview, uploads, activity, Claude subagents, resumable history, reboot restore, token counts |
| `approvals.go` | Requests waiting on the user: permission and question dialogs, idle prompts. Claude dialogs are answered from Loom; other CLIs' dialogs are shown with their screen and answered in the terminal |
| `cron.go` | Scheduled launches (once, interval, daily, weekly), with run history |
| `commands.go`, `compatibility.json` | The `/` menu of each CLI (built-ins, the user's and project's commands, skills) and the CLI versions this build was verified with |
| `import.go` | Import from a Codeman data folder: sessions (live panes adopted with the same ids), schedules and defaults |
| `http.go`, `ops.go` | The session API, SSE events and the terminal WebSocket |

### How each CLI is integrated

| CLI | Launch | Conversation | Signals | Requests |
| --- | --- | --- | --- | --- |
| Claude Code | `--session-id` / `--resume`, `--model`, `--effort`, permission mode, `--settings` with hooks | `~/.claude/projects/<folder>/<id>.jsonl`, path confirmed by every hook | Hooks: prompt submitted, stop, subagent stop, permission request, notifications; status line gives model, cost and context | Answered from Loom: option digits and Esc, checked against the screen first |
| Codex | `--model`, `model_reasoning_effort`, `resume <thread>`, approvals bypass setting, no update prompt at start | `~/.codex/sessions/…/rollout-*.jsonl` matched by folder and start time | Working line on screen; a turn ends when it goes idle | Read off the screen, answered in the terminal |
| Antigravity | `--model`, `--effort`, `--conversation <id>`, approvals setting | `~/.gemini/antigravity-cli/conversations/<id>.db` matched by workspace and start time | Working line on screen | Read off the screen, answered in the terminal |
| OpenCode | `--session <id>`, `--continue`; model selected in the TUI | `~/.local/share/opencode/opencode.db` (`session_v2`, `session_message`, `session_part`, WAL) matched by ID or the active tab | Working line on screen; detached tasks from the `job` table | Native tool permission options and pickers in Conversation |
| Pi | `--session <id>`, `--model`, `--thinking`, `--continue` | `~/.pi/agent/sessions/--<folder>--/*.jsonl` matched by native ID or folder and prompt | Working line on screen | Native project trust and pickers in Conversation |
| Others | Profile argv; latest conversation where the CLI supports it | Terminal | Screen heuristics | Terminal |

Loom confirms the selected folder on first launch in Claude, Codex and
Antigravity. Pi presents its project trust choices in Conversation.

### Prompts

A prompt is pasted as one bracketed paste, then Enter is sent separately and
pressed again while the text still sits in the composer. Line breaks are kept.
`clientId` + `seq` make delivery at-most-once. Input from a terminal view goes
straight to the pane.

## Gateway: `internal/loom/codeman.go`, `agents_engine.go`

`loom web` opens the engine and serves it on a private unix socket
(`<LOOM_HOME>/agent-engine/engine.sock`, or a short path under the runtime
folder). The existing gateway routes stay the single entry point:

| Route | Role |
| --- | --- |
| `/api/codeman/v1/*`, `/api/codeman/ws/{id}` | Session API and terminal, forwarded to the engine (or to an external Codeman) with Loom's authentication, origin check, launch policy (`codeman.session`) and grant revocation |
| `GET/POST /api/agents/backend` | Which backend serves sessions; switching to Loom's engine can import Codeman first |
| `POST /api/agents/import-codeman` | Import Codeman's sessions, schedules and defaults |
| `loom agent-hook <event>` | Run by a CLI inside a pane. Forwards the hook input with the engine's key and prints the status line. It never fails the CLI |

Notifications, quotas, the scheduled-task folder and the `loom_subagent_*`
MCP tools use the same API. With Loom's engine the Codeman MCP server is not
started; sub-sessions go through `loom_subagent_*`.

## Frontend: `ui/next/js/features/agents/`

The Agents interface is unchanged by the engine: the same session list,
grid, conversation, terminal, inspector, To do, overview, schedules and
quotas. With the engine:

- Settings → Agents shows the settings the engine applies (sessions, CLIs,
  engine) instead of Codeman's server settings. The Engine group lists the
  installed CLI versions against the verified ones, imports from Codeman and
  switches backend.
- Prompts keep their line breaks.
- Typing `/` in the composer lists the session's CLI commands
  (`slash.js`, `GET /sessions/:id/commands`).
- Antigravity, OpenCode and Pi sessions open in conversation view.

## Codeman

An installation already connected to Codeman keeps it until the user chooses
**Move to Loom's engine** (Settings → Agents → Engine). The move imports
Codeman's sessions — running panes are adopted where they are, with the same
ids — its schedules and defaults, then routes everything to the engine. Stop
Codeman afterwards so its schedules do not run twice; adopted panes keep
running because tmux is independent of Codeman. An adopted Claude session has
no Loom hooks until it is restarted, so its turns end on screen detection.
Restarting an adopted session that has ended relaunches it in Loom's tmux,
resuming its conversation. **Go back to Codeman** remains available while a
Codeman connection is configured.

See [the engine audit and plan](engine.md) and the [feature matrix](feature-matrix.md).
