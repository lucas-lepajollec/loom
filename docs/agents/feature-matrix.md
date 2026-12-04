# Agents feature matrix

Status of each capability with Loom's engine. **Native** = served by the
engine; **Per CLI** = depends on what the CLI exposes; **Not carried over** =
a Codeman feature Loom did not use.

| Capability | Status |
| --- | --- |
| Session list, state, live updates | Native: SSE events, working/idle from the CLI's working line, Claude hooks |
| Create, start, restart, close, detach, rename, pin | Native |
| Resume a past conversation | Claude, Codex, OpenCode and Pi list saved conversations by their native ID. Antigravity accepts a conversation ID at launch. Other supported CLIs resume the latest conversation in the folder. |
| Prompts | Native: multi-line paste, Enter re-sent while the composer holds the text, at-most-once delivery |
| Conversation view | Per CLI: Claude (JSONL with tools), Codex (rollout with commands, file changes and errors), Antigravity (SQLite steps), OpenCode (SQLite WAL `opencode.db` with tools, reasoning, edits and errors), Pi (session JSONL with tools, reasoning, edits, `!` commands and errors); terminal for the others |
| `/` menu | Native built-ins and discovered resources. OpenCode reads project and user Markdown and JSON/JSONC commands. Pi reads project and user prompt templates and skills. Commands registered at runtime by Pi extensions remain available in Pi. |
| Terminal and grid | Native: tmux capture with history, live WebSocket, resize arbitration between devices |
| To do and approvals | Claude, Codex and Antigravity permission, question and plan dialogs. OpenCode tool permissions and Pi project trust also use the shared approval cards. Loom policy requests use the same To do view. |
| Model, effort, mode | The engine reads the native footer. Claude, Codex and Antigravity expose model, reasoning and mode controls. OpenCode exposes models, variants and primary agents such as Build and Plan. Pi exposes models and model-dependent thinking levels. The controls drive each CLI's pickers. |
| Reasoning | Claude (when written in clear), Codex (reasoning summaries), Antigravity (each step), OpenCode (reasoning parts), Pi (thinking blocks); live label and duration |
| `/` dialogs | The shared live menu follows the native screen for OpenCode and Pi pickers, alongside the existing Claude, Codex and Antigravity menus. Menu choices and navigation use `POST /approvals/:id/keys` and the approval endpoint. |
| Commands in the thread | Claude `/` and `!` and Pi `!` come from their transcripts. Loom captures visible output from local slash commands in Codex, Antigravity, OpenCode and Pi. |
| Plans and compaction | Claude `ExitPlanMode`, Codex plan items; Claude, Codex, OpenCode and Pi context compaction |
| File changes and diffs | Native for Claude, Codex, OpenCode and Pi |
| Git status, files, preview, uploads | Native, all repositories under the session folder |
| Active tools, interruption | OpenCode and Pi use the shared active-tool display and forward the native Escape interrupt. |
| Activity and background tasks | Claude shells, agents and monitors, Codex exec sessions, and OpenCode detached jobs. Pi core runs its tools in the foreground. |
| Model, cost, context, tokens | OpenCode and Pi read the current model from the footer and usage from the database or JSONL when reported. Claude uses its status line and Codex uses its rollout. Quotas come from Loom's quota reader. |
| Scheduled tasks | Native: once, interval, daily, weekly, run now, history, capability-folder tasks |
| Reboot restore | Native: sessions a host reboot stopped are offered for restart |
| Workspace trust on first launch | Loom confirms the selected folder for Claude, Codex and Antigravity. Pi presents its project trust choices to the user. |
| CLI management | Native: enable/disable, install with the documented command, version check against the verified baseline |
| Import from Codeman | Native: sessions (live panes adopted), schedules, defaults |
| Respawn/Ralph loops, orchestrator plans, Docker/remote cases, tunnel, voice, web tabs, multi-user | Not carried over (Loom has its own machines, voice, orchestration and access control) |
