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

- **Bots mode** in the sidebar lists the bots like a messaging app, and the
  conversations of the open bot, whatever started them (Loom, a chat channel,
  a scheduled task).
- A **conversation** streams the bot's answer, what it says while working,
  and the tools it uses. When Hermes asks for approval before a command (its
  manual approval mode), the request appears in the conversation with the
  same choices as in Hermes: once, for this conversation, always, or deny.
  **Stop** asks Hermes to interrupt the turn; closing the stream alone would
  leave it running.
- The composer picks the **model** of the next message among the providers
  the bot is signed in to; by default the bot uses its own model.
- The bot's **name, description and picture** are the ones Hermes shows
  (`profile.yaml` and `assets/avatar.*` of its profile). Renaming the bot in
  Loom writes `display_name` and `description` there, so Hermes shows the
  same.
- The **bot sheet** shows what the bot is doing right now, its objectives, the
  time it spent working today and over seven days, its recent conversations,
  scheduled tasks and channels. Scheduled tasks can be run, paused, resumed,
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

A bot reaches Loom's tools (machines, connections, files, subagents) through
the MCP gateway like any other MCP client. Configure the gateway URL and a
token in the bot's own MCP settings; Loom never writes the bot's settings.
