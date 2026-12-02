# Agents module deployment

## Requirements

- **tmux** on the machine where Loom runs (Linux or macOS). Windows keeps the
  external Codeman option only.
- The CLIs you want, installed and signed in on that machine for the user Loom
  runs as. Loom never logs into them. Settings → Agents → CLIs installs a
  missing one with its documented command.

## How it runs

`loom web` starts the engine. Sessions run in a tmux server named after the
Loom data folder. Under systemd the server is started in its own user scope
(`systemd-run --user --scope`), so restarting or updating the Loom service
leaves every session running; Loom re-attaches when it comes back. This needs
a user manager (`loginctl enable-linger <user>` for a service started at
boot). Without one, sessions stop with the service.

State lives in `<LOOM_HOME>/agent-engine/` (sessions, schedules, settings, the
hook key). Conversations stay where each CLI writes them.

## Moving from Codeman

An installation connected to Codeman keeps it until you move: Settings →
Agents → Engine → **Move to Loom's engine**. Loom imports Codeman's sessions
(running ones keep running, with the same ids), its schedules and defaults.
Then stop Codeman so its schedules do not run twice:

```bash
systemctl --user disable --now codeman-web
```

tmux keeps the imported panes alive; Codeman's attach clients stop with it.
From a shell on Loom's machine, the same import is
`POST /api/v1/import/codeman` on the engine socket
(`<LOOM_HOME>/agent-engine/engine.sock`), and `<LOOM_HOME>/agents.json`
(`{"backend":"loom"}`) selects the engine.
To go back, start Codeman again and choose **Go back to Codeman**.

## Operate

- `tools/check-agent-clis.sh` compares the installed CLIs with the versions
  this Loom was verified with. Run it after updating a CLI; the engine page
  shows the same comparison.
- Settings → Permissions → **Agent sessions** can require confirmation for,
  or deny, launches. Permission modes of the CLIs themselves are in
  Settings → Agents → New sessions.

## Security notes

- The engine listens only on a unix socket readable by Loom's user. The browser
  reaches it through Loom's authenticated, origin-checked routes.
- Anyone who can use Loom can drive agent sessions. Protect Loom with its
  access password before exposing it to a network.
- The default permission mode for Claude Code is to proceed without asking,
  as it was with Codeman. Change it in Settings → Agents.
