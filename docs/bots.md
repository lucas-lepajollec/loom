# Bots

A bot is an always-on assistant that runs on its own machine with its own
engine, such as [Hermes Agent](https://hermes-agent.nousresearch.com). Loom
does not replace the bot: it talks to the bot's own API, shows its work and
gives it objectives. The bot keeps its memory, skills, settings and channels.

## Connecting a bot

**Bots > Add a bot** asks for the engine, the machine, the API address and the
API key. Loom checks that the bot answers before it keeps it. The key is sealed
in Loom's secret store on the Loom server; the browser never receives it.

For Hermes Agent, enable its API server in the bot's `.env`:

```bash
API_SERVER_ENABLED=true
API_SERVER_HOST=0.0.0.0   # only when Loom runs on another machine
API_SERVER_KEY=<a long random value>
```

then restart its gateway. The API listens on port 8642 by default.

### Several bots in one install

One Hermes install can run several bots: each profile has its own
personality, memory and key, and the gateway serves profile `p` at
`<address>/p/<p>/`. Loom looks for Hermes in the home folder of each Loom
machine's user (at most once a minute) and lists every profile it does not
show yet under **Found on your machines**, with no bot to connect first. A
profile whose API is off, or listens only on its own machine, says so. **Connect** gives the profile its
own `API_SERVER_KEY` in its `.env` when it has none, then adds it as a bot;
the key goes from the bot's machine to the Loom server only.

### Creating a bot

A bot in Loom is always a bot of its engine. **Add a bot > New bot** asks the
connected Hermes install to create it: `hermes profile create` clones the
default profile (model, keys, skills; not its chat channels) and the
personality becomes the new profile's `SOUL.md`. Hermes owns the bot and shows
it in its own apps; Loom then connects to it like any other profile.

## What Loom shows

- The **Bots page** lists your bots with how each one uses Loom (its own
  key, tools only or a local copy), and a menu to open its conversation, its
  sheet, its sync settings, edit it or remove it. Below, each supported
  engine shows the machines it is installed on and how many profiles run
  there.
- **Bots mode** in the sidebar lists the bots like a messaging app, and the
  conversations of the open bot, whatever started them (Loom, a chat channel,
  a scheduled task).
- A **conversation** streams the bot's answer, what it says while working,
  and the tools it uses. When Hermes asks for approval before a command (its
  manual approval mode), the request appears in the conversation with the
  same choices as in Hermes: once, for this conversation, always, or deny.
  When the bot asks you a question during its turn (Hermes's clarify tool),
  it appears too: pick one of its answers, write your own, or skip it.
  Hermes's session stream does not carry these questions, so Loom reads the
  running turn from `/v1/runs` while it lasts.
  **Stop** asks Hermes to interrupt the turn; closing the stream alone would
  leave it running.
- The composer picks the **model** of the next message among the providers
  the bot is signed in to; by default the bot uses its own model.
- The bot's **name, description and picture** are the ones Hermes shows
  (`profile.yaml` and `assets/avatar.*` of its profile). Renaming the bot in
  Loom writes `display_name` and `description` there, so Hermes shows the
  same.
- The **bot sheet** has four tabs. **Profile**: engine, machine, model,
  personality (the bot's `SOUL.md`, editable), channels and Loom tools.
  **Tasks**: objectives and scheduled tasks. **Activity**: what the bot is
  doing right now, the time it spent working today and over seven days, and
  its recent conversations. **Sync**: see below. Scheduled tasks can be run, paused, resumed,
  deleted or added; they stay in Hermes and run even when Loom is closed.
- **Objectives** are tasks the bot pursues on its own until they are done or
  blocked. For Hermes they are Kanban tasks in goal mode, assigned to the
  bot's profile. Hermes has no HTTP API for its board, so this needs the bot's
  machine to be a Loom machine: Loom runs `hermes kanban` there, under the
  same policy as any machine command.

## Bot engines

Each engine is an adapter in `internal/loom/bots_*.go` that maps its API onto
Loom's shapes (status, conversations, messages, streamed answer, scheduled
tasks, skills, objectives). The page does not depend on one engine; an
adapter returns "not supported" for what its engine does not offer.

## Loom's tools in the bot

A bot reaches Loom's tools (second brain, memory, machines, connections,
coding agents) through the MCP gateway like any other MCP client. In the bot
sheet, **Sync > Give Loom's tools** creates a key for this bot alone and
writes the gateway in the bot's own MCP settings (for Hermes, `mcp_servers`
in its profile's `config.yaml`), at the address the bot's machine reaches
Loom. Hermes loads it at its next check of its MCP servers. **Remove the
tools** deletes the entry and the key stops working; removing the bot from
Loom revokes it too and takes it out of the bot's settings.

**Profile > Loom tools** sets what the bot may do, per area: read and write,
ask (reads pass, each write waits for your approval in Loom), read only, or
no access. These rights apply to calls made with the bot's own key, on top of
Loom's permissions.

## Local copy

With **Tools and local copy**, Loom also copies to the bot's machine:

- the **second brain**: a source with a Git remote is cloned under
  `<profile>/loom/brain/<source>/` and pulled at each sync; the bot commits
  and pushes its own writes, and a sync sends commits it could not push. An
  address that uses an SSH alias of Loom's machine is expanded. When the
  bot's machine cannot clone (no access to the repository), and for a source
  without a remote, the bot gets a read-only copy of the Markdown files
  instead (up to 4 MB compressed), and the sync says why. Credential files
  are never copied. A copy that holds writes not sent back is never deleted;
- Loom's **skills**, under the bot's skills in `loom/`, with a
  `loom-offline` skill that tells the bot where its copy is when Loom's tools
  do not answer;
- chosen **connections**, written as `loom-<name>` MCP servers in the bot's
  settings, with their credentials only after you confirm.

The bot's memory and conversations belong to its engine: Loom never copies
them. Loom syncs every 30 minutes, and **Sync now** runs it at once. Writes go
through the bot machine's Loom node, so the bot's machine must be a Loom
machine.

## Conversations

The sidebar re-reads the open bot's conversations every few seconds while
the page is visible: a conversation started on a chat channel, in the bot's
own app or by a scheduled task appears by itself, and the open conversation
shows its new messages.
