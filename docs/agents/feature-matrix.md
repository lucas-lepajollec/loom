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
| Conversation view | Per CLI: Claude (JSONL with tools), Codex (rollout with commands, file changes and errors), Antigravity (SQLite steps); terminal for the others |
| `/` menu | Native: built-in commands, project and user commands, skills of the session's CLI |
| Terminal and grid | Native: tmux capture with history, live WebSocket, resize arbitration between devices |
| To do and approvals | Claude, Codex and Antigravity dialogs answered from the conversation and To do (numbered options, read from the screen and Claude hooks); menus opened by a `/` command shown as choice cards; other CLIs answered in their terminal; Loom policy requests |
| Reasoning | Claude (when written in clear), Codex (reasoning summaries), Antigravity (each step) |
| File changes and diffs | Native for Claude and Codex |
| Git status, files, preview, uploads | Native, all repositories under the session folder |
| Activity, subagents | Native (subagents: Claude) |
| Model, cost, context, tokens | Claude (status line), Codex (rollout); quotas from Loom's quota reader |
| Scheduled tasks | Native: once, interval, daily, weekly, run now, history, capability-folder tasks |
| Reboot restore | Native: sessions a host reboot stopped are offered for restart |
| Workspace trust on first launch | Native: confirmed for the folder the user chose (Claude, Codex, Antigravity) |
| CLI management | Native: enable/disable, install with the documented command, version check against the verified baseline |
| Import from Codeman | Native: sessions (live panes adopted), schedules, defaults |
| Respawn/Ralph loops, orchestrator plans, Docker/remote cases, tunnel, voice, web tabs, multi-user | Not carried over (Loom has its own machines, voice, orchestration and access control) |
