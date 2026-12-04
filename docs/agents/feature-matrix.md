# Agents feature matrix

Status of each capability with Loom's engine. **Native** = served by the
engine; **Per CLI** = depends on what the CLI exposes; **Not carried over** =
a Codeman feature Loom did not use.

| Capability | Status |
| --- | --- |
| Session list, state, live updates | Native: SSE events, working/idle from the CLI's working line, Claude hooks |
| Create, start, restart, close, detach, rename, pin | Native |
| Resume a past conversation | Native: Claude by id, Codex by thread, Antigravity by conversation, others "latest" |
| Prompts | Native: multi-line paste, Enter re-sent while the composer holds the text, at-most-once delivery |
| Conversation view | Per CLI: Claude (JSONL with tools), Codex (rollout with commands, file changes and errors), Antigravity (SQLite steps), OpenCode (SQLite WAL `opencode.db` with tools, reasoning, edits and errors), Pi (session JSONL with tools, reasoning, edits, `!` commands and errors); terminal for the others |
| `/` menu | Native: built-in commands, project and user commands, skills of the session's CLI |
| Terminal and grid | Native: tmux capture with history, live WebSocket, resize arbitration between devices |
| To do and approvals | Claude, Codex and Antigravity dialogs answered from the conversation and To do: permissions, questions with several parts (Claude hooks, Codex rollout), plan approval (Claude, Codex, Antigravity artifact review), free-text options, numbered and cursor menus, session-only menu choices; other CLIs answered in their terminal; Loom policy requests |
| Model, effort, mode | Claude, Codex and Antigravity: read from the CLI footer, changed through the CLI's pickers and Shift+Tab for the session only (`POST /sessions/:id/controls`, `GET /sessions/:id/models`) |
| Reasoning | Claude (when written in clear), Codex (reasoning summaries), Antigravity (each step), OpenCode (reasoning parts), Pi (thinking blocks); live label and duration |
| `/` menus | Claude, Codex and Antigravity: `/model`, `/effort` and Antigravity `/mode` pick in the `/` list and apply with `POST /sessions/:id/controls` (nothing sent before the choice); other menus become a live card that follows the CLI's screen (cursor, levels, tabs, ←/→ settings, search, scrolled lists); keys forwarded with `POST /approvals/:id/keys` |
| Commands in the thread | Claude `/` and `!` commands and Pi `!` commands from their transcripts; Codex and Antigravity `/` commands sent from Loom, read from the screen |
| Plans and compaction | Claude `ExitPlanMode`, Codex plan items; Claude, Codex, OpenCode and Pi context compaction |
| File changes and diffs | Native for Claude, Codex, OpenCode and Pi |
| Git status, files, preview, uploads | Native, all repositories under the session folder |
| Activity, subagents | Native (subagents: Claude) |
| Model, cost, context, tokens | Claude (status line), Codex (rollout), OpenCode (database), Pi (transcript); quotas from Loom's quota reader |
| Scheduled tasks | Native: once, interval, daily, weekly, run now, history, capability-folder tasks |
| Reboot restore | Native: sessions a host reboot stopped are offered for restart |
| Workspace trust on first launch | Native: confirmed for the folder the user chose (Claude, Codex, Antigravity) |
| CLI management | Native: enable/disable, install with the documented command, version check against the verified baseline |
| Import from Codeman | Native: sessions (live panes adopted), schedules, defaults |
| Respawn/Ralph loops, orchestrator plans, Docker/remote cases, tunnel, voice, web tabs, multi-user | Not carried over (Loom has its own machines, voice, orchestration and access control) |
