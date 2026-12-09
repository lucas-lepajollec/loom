# Changelog

## [Unreleased]

- **Phone**: the side menu shows each recent session's CLI logo and has a
  search button, and its background now matches the status bar around the
  pushed screen's rounded corners. Sessions and discussions have a centred
  title with a round action capsule, Conversation/Terminal is a full-width
  switch, and the terminal key row (Esc, Tab, Ctrl, arrows) is shown by
  default.
- **Phone**: pages opened from Settings or Machines show a small centred
  title in the bar. Settings sections are grouped in one card, buttons and
  pills are lighter while keeping a large touch area, short approval choices
  sit side by side, and machine resources use two columns.
- **Phone**: a new look for the mobile app. Pages have round floating buttons
  and a large title. The tab bar floats, with a sliding highlight, and keeps
  four tabs: Activity moves to the side menu. A white button starts a new
  session. The side menu pushes the screen aside and lists recent sessions.
  Sheets float above the bottom edge. Filters and section tabs are pills. The
  status dot is neutral and turns red only when something is down. Pages and
  lists enter with short spring animations, which respect reduced motion.
- **Phone**: the large title folds into the bar when a page scrolls. Every
  page section uses pill tabs, cards are borderless groups, conversations get
  a floating composer, and the terminal page and sheet close buttons use the
  same round buttons.
- **Phone**: swiping from the left edge moves the page with the finger and
  goes back when released far enough; on a tab page the same swipe opens the
  side menu.
- **Agents**: what an agent showed with `loom_show` is saved in Loom's data
  folder, so it stays under older answers after Loom restarts or updates.
- **3D previews**: horizontal drag and the Left/Right keys follow the pointer
  like the vertical axis and zoom.
- **Pinned previews**: the Preview tab of the side panel now really scrolls
  on desktop (the pane kept the overflow lock of single previews).
- **3D previews**: dragging up now tilts the model up (and the Up arrow
  matches), and scrolling up zooms in, instead of the inverted controls.
- **Pinned previews**: the Preview tab scrolls when several items are pinned.
  Pinned cards are still snapshots, so the mouse wheel scrolls the tab
  instead of a page or model inside a card; click a card to open it full
  screen.
- **Agents**: `loom_show` accepts files in hidden folders (such as
  `.loom-uploads`), and images or videos it shows from outside the session
  folder now display under the answer through the attachment permissions
  instead of disappearing. A PDF or other file outside the session folder
  opens in the viewer instead of showing a FORBIDDEN error.
- **Web previews** use one slim bar in Loom's style: back, forward, reload,
  the address (Enter to go), width and open in a new tab. Opening another
  site with a single preview origin (`LOOM_PREVIEW_BIND`) closes the previous
  one instead of failing.
- **Conversation**: the background tasks line above the message field no
  longer shows a pulsing orange dot.
- **Agents**: previews live in the conversation. Under each answer, files it
  names, images the agent wrote, local apps it names and anything the agent
  sends with the new `loom_show` tool show as images, videos and cards; older
  answers fold them into one line. A click opens a full-screen viewer for
  every type (images, PDF, video, code, Markdown, HTML, 3D, local apps) with
  arrows between items; the file tree, Files changed and links open there too.
  The pin keeps an item beside the conversation: the panel's Preview tab now
  only shows pinned items as a grid (full screen, unpin) and disappears when
  nothing is pinned. The cited-files list, the Preview buttons in the session
  header and panel, and the preview menu are gone. `loom_preview_open` is
  renamed `loom_show`.
- **Agents**: images an answer names, or that the agent wrote, show under
  the answer: large under the latest message, folded into a row of small
  thumbnails on older ones (a click unfolds them). A click opens the image
  viewer; the corner button opens it in Preview. Code files the agent
  changed are no longer added to Preview unless the answer names them:
  they stay under Files changed.
- **Images** you attach open in a full-screen viewer: click a thumbnail in
  the message field or in a sent message (Agents and Discussions). Arrows go
  through the images of the message, a click shows the image at full size,
  Escape closes. Images in a sent message now show as thumbnails instead of
  a file name.
- **Unload** reaches linked engines that are not Loom's active engine, such
  as a Strata or Basalt server a discussion loaded: each one under Other
  engines has Unload. The eject button of the sidebar engine card frees the
  whole GPU (Loom's engine and every linked engine) and shows whenever the
  GPU is in use; the Library's Unload does the same when no model is active.
- **Unload** works with every engine: Loom's llama.cpp, a llama.cpp router,
  Ollama, LM Studio (0.4 and newer), Strata, Basalt, TabbyAPI, Lemonade,
  vLLM (sleep mode) and SGLang free the
  model through their own API and stay ready; an engine Loom started that
  has no such API is stopped. **Unload** is a button on the Library's engine
  card, on each serving model of the other engines, and in the corner of the
  sidebar engine card. An engine that cannot unload says so instead of
  unloading Loom's own engine.
- **Agents**: a dialog answered from Loom no longer comes back while the CLI
  clears it from its screen (a second card, or one to answer in the
  terminal), and a new request from a session replaces the previous one in
  the interface. Files attached in a conversation stay when you change page.
- The faded header of a conversation reaches less far and no longer covers
  the first messages.
- **Agents**: a CLI dialog first seen while it was still drawing can now be
  answered from Loom (its card no longer stays "answer in the terminal"), and
  the card's excerpt shows the dialog rather than the top of the screen.
  Antigravity sub-agents started with full access no longer ask before each
  tool, and get the effort they were started with.
- The message ruler of a conversation uses short ticks of one size and hides
  when the conversation leaves no room for it.
- **Sidebar.** Both modes share one order: Machines first, then Agents or
  Models, Files or Engines, Connections or Tools, and Activity last.
  Machines is now available in Discussion mode, and Activity opens on Usage
  there.
- **Models** gathers Cloud, the local Library, Hub and Voice in one page.
- **Tools** is a new Discussion page for what the AI can use in a
  discussion: web search and MCP tools, each with its settings and whether it
  is on in new discussions.
- The background behind a short conversation no longer stops with a hard
  edge under its content.
- OpenCode and Pi have native slash commands, composer controls, approvals
  and exact resume in Conversation. OpenCode follows the selected terminal
  tab so earlier turns stay visible, and shows detached jobs and reported cost.
- **Models > Agents** makes Loom's models available in OpenCode and Pi with
  one switch: pick the models, refresh, or keep them in sync. Loom merges its
  entry into their config, keeps the rest, and backs the file up once.
- A new agent session opens on its most recent conversations from the same
  CLI and folder, to pick one up in a click, instead of the raw terminal. The
  terminal stays one click away.
- An OpenCode conversation reopened with `--continue` or `/sessions` shows in
  the Conversation view: Loom recognises its title on screen. A session whose
  conversation appears after launch, such as a resume, fills in without
  reloading the page.
- Switching back to an agent terminal shows it at once at the bottom instead
  of replaying its history from the top.
- **Conversations** scroll more reliably. The composer floats over the end
  of the thread so the scrollbar reaches the bottom, the view follows blocks
  that keep growing, and resizing the side panel or terminal keeps the same
  message in place. A finished turn is read again so its last message shows
  in full. Sent messages appear at once instead of waiting for the CLI.
- The message rail is centred on the thread, magnifies around the pointer and
  shows a cleaner preview. The composer reads **+**, commands, terminal and
  approval mode on the left, and one model menu holding model and reasoning
  on the right; menus end with a small arrow. Discussions use the same bar.
- Antigravity workers receive their first task reliably: Loom waits until
  its input is drawn before typing.
- **Agent terminals** keep their scroll position while panels resize and
  restore the tmux screen and scrollback after a connection drop or Loom
  restart. Large output bursts are rendered in smaller batches.
- **Agent conversations** list running background tasks above the composer,
  including Claude Code shells, agents and monitors, and Codex exec sessions.
- **OpenCode and Pi conversations.** OpenCode (SQLite `opencode.db` with WAL)
  and Pi (session JSONL) sessions now open in the Conversation view with
  prompts, answers, reasoning, tool calls, active tools, file edits and diffs,
  compaction, errors, interruptions and the reported model.
- **Engines** is split into three tabs. **My engines** shows the engine
  serving conversations with its memory use, then every engine ready to take
  over, grouped by machine, with **Use** to switch. **Library** lists the
  engines to install or link. **API** holds the OpenAI-compatible settings.
  An engine can be added several times: each one needs its own name and
  address (or install folder), and saved engines can be renamed.
- **Models** lists every model in one place with the engine that runs it:
  presets and GGUF files with their llama.cpp build, and the models of linked
  engines such as Strata or Basalt. GGUF files stay listed while a linked
  engine serves. The conversation model picker is grouped by engine, and
  choosing a model of another engine switches to it.
- **Engine details.** The serving card lists what a linked engine reports:
  whether its model is loaded or asleep, accepted inputs, context, parallel
  requests, default sampling, version and address. The discussion's
  Parameters panel shows the same for a linked engine. Each llama.cpp build
  is named by its release (`llama.cpp b12977`) and says whether it was built
  on the machine or is an official binary, which presets use it and whether
  it is the default. A llama.cpp variant installed by Loom, such as PrismML,
  is listed once.
- **Claude Code cost.** On a subscription, the session's dollar amount is
  shown as the API-rate equivalent computed by Claude Code, not as a charge.
- **Sidebar.** In Discussions, the engine card with GPU and system memory is
  back above the account.
- **Agents run on Loom's own engine.** Claude Code, Codex, Antigravity and the
  other CLIs start in tmux on Loom's machine, without a Codeman server. The
  Agents interface is unchanged. Sessions keep running when Loom restarts.
  Conversations are read from each CLI's own files: Claude Code (with tool
  calls and their results), Codex (commands, file changes, turn errors) and,
  new, Antigravity. Typing `/` lists the session's CLI commands and skills.
  Prompts keep their line breaks. Settings → Agents shows the engine's
  settings, the installed CLI versions against the verified ones, and imports
  sessions, schedules and defaults from Codeman. An installation connected to
  Codeman keeps it until it moves. `tools/check-agent-clis.sh` checks installed
  CLIs after an update.
- **Agent requests are answered in the conversation.** Permission dialogs of
  Codex and Antigravity now get the same card as Claude Code's, in the
  conversation and in To do, with each option's description. The terminal
  view no longer shows a banner above the terminal. A menu opened with a `/`
  command (for example Codex `/permissions`) appears as a choice card without
  counting as a request.
- **Conversations** show the model's reasoning, folded, for Claude Code,
  Codex and Antigravity when the CLI writes it. A turn that changed many files
  lists five and links to the Changes tab for the rest.
- **Faster reload.** The page preloads its modules in one round trip, the
  session list and the open conversation reappear from the last known state,
  and the list is read without waiting for the event stream.
- **Phone.** The session panel uses the sheet's background with its tabs on
  one scrolling row; the message field puts the text above its buttons.
- **Every request an agent waits on is answered in the conversation.** Claude
  Code and Codex questions with several parts become one card with a step per
  question, multiple choice and a free answer. Plans waiting for approval
  (Claude Code, Codex, Antigravity artifact review) show the plan with the
  CLI's choices; a choice that asks what to change opens a field in the card.
  Menus without numbers (Antigravity) are answered with the arrow keys, and a
  menu that can apply to one session defaults to that. New requests no longer
  raise a toast: they wait in the conversation and in To do.
- **Model, effort and mode from the message field.** Claude Code, Codex and
  Antigravity sessions show their model, reasoning effort and permission mode
  under the message field and in the session panel. Loom reads them from the
  CLI and changes them through the CLI's own menus for this session only; the
  CLI's defaults for new sessions are left unchanged.
- **Conversation.** Consecutive tool calls fold into one line ("read 3 files ·
  ran 2 commands"); shell commands show as `$ command` with their exit code,
  file reads and edits link to the preview. Reasoning reads "Thinking…" while
  it runs and "Thought for 8 s" after. Plans, context compaction and the `/`
  and `!` commands the user runs, with what the CLI printed, appear in the
  thread.
- **Phone.** The session panel fills its sheet and scrolls; the preview tab
  scrolls inside its own frame.
- **`/` menus work like the CLI.** A menu opened by a `/` command becomes a
  card that follows the CLI's screen: the highlighted option, the next level
  (Codex model, then its reasoning level), a ←/→ setting shown as levels to
  tap (Claude and Antigravity effort), a search box, and lists that scroll.
  Arrow keys, Enter and Esc go to the CLI as in the terminal. Any interactive
  screen a `/` command opens is covered, numbered or not.
- **Choosing a `/` command does not send it early.** Enter or a tap on
  `/model` turns the `/` list into the model list, with the reasoning effort
  on ←/→; only the final choice reaches the CLI, for this session. `/effort`
  and Antigravity's `/mode` work the same way. Other menus (`/permissions`,
  `/resume`…) open in the place of the list, their tabs included, and leave
  nothing in the thread when closed without a choice. A command whose
  argument is optional runs with Enter, as in the CLI; Tab completes it. Lists
  longer than the CLI's terminal are read in full.
- **Phone.** Model, reasoning and mode sit in one button next to `+`.

## [0.3.1] - 2026-11-30

> Back up `LOOM_HOME` before updating. Existing Second Brain settings and files are preserved. Paired nodes can be updated from Machines. For a binary rollback, use the saved previous binary and restore data from the pre-update backup if needed.

- **Files** remembers a starting directory for each machine. The source menu
  switches between the file explorer and one Second Brain hosted on Loom or
  a paired node. Changing the Second Brain location leaves the existing files
  in place.
- **Node updates** can be installed from a machine's card or together from
  Machines. The Loom update dialog can install the paired nodes first.
- **Notifications** show a count and in-app banners for new requests, replies
  and updates. Node updates link to their machine.

- **Scheduled tasks** now put the next run, pause switch, edit and delete
  controls in each row. Search by name, agent or workspace and filter by
  status. Capability-folder tasks and run history have their own sections.
- **Connections and Machines** use the Loom mark for its MCP. Skill logo
  uploads accept the advertised size and imported skill names. Machine cards
  and details use text labels for their identity, services and agents.

- **Engines in Discussions** adds one-click setup for Ollama, KoboldCpp,
  ik_llama.cpp, TabbyAPI, mistral.rs and Lemonade alongside llama.cpp, vLLM,
  SGLang and MLX. Pick an installation folder on the target. Loom creates and
  remembers a child directory per engine. llama.cpp PrismML adds adapted CPU,
  CUDA and Metal setup for Bonsai, including 27B MTP variants and presets.
  The selected machine determines the installer, recommended
  model or manual guide. Connect a detected engine from the same workflow.
  Paired Nodes and eligible Linux SSH machines use the existing installation
  policy. See [Engines](docs/engines.md).
- **Model-aware discussion settings** use GGUF metadata, managed engine
  settings and the selected cloud model's reported parameters. Cloud
  generation settings are saved per discussion and validated before sending.
- **Preview menu** replaces file tabs with searchable favorites, recent
  previews and history. Source files follow their Codeman session, including
  remote workspaces and authorized attachments. Discussions can open HTML,
  SVG, Markdown and public page previews from the reply.
- **SearXNG** can use explicitly selected engines and reports unavailable
  engines when a search returns zero results.
- **Reliable quotas**. Each subscription account is read on its own in the
  background, so one slow or failing CLI no longer hides the others. The last
  known value stays visible with its age, readings survive a restart, a passed
  reset shows 0 % and triggers a new reading, and agents without a readable
  quota are named.
- **Editable skills and MCP, with undo**. Create, edit and delete skills from
  Connections, add logos to skills and MCP servers, and restore any skill or
  MCP server deleted or replaced in the last 7 days, from Loom or by an agent.
  Deletions offer Undo right away. Agents get `loom_skill_edit`,
  `loom_connection_logo`, `loom_connections_history` and
  `loom_connections_restore`, each write behind owner approval.

- **Agents › To do** brings live work, pending requests and recent results
  together on desktop and mobile. Multiple requests can stay open in a single
  conversation. Terminal prompts include an excerpt and a link to the live
  terminal. Loom and Codeman requests with explicit choices can be answered
  from the board or the conversation. Requests from external clients also
  appear in To do.
- **Gateway fixes**. Tool result schemas accept fields added by later Loom
  versions, so already-connected agents keep working after an update.
  `loom_machine_run` rejects a command over 2000 bytes with a clear error
  before asking for approval.
- **Session previews**. The Preview tab in agent sessions and Local/Cloud
  discussions displays live development apps, 3D geometry, images, media, PDF,
  standalone HTML, Markdown and source. Expand a preview or test a web layout
  at desktop, tablet and phone widths. Agents can suggest artifacts with
  `loom_preview_open`. See [Session previews](docs/development-previews.md).
- **MCP Code Mode & cached discovery**. MCP Code Mode chains, filters and
  projects external tool calls in one turn. Gateway and chat discovery use
  cached catalogs while servers refresh in the background. Agents can list
  servers and propose edits for owner approval. Connections shows discovery
  latency and keeps saved credentials on partial edits.

- **Paired node port recovery**. Loom verifies and saves a paired node's new
  listener after a connection failure on its old port. Machines and the agent
  gateway expose the saved node URL.
- **External MCP in Connections**. Add, edit, test, disable and import MCP servers,
  or fill the setup form from the official registry. On-demand discovery serves
  individual tool schemas to agents and Local/Cloud discussions, and Connections
  shows estimated token savings. Existing direct tool names still work for
  servers configured for direct exposure. Agent registration proposals require
  owner approval.
- **Local engine catalog** shows hardware compatibility, loopback detection,
  installation and direct links for sixteen engines on Loom and Loom Node,
  including Strata, Basalt, mistral.rs, KTransformers and exo.
  Saved direct connections can be switched independently, with upstream
  credentials sealed at rest.
- Added managed SGLang with native per-model settings and the shared Hugging
  Face cache, managed MLX on Apple Silicon, Ollama pull and unload, and native
  model metadata for linked Ollama and LM Studio.
- The API panel offers copyable external client configurations for OpenCode,
  Codex, Claude Code, Pi, Continue and OpenAI-compatible clients.

- **Flat edge-to-edge workspace redesign, Pixel Matrix ambient canvas & Codex-style live motion**:
  - Switched the desktop shell to a flat, borderless edge-to-edge monochrome
    layout (Paradev / Codex / Linear grammar) with whisper-quiet hairlines,
    unified `48 px` headers, flat matte cards, and a resizable side panel shared
    between both Agent sessions and Discussions.
  - Added a lightweight monochrome **Pixel Matrix** dithered ambient canvas
    (`ui/ambient.js`) behind the sign-in screen and empty new-session views,
    with centered welcome + composer framing and auto-pause when hidden.
  - Replaced colored session dots and status bubbles with Codex-style metallic
    text shimmer (`.shimmer-text`) and a 2×2 monochrome pixel-matrix live
    indicator (`.loom-pulse`) across the sidebar, session header, overview,
    mosaic, subagents, and live conversation steps; kept `⋯` row actions strictly
    hover/focus-only so they never overlap the active session status.
  - Kept the discussion parameters panel closed by default on startup and on
    **New session**; isolated session cookie names on non-default ports
    (`loom_session_<port>`) so running a local test server alongside production
    on the same IP no longer logs either session out.
- **Resizable tabbed agent side panel, document preview & responsive login**:
  - The agent session panel can now be resized smoothly from its left handle
    (persisted width, double-click or keyboard reset) and is organized into
    dedicated tabs: **Session**, **Changes**, **Files**, **Subagents**, and a
    dynamic **Preview** tab.
  - **Changes** renders expandable file cards with inline unified diffs and a
    quick-preview button, **Files** adds live tree filtering and opens directly
    in the Preview tab, and **Subagents** displays live badges and inline
    transcripts without forcing modals.
  - **Preview** appears automatically when an agent references Markdown or code
    files in conversation (with clickable doc chips and file links in the thread,
    a quick button in the panel, Markdown rendered/source toggle, and a recent
    doc switcher).
  - The Loom sign-in screen is redesigned for desktop and mobile viewports
    (safe-area padding, show/hide password toggle, crisp error banner, keyboard
    scrolling), alongside subtle desktop sidebar polish.
- **Security & CodeQL hardening**:
  - Added explicit path-traversal guards in prebuilt archive extraction
    (`extractArchive`) and voice model deletion (`voiceDeleteModel`), bounded
    model shard discovery and download buffer allocations, quoted plain-text
    tool output identifiers with `%q`, and tightened the markdown security test
    pattern.
- **Performance and responsiveness (UI, server & nodes)**:
  - Agent conversations now use an in-memory LRU cache (`stale-while-revalidate`)
    with scroll restoration, `AbortController`, overlap guards, and structural
    equality checks: returning to an active session displays immediately with no
    loading skeletons while refreshing silently in the background.
  - Bounded Markdown LRU cache (`md.js`), memoized turn/diff rendering,
    rAF-throttled minimap with cached offsets, fixed array-returning store
    selectors that caused unnecessary re-renders, on-demand Codeman history
    loading, coalesced mid-turn transcript updates, and adaptive engine/VRAM
    polling when the local engine is stopped.
  - HTTP `gzip` compression (with automatic bypass for SSE, WebSockets, binary
    media and small bodies) on both Loom web (HTTP/HTTPS) and `loom node serve`,
    `ETag` / `304 Not Modified` revalidation on `/next/*` UI assets, lazy-loaded
    secondary pages, pooled keep-alive transports for remote nodes, and
    zero-sleep cached `/proc/stat` deltas for faster local and node metrics.
- **Session states that ask for attention**: Approval, Question, and "Done ·
  not seen" for work that finished since you last opened the session. They
  appear as plain words, with no coloured dot, in the sidebar, the phone
  session list, the session header and the phone Inbox. Opening a session marks
  it as seen.
- Phone **Inbox** routes instead of answering: tapping an approval, a question
  or a waiting session opens its conversation, where the request sits in the
  composer with the whole thread around it.
- The session panel sets **Claude Code's effort** (`/effort`) next to its
  model (`/model`). A change asked while the agent works is sent when the turn
  ends. Codex chooses its model in its own terminal picker, so Loom only shows
  it.
- Phones:
  - The bottom bar keeps its bubble shape but sits closer to the screen edges
    and uses Loom's own style: a plain surface, a thin border, the current tab
    on a soft fill, with no glass reflections.
  - The page background now runs to the top of the screen, and the status bar
    takes the same colour (`theme-color`), so no darker band sits above the
    title. A short, smooth fade under the top edge blends scrolling content into
    it.
- Connections: the side panel scrolls when a skill's instructions are long.
- **Agent conversations** are rebuilt on a shared conversation kit:
  - Each turn shows the request, then the work, then the final answer. Once a
    turn ends, its intermediate messages and steps fold under "Worked for 2 min
    14 s".
  - A running command shows live with its elapsed time.
  - Files the agent edited appear as a "3 files changed +71 −14" card, and each
    file opens on its real diff, read from Codeman's edit history.
  - An approval or a question now sits in the composer, above the text field.
    Typing there tells the agent what to do instead.
  - Codex approvals, which Codeman leaves to the terminal, are answered from the
    conversation. Loom reads the dialog's choices on screen (Yes `y`, Always
    `a`, No `Esc`) and sends the key only while the dialog is still shown.
  - Long sessions show their last 30 turns, with a button to load earlier ones.
  - Interruptions are a short line, and pasted files appear as chips.
- Agent sessions and Loom discussions get a message rail on the left of the
  thread, one tick per message, with a preview on hover and a click to jump
  there, plus a "back to bottom" button.

- Installed app on iPhone: no more blur over the top of the screen. The deprecated
  `black-translucent` status bar style made iOS 26 and later lay a system blur over the top of
  Home Screen apps; Loom now uses the default style, an opaque status bar in the theme colour
  with the app starting right below it. Remove Loom from the Home Screen and add it again: iOS
  only reads this setting when the app is added.
- **Connections** moves out of Agents to its own sidebar entry and becomes a
  plugins-style page: search, All / Skills / MCP filters, one card per skill or
  skill family and for the Loom MCP gateway, and a side panel with the skill's
  instructions and files. Skill descriptions written as YAML block scalars
  (`description: >-`) are now read in full, in Connections and through MCP.
- Agents › Connections shows agent access to Loom and a **capabilities folder**
  (`skills/` + `tasks/`). The folder's skills appear in the library and through
  MCP. A click links them into `~/.claude/skills` and `~/.agents/skills`, and
  links only: nothing is ever replaced. Agents › Tasks (formerly Scheduled)
  lists the folder's `tasks/*.md` and applies them as Codeman jobs. A `shell` task
  spends no model tokens. Related skills can be grouped in a family folder
  (`skills/<family>/<name>/`), linked as `<family>-<name>`.
  [Capabilities folder](docs/agents/capabilities.md)

## [0.3.0] - 2026-11-23

> **Upgrading from 0.2.x:** Back up `LOOM_HOME` before upgrading. Existing discussions, folders, presets, models, and archived transcripts are preserved. Native coding-harness adapters are retired in favor of the independent Codeman gateway (`Agents`). Remote node credentials and legacy `/v1` keys are transparently sealed in AES-256-GCM on startup. Pair or update remote `loom node` instances to `0.3.0` so pairing codes and `--listen lan` match.

- **Security & control-plane hardening (#180)**: strict `script-src 'self'` CSP with hashed importmap and externalized theme/AudioWorklet scripts; global HTTP security headers (`nosniff`, `Referrer-Policy`, `Permissions-Policy`, `COOP`, CA-cert-only `HSTS`); MCP gateway `MachineID` policy scoping, confirmation-by-default for high-impact tools (`loom_machine_run`, `agents__start_session`), and token revocation (`DELETE /api/mcp/gateway/token` + UI control); capability policy enforcement on local discussion tools; AES-256-GCM sealing of remote node keys and legacy `/v1` keys; 24+ char CLI web keys and failed-Bearer rate limiting; opt-in `LOOM_TRUST_PROXY` reverse-proxy support; RFC 6890 `publicIP` hardening and updated `SECURITY.md`.
- **Public demo, screenshots & documentation (#183)**: modernized `demo/` to run the current `ui/next` interface in English/French with live-simulated Codeman sessions, Second Brain notes, and 3-layer `noindex`; reproducible Playwright screenshot capture (`docs/screenshots/manifest.json`), `1280×640` social preview, and rewritten 10-section `README.md`.
- **CI & repository hygiene (#180)**: added `dependency-review.yml`, `/tools/editor` Dependabot coverage, CodeQL scanning, `Protect main` ruleset, fixed MIT `LICENSE` copyright holder and Windows `versioninfo.json` metadata.

- Loom has a standalone phone layout through 760 px. Sessions, Inbox, Usage,
  and More sit in the bottom bar. Inbox handles Codeman approvals, quick
  replies, recent completions, and interrupted-session restore. Discussions
  and agent conversations use bottom composers and sheets. The agent terminal
  keeps its key bar within reach. Web Push opens the relevant Inbox card or
  session. [Setup and notification rules](docs/notifications.md#web-push)

- On phones, More opens one-column Models, Agents, Machines, and Settings
  pages. Model actions, schedule editing, and machine pairing use sheets.
  Settings brings theme, default model, language, and device notifications
  into the index alongside links to the full settings pages.

- Loom uses shared button, dropdown, menu, segmented control, and dialog
  styles in both themes. Open menus close when their trigger is pressed
  again. Agent, model, vendor, and machine marks use unframed icons.
  See the [interface design guide](docs/design/ui.md).
- Retired the Environment API, Tasks snapshots and stream, project context
  editor and repo inspection, shared preference editor, benchmark picker
  catalog and standalone Brain page endpoints. Folder CRUD, session events,
  node benchmarks, MCP retrieval, transcripts and consolidation remain available.
- Files writes require POST. New private notes and state use owner-only
  permissions. Remote Files requests stay on the selected node. Market feeds
  use public network destinations. Node folder and workspace access follows
  the terminal module switch.
- Browser API-key status returns a masked value. Machine handshakes require a
  control bearer. Engine configuration and preset views omit stored credentials.
  Remote install and update actions check policy before dispatch. The Codeman
  gateway binds credentials to their saved server and account and redacts
  voice keys from settings reads and writes.

- Agents shows live sessions first, with current state and activity, plus
  a paged history across the harnesses Codeman reports. The harness table
  shows running session counts and installation status. Scheduled tasks
  now show the next run and launch result, and accept daily or weekly cron
  expressions. Agents settings cover Codeman’s stored preferences, with
  a write-only Deepgram key field.

- Updates: GitHub allows 60 anonymous API requests per hour per network.
  Loom now keeps a release lookup for 10 minutes (30 for llama.cpp), and once
  GitHub reports the limit it stops asking until the reset and says when to
  try again, instead of failing with "403 Forbidden".

- Every page now follows the approved mockups. Sidebar: filled New session
  button, waiting count on Agents, time on each session, compact engine pill.
  Discussions: title next to the model, model picker with search, all/local/
  cloud filter and grouped presets, local and cloud models; restyled settings
  panel and composer; copy an answer or save it to the second brain. Agent
  sessions: model menu (Claude Code), Compact and Clear, other sessions of
  the same harness. Models: Library, Hub, Cloud, Voice and Engine and API
  tabs; Voice and Jarvis share one page. Agents: overview with Codeman,
  attention, harness table and next runs; scheduled tasks list beside the
  editor; Codeman settings by group. Machines: one detailed card per
  machine. Settings: grouped rows, with the second brain folder. Activity:
  compact quota cards, resets and history.

- Cleanup: the Brain, project, Tasks and Environment pages, the Context
  panel and the old Agents session list are removed from the web app, with
  about 270 CSS rules that only they used.

- Files: a new page for the second brain, one folder of your own where
  agents work (`~/second-brain` by default, changeable from the page). The
  folder tree sits on the left like Obsidian, the note in the middle is
  edited as formatted text (never raw Markdown unless you ask), with a
  floating toolbar (text style, bold, italic, strikethrough, code, link,
  lists, checklists, quote, divider, table, image, undo) and a "/" menu to
  insert blocks. Notes save as you type; if a note changed elsewhere (an
  agent, another app) since you opened it, Loom says so instead of
  overwriting. Files changed outside the editor in the last day are marked.
  Rename, move, new note or folder; deleting moves to the folder's `.trash`.
  Every access stays inside the folder, symlinks included.

- Agent sessions get the same layout as discussions: the header keeps the
  harness, its model, the session name, its state and the panel button. The
  panel holds everything else: the view (conversation, terminal, side by
  side), harness and folder, Shell here, Interrupt and Codeman buttons, the
  subscription's quotas, then Changes (Git), Activity, Files, Subagents and
  Details as sections that open on demand, plus the session menu (rename,
  restart, remove from Codeman, close).

- New structure. The sidebar keeps five pages (Models, Agents, Machines,
  Activity, then Settings) and one list of sessions: discussions with a
  model and agent sessions run by Codeman, newest first, with a filter menu
  (all, discussions, agents). "New session" lets you pick a discussion or an
  agent.
- Folders replace projects: create, rename or delete a folder, and file any
  session in it (from its menu or by dragging), agent sessions included.
  A folder only groups sessions: its old project instructions, files, skills,
  Brain memory and shared preferences are no longer sent to models.
- Agents is now a management page (overview, scheduled tasks, Codeman
  settings). Sessions open from the sidebar list; the mosaic opens from the
  button next to the filter or with Ctrl+Shift+G.
- Removed from navigation: Brain, Tasks, Environment and the project page.

- Activity → Quotas: the history chart is replaced by one card per limit
  showing the current window (used so far, steady pace, projection at the
  recent pace, with a plain verdict such as "used up around 21:10" or "≈ 62%
  at reset") and a per-day use chart for weekly limits. Reset times are
  rounded to the minute so identical readings no longer pile up.
- The quota gauge in the Agents bar shows every subscription (Antigravity
  included), from the same data as the Quotas page.
- Agents: no separator under the module bar; its tabs are 42 px high like
  the other pages, so the underline sits at the same distance from the text.
- Phones: the menu button is back on the left; the menu slides in from the
  left and pushes the page aside, with 44 px rows and 15 px text.
- Quotas: when Loom runs as a service, whose PATH often lacks `~/.local/bin`,
  it now still finds the Claude Code, Codex and Antigravity CLIs in the usual
  install folders (as for the CLIs Loom launches elsewhere), so their
  subscriptions show up.
- Activity → Quotas covers every subscription harness: Claude Code (its own
  usage cache, refreshed with the local `/usage` command), Codex (its app
  server), Antigravity (`agy -p /quota` and `/credits`, grouped by model
  family) and Copilot (through Codeman). It works without Codeman; Codeman
  fills in accounts whose CLI runs on its machine.
- A new Resets section lists, per harness, how many resets are on offer, their
  kind and expiry. A Codex reset can be used from Loom after confirmation;
  Claude Code's opens its `/limit-reset` menu in a Claude session;
  Antigravity shows its AI credits. The history chart shows one subscription
  at a time.
- Discussions: switching or deleting a discussion no longer moves it to the
  top of Recents; the list follows the last message, and new discussions
  appear at the top.
- Agents: CLIs without a readable transcript (OpenCode, Pi…) open in their
  terminal only, without a useless Conversation view.
- Activity → Quotas: the history chart fills its card, breaks the line on
  gaps and has readable axes; each card shows the subscription resets on
  offer (Codex: number, kind and expiry from its app server; Claude: the
  availability Claude Code last saw).
- Phones: the menu button sits on the right and opens a full-screen menu with
  large rows; page tabs become a dropdown; settings groups fold (folded by
  default on phones, choice remembered); the Agents bar drops its duplicate
  new-session button and status dot, and an open session shows a single
  header.
- Page tabs (Models, Machines, Brain, Activity, Agents) are now underlined
  tabs: larger text (14.5 px, 15 px and 44 px high on phones), a sliding bar
  under the current tab, no more small segmented control; they scroll
  sideways on phones instead of wrapping.
- Linked engine: when the node's API key was rotated or recreated on the node,
  chat turns failed with 401 until the node was linked again. Loom now reads
  the current key with the machine credential and retries once; 401/403 no
  longer trigger a pointless compaction or tool-less retry.
- Activity → Quotas: "Use a reset" opens the CLI's own reset menu (Claude Code
  `/limit-reset`, Codex `/usage`) in an existing session, in terminal view;
  the reset is chosen and confirmed in the CLI, never used by Loom on its own.
- Require Go 1.26.11, which fixes the reachable `net/http` vulnerability GO-2026-6859.
- Security: the local chat tool loop runs only the tools offered to the
  discussion (a model could name `bash` with the agent mode off); hidden MCP
  tools and disabled servers can no longer be called by name; web tools only
  reach public addresses (no loopback, LAN, link-local or CGNAT, checked at
  connect time so redirects and DNS rebinding are covered).
- Agents: Claude sessions resume on their own when a subscription limit resets,
  through Codeman's auto-resume. A switch per session (Info) and a default for
  new sessions (Settings); paused sessions show as "Paused (limit)" with their
  resume time, and Activity → Quotas lists them and says when a used-up window
  is available again.
- Removed 133 unreachable Go functions left by the retired harness integration
  and 282 unused CSS rules. See the
  [November 2026 audit](docs/audits/2026-11-product-audit.md).

- Require Go 1.26.10, which fixes the reachable `crypto/x509` vulnerability GO-2026-6809.
- Add the Agents module: a Loom interface for an independent Codeman server
  (sessions for Claude Code, Codex, OpenCode, Antigravity, Pi and every CLI in
  Codeman's registry, conversation and native terminal side by side, mosaic,
  approvals, history and resume, Git/files/subagents inspector, scheduled jobs,
  control center). A server-side gateway relays `/api/v1`, SSE and the terminal
  WebSocket with a sealed password; launches follow the new `codeman.session`
  policy subject. Settings → Agents finds a local Codeman (port, systemd or
  launchd service, `.env`) and connects in one click, or takes a remote
  address; every connection is tested before it is saved. See
  [Agents docs](docs/agents/architecture.md).
- Agents: Codeman sessions live in Loom's sidebar next to projects and
  discussions; the page shows one session or a tmux-like grid of 2 to 6 panes
  (draggable dividers, focus, zoom, drag-and-drop, Alt+Shift+arrows,
  Alt+Shift+Z, Ctrl+Shift+G). A Settings tab edits Codeman's own settings
  (default CLI and folder, Claude and Codex launch options, tracking, tmux
  history, CLI management). Activity → Quotas shows the Claude 5-hour and
  weekly limits and Codex's, with pace, reset times, a 14-day history sampled
  by Loom every five minutes, and Codeman's tokens per day.
- Agents terminal: loads tmux's rendered history like Codeman (it used to
  show only the visible frame); the wheel scrolls a full-screen CLI's own
  history (SGR wheel reports for Claude Code, PageUp/PageDown for others,
  Shift+wheel for local scrollback); Ctrl+V no longer reaches the CLI as ^V
  (Claude Code answered "No image found in clipboard"); the last columns no
  longer slide under the scrollbar; the terminal you click reclaims the pane
  size. Quick Shell and agent buttons in the Agents bar.
- Require golang.org/x/net 0.62.0, which fixes the reachable HTML parser vulnerabilities GO-2026-6866 and GO-2026-6860.
- Agents terminal on iPhone (audit with Codex, compared with Codeman): the
  terminal adopts only the pane's columns and keeps its own rows (adopting
  the desktop's rows pushed the CLI's input line out of view); the first
  capture is written at the pane's real width; screen reloads are
  serialized and live output received meanwhile is replayed instead of
  wiped; xterm waits for its stylesheet before measuring. On touch devices
  xterm's hidden input is pinned and 16 px (iOS zoomed the page and scrolled
  to follow it), touch-action is none so the script alone owns gestures
  (iOS started its own scroll and ignored the late preventDefault),
  horizontal pans and full-screen/mouse-tracking apps are handled, text
  selection on long press is off, and a cancelled touch no longer glides.
- Engine card: a model an application loaded through /v1 is named
  "API · <model>" (its router section ID was shown before). Agents terminal:
  no misleading local scrollbar when the CLI draws full-screen (it keeps its
  own history). The sidebar footer loses its initial avatar.
- Engine node: an inference request to /v1 starts the stopped llama.cpp
  engine and waits for it (up to 90 s) instead of answering 502; a failed
  start is reported and not retried for 30 s.
- Router mode: when an application loads another model through /v1 than the
  saved one, engine health and status report the model actually loaded
  instead of showing the saved one as loading forever.
- Agents bar: the layout and quota buttons sit before the Shell and agent
  buttons.
- Agents terminal on phones, now like Codeman: you type in the terminal
  itself (iOS autocorrect off on its input), and a key bar (one-shot Ctrl,
  Esc, Tab, arrows, hide keyboard) shows above the keyboard only while it is
  open on that terminal; the terminal no longer grabs focus (and the
  keyboard) when it opens. Touch scrolling is actually attached now (a
  rewrite had dropped its listeners) and takes precedence over xterm's own.
- Phones and tablets: the app follows the visible area (visualViewport), so
  the keyboard and the browser's bottom bar no longer cover the composer or
  the terminal. Agents terminal on phones: a typing bar (text field and Esc,
  Tab, arrows, Ctrl+C) replaces typing into xterm, whose iOS input overlaid
  the text; tapping the terminal no longer opens the keyboard; the bottom of
  a taller pane stays visible. Terminal scrolling is handled by Loom like in
  Codeman (xterm's own wheel could stop answering after a screen reload),
  batched towards the CLI and with momentum on touch. A gauge in the Agents
  bar previews subscription quotas.
- Settings → API: one page to use Loom's models from another application
  (Tradoc, Open WebUI, Continue…): the base URL to copy (the linked machine's
  when the engine runs elsewhere), network access, a short "what to enter"
  recipe with an example request, named API keys and the exact model names.
  New `GET /api/engine/openai` (forwarded to a linked engine) describes the
  address, key requirement and `/v1/models` names, never a secret.
- Agents terminal on phones: while a desktop uses the session, Codeman keeps
  the desktop's size and Loom showed it cut off at 13 px, re-fitting on every
  tap. Like Codeman, the phone now uses a 10 px font and scrolls the terminal
  sideways; the terminal only takes the size Codeman confirms (no local
  refit before the answer); a vertical swipe scrolls a full-screen CLI as the
  wheel does; no "Fit" pill on phones.
- Agents: drop the letter-spacing xterm's DOM renderer adds (+0.156 px per
  column measured), which pushed the last characters of a full line past the
  panel; text now ends exactly on the cell grid. Lighter Agents bar: one
  layout button with a shape picker (and the grid inspector), an icon for a
  quick shell, the agent split button, a status dot linking to settings; the
  quota chip, version pill and duplicate link are gone (quotas live in
  Activity). On phones a single + opens the launch menu.
- Agents terminal: wait for its monospace font before measuring cells, and
  re-measure when the font arrives later. Measured on the fallback font,
  xterm counted too many columns and lines ran past the panel (reproduced
  with a delayed font: text to 1774 px in a 1491 px panel; fits after).
- Agents fixes: a desktop window narrower than 1100 px announced itself as a
  tablet, so Codeman refused its size and the terminal overflowed; Loom now
  uses Codeman's own thresholds and the terminal in use reasserts its size on
  click, typing, wheel or return to the tab, with a "Fit" pill when another
  screen set a wider pane. The quick agent button is one split pill whose menu
  closes on a second click; clicking the empty session header no longer
  renames the session.
- Fix attachments through Loom: Codeman's upload route requires its CSRF
  header from non-browser clients, which the gateway now sends. Pasting an
  image or dropping a file works in the composer (thumbnails) and in the
  terminal (the path is typed, as in Codeman).

- Cancel and settle pending policy-consent workers before shutdown returns, preventing audit writes after teardown; preserve one-shot consent and reject new requests after shutdown.
- Refresh compatible MCP SDK and readability libraries without changing the Go runtime baseline.

- Retire coding harness integrations, native protocols/installers/accounts,
  quotas, remote agent imports and related interface screens.
- Keep Local/Cloud discussions, engines/nodes, Brain, skills/MCP, terminals,
  machines, voice and generic policy controls. Preserve historical transcripts
  and events; require Local/Cloud selection to continue retired discussions.
- Keep MCP clients independent: manual gateway configuration, dedicated token
  rotation, hashed token persistence and no native configuration writes.
- Isolate cached configuration by database path, including databases with
  matching file timestamps and sizes. Scope engine links and model observations
  to the active data root; register runtimes without reading engine state.
- Remove retired agent linking calls from Brain memory; retain explicit
  archive consolidation choices and align Local/Cloud, skills and machine copy.
- See [migration notes](docs/harness-retirement.md) before upgrading.


Notable changes to Loom are documented here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and releases use [Semantic Versioning](https://semver.org/).

## Earlier development notes

These notes record work before harness retirement. Native integration entries
are superseded by the current Unreleased scope and are retained as history.

- Native Codex/Pi, OpenCode and Antigravity share one answer accumulator with
  protocol-specific replacement semantics and stable unfinished-item closing;
  all 43 native fixtures retain byte-identical canonical output. Builtin ACP,
  inspection and SSH/Node recipes now share one harness identity/launcher
  catalog, with a complete family/transport matrix and unchanged defaults.
- Phone layouts share wrapping headers, controls, dialogs and navigation at
  390px and 320px. Agent identity/refresh stays above its state, full-width
  description and actions; agent installations on both Agents and Machines,
  local model metrics and Environment tables use labeled stacked rows.
  The Agents route module is split by responsibility. Free route checks now
  measure overflow, squeezed text and header overlaps, with populated fixtures
  and a baseline screenshot mode. Browser acceptance is pending in the socket-
  restricted implementation environment; see [mobile layout audit](docs/mobile-layout-audit.md).

- UI retains valid shared data when APIs fail or return malformed collections,
  reports unavailable catalogs, and keeps Cloud/agent discussions usable when
  the engine is unreachable. Picker builds lists when opened. Mobile resume
  refreshes observations and reconnects task, terminal and voice transports.
  Route checks now cover degraded responses, recovery and WebKit on iPhone
  viewports; see [UI data boundaries](docs/ui-data-boundaries.md).
- Harness recovery now restores only explicitly successful capability checks;
  models-only and empty probes cannot restore degraded approvals. Conflicting
  checks retain the failure.
- Agent compatibility constructors share canonical construction while keeping
  legacy version lists and warnings. The Agents page shows per-capability
  discovery, protocol verification and observed normal-session success, with
  separate health and bounded private aggregate evidence, without transcripts.
- Enabled harness automation now performs read-only version checks. Updates
  remain explicit; post-update free probes skip model-sink synchronization and
  provider-key projection and never generate a reply.
- Add a free offline Brain retrieval benchmark using the real context assembler
  and fake adapter capture, JSON evidence/token/latency reports, synthetic CI
  baseline gates, and explicit pinned LongMemEval cache fetch/import tools.
  Brain runtime behavior is unchanged; natural subset selection awaits download
  and review. See `docs/brain-retrieval-benchmark.md`.

- Engine updates repair missing/CPU-only llama.cpp binaries and mismatched CMake
  caches even at the current commit, locally and through linked Loom nodes.
  Source installs/custom builds verify acceleration; official same-version
  releases reinstall unhealthy binaries. Engine shows observed devices and a
  Rebuild action; vLLM updates/checks report broken GPU environments.
- Node release installer regression now waits for a captured restart operation
  to finish, removing its delayed-restart/partially-written-version-file race.

- Loom models for DeepSeek Harness (a Loom-owned `--patch` layer, user layers'
  providers carried over, keys only at launch) and Hermes (loom-* providers
  merged into config.yaml with comments preserved; Loom's choices added to its
  model list since its ACP adapter lists only the default provider).
- llama.cpp CUDA builds pick a host compiler nvcc accepts (newer distribution
  GCC rejected by the CUDA toolkit).

- Cloud discussions can use the MCP servers declared in Brain (composer Tools ›
  MCP tools, per discussion), alongside web search, through the same tool loop.
- Composer parity: cloud and agent discussions accept attached files (cloud:
  text files inlined in <loom-file> blocks within a 112 KiB message; agents:
  read from Loom's upload folder on this machine) and cloud discussions get
  the web-search switch in "Tools" (per discussion, Internet setting remains
  the master switch). The side panel only points to it.
- OpenCode receives Loom's local models and cloud providers when "Loom models"
  is enabled for it (its shared server previously started without them); the
  server restarts on a configuration change once no OpenCode turn is running.
- llama.cpp updates can no longer silently produce a CPU-only engine (see #98).
- UI: short development versions with full ones in tooltips, compact node
  update controls, robust machine card meters, bell icon for notifications,
  no shortcut hint on "New conversation", API keys section spacing, agent
  pages reload after changes made elsewhere, and installing an agent turns on
  Manage and Use.

- Jarvis model resolution is strict again (discussion model, else configured
  fallback for agent/no discussion) with coded, localized errors instead of
  "discussion model is no longer available"; no cascade to other models.
- Jarvis voice turns can search the web when the discussion has web search on
  (Loom-held local/cloud chats only), with a "Searching…" state.
- Pi receives Loom's cloud models again: the model projection is synced before
  Pi is probed or started (a probe could cache a stale, local-only catalog), and
  hidden cloud models are no longer projected.
- Default model or agent for new discussions (Settings › General, and
  `GET/POST /api/chat/settings`). A project's default wins; existing discussions
  never change model.

- Jarvis 6.3 backend profile: saved name, language, bounded personality, spoken
  length with 160/400/900-token caps, French formality, context selection and
  request-scoped TTS model/speaker/speed overrides. Legacy model/fallback saves
  preserve profile fields. Idle voice config changes restart resident workers;
  regression tests verify thread counts in startup/native STT and TTS configs.
  Callback PCM is flushed in bounded chunks; documented native sentence-batch
  latency and verified first-audio benchmark timing remain honest about the
  single-sentence synthesis limit. Profile JSON and the separately built UI's
  speech contract are in [voice](docs/voice.md).

- Jarvis 6.2 backend: bounded, authenticated in-memory voice conversations,
  local/cloud model selection with harness fallback, read-only Brain/discussion
  context, cancellable SSE answers and provider policy refusal. Optional closing
  injection persists ordinary voice messages and publishes them without starting
  a model/agent turn. Additional HTTPS serves the same authenticated handlers,
  with sealed ECDSA self-signed certificates, explicit regeneration or existing
  PEM files, live listener configuration and Doctor `security.https`. Browser
  voice UI and real mobile/certificate/speech acceptance remain separate. Exact
  JSON/SSE contracts are in [voice](docs/voice.md).

- Jarvis 6.1 voice backend: pinned sherpa-onnx 1.13.8 engine installation,
  curated local speech packs and model library, verified staged downloads with
  cancellation/rollback, supervised resident STT/TTS workers, idle unload,
  independent paired-node voice routing, Startup and Doctor observations,
  `voice.install` policy, WAV tests/benchmark and authenticated PCM/TTS WebSocket
  with barge-in. Python 3 standard-library ctypes loads the installed shared
  engine without exposing sherpa listener ports. Missing catalog hashes block
  installation; real speech/GPU/platform acceptance and the Voice UI remain
  separate. Contracts are in [voice](docs/voice.md).
- Agent updates follow the resolved installation channel: npm with its existing
  prefix, native self-updaters or Homebrew. Unknown channels refuse updates.
  Local and paired Node native updates verify versions and restore the selected
  executable/launcher on failure. Machine rows show the channel and offer
  **Repair** for known installations whose launcher is missing, including Codex
  standalone installs and user npm prefixes outside Loom's PATH.

- Agent npm installs/updates preserve the existing executable's prefix, verify
  a staged replacement and roll back failed promotion/version checks while
  retaining npm output. Successful updates refresh protocol, compatibility and
  feature probes. Paired Node machines support checks, installs and updates
  through their harness module with controller policy enforcement; existing SSH
  machines remain supported. Antigravity uses `agy update` with a **Check and
  update** action and before/after version reporting. Machine rows show unknown
  versions without claiming **up to date**, and expose per-machine install/update
  actions and logs.

- Phase 4b backend: central allow/confirm/deny capability policy with one-time
  legacy-setting migration, canonical Tasks/phone confirmations, bounded audit
  without private inputs and policy rule/evaluation APIs. Optional provider caps
  use observed monthly usage; unknown usage stays unknown. Read-only Loom Doctor
  checks and an opt-in redacted diagnostic ZIP support maintenance. Feature-level
  failures project degraded reasons into agent/machine/engine contracts, block
  affected execution and recover on successful probes; transition notification
  rules default off. Backend contracts are in [policy](docs/policy.md) and
  [Doctor](docs/doctor.md); UI and real-platform acceptance remain separate.

- Machines now has one **Add a machine** stepper: install Loom Node, choose its
  discovered/addressed listener and enter the pairing code, then see its modules.
  SSH is retired from adding machines; existing SSH machines stay editable and
  can migrate automatically or pair manually while retaining their identity,
  folders, agent choices and terminal history. Migration saves transport,
  protected credentials and harness launchers atomically and reports progress/errors.
- The Linux Node installer supports `--listen lan|ADDR:PORT|local`, asks about
  LAN reachability on a TTY, and prints its address, fresh ten-minute pairing
  code and expiry after startup (or its existing paired Loom). Automatic LAN
  selection uses private addresses only; non-TTY installs retain loopback by
  default. `loom node listen lan|ADDR:PORT|local` persists changes and restarts
  the user service. Checksums, user-only installation and rollback remain.
- Paired machine cards show node updates on the main Loom's release channel;
  **Update node** and its version appear in the machine page header. Updates
  verify and replace the release installer's user-owned binary and restart the
  node user service. `loom node update` also restarts that service.

- Agent controls now follow one transport capability contract exposed in runtime
  descriptors and probes. Hide ignored native modes/permissions, unsupported
  filesystem options, native-history imports and per-session MCP bindings.
  Antigravity defaults to accept-edits; default/Cautious is no longer offered.
  OpenCode Loom sources explicitly switch from native HTTP to ACP.
- Replace curated DeepSeek TUI with official DeepSeek Harness developer preview,
  pinned to @deepseek-ai/dsh@0.2.0-rc.2, preferring installed dsh. Map its native
  resume and model options without inventing forms, modes or transcript replay.
- Remove Gemini CLI from catalogue and resource offers. Verified Antigravity
  global rules, MCP and skills paths replace those integrations. Brain/MCP/Skills
  lists show usable local agents without remote duplicates; agent descriptions
  are translated and cards display their actual transport.
- Phase 4a backend: live Tasks snapshots/SSE and bounded domain events derive
  from discussion sessions. Harness turns and pending ACP approvals continue
  with every browser closed. Opt-in ntfy, signed webhooks and payload-free Web
  Push support quiet hours, burst coalescing and completed-turn notifications.
  Signed, expiring, single-use ntfy actions answer only their bound request.
  Web Push requires secure context; VAPID keys use the existing sealed secret
  store and standard-library ES256. See [notifications](docs/notifications.md)
  for setup, security, backend UI contracts and real-platform acceptance limits.

- The agents watch detects changes in raw no-account capability announcements
  for Codex, OpenCode, Pi and Claude ACP, including agents without schemas.
  Missing snapshots become reviewable baselines; `--update-capabilities` refreshes
  them locally. Capability diffs open attention issues and accompany version PRs.
  Bounded release notes surface agent-only UI features; unavailable notes never
  fail checks. No sign-in, paid turns or new dependencies.

- Accept Codex CLI 0.162.0 alongside 0.159.2 with a refreshed app-server schema,
  regenerated projections and metadata/partial-answer/open-error fixtures.
  Accept OpenCode 1.18.35 and Pi 1.1.0 while retaining older versions; Pi handles
  native aborted settlement and extension-handled prompt acknowledgements.
  The refreshed ACP registry matches the existing embedded snapshot.
- The agents watch publishes passing versions even when other agents or the
  registry need attention, attempts all review writes before failing, and
  dispatches CI on bot review branches. Maintainers verify current-head CI
  before merging; manual dispatch is available as a fallback.

- Agents v2 step 3: Antigravity prefers installed `agy` stream JSON with native
  conversation resume, effort/mode/sandbox configuration, canonical tool/file
  targets, deduplicated step usage, verbatim failures and raw unknown events.
  Loom's ACP bridge remains fallback when native stream support is missing.
  Compatibility records cover CLI 1.3.1 and warn on drift. Headless permissions
  and questions have no reply channel; denials never auto-retry with broader
  permissions on the preferred adapter. Backend only; no paid turns or new Go
  dependencies. See `docs/agents-compat.md` for fixtures and capability gaps.

- Agents v2 step 4 (backend): official ACP catalogue with an embedded offline
  snapshot, daily background ETag refresh and `/api/agents/catalog` add/remove
  endpoints; pinned npx/uvx launches and PATH-only binary registration. Reserved
  native agents and Gemini cannot create duplicate catalogue runtimes.
- Curated DeepSeek TUI joins Hermes and OpenClaw on the shared ACP path, with
  explicit unverified compatibility warnings and synthetic turn/permission/form
  fixtures. Accepted agent versions now come from one embedded JSON file.
- Weekly/manual agents watch and `make agents-watch` check native schemas,
  no-account handshakes/model lists and fixtures, refresh the ACP snapshot, and
  publish reviewed version PRs or attention issues without provider secrets.

- Agents v2 step 2: Claude ACP 0.88.0 questions, multi-select/Other/Skip,
  form/URL elicitation, explicit plan approvals, terminal metadata and verbatim
  failures. OpenCode prefers one authenticated loopback HTTP/SSE server with
  native session/model discovery and request replies, retaining ACP fallback.
  ACP compatibility
  records include package pins, handshake versions and drift warnings. Backend
  only, no new Go dependencies or paid turns; versioned schema and fixtures are
  documented in `docs/agents-compat.md`.


### Added

- Agents v2 backend: canonical runtime events with bounded provider payloads,
  durable approval/question/form/URL requests and a shared resolution endpoint
  at `POST /api/workspace/sessions/{id}/requests/{request_id}`. Unknown agent
  notifications retain generic rows and unknown requests receive visible
  protocol rejections. Local Codex prefers installed app-server; Pi prefers
  native RPC, with automatic ACP fallback when the native protocol is absent.
  Native IDs, model catalogs, reported failures and compatibility records are
  retained; versioned Codex schemas and synthetic stdio fixture replays cover
  the tested contracts. New question/form UI and native Loom MCP provisioning
  remain separate; see `docs/agents-compat.md`.

- Native Markdown memory in the primary second brain (`Memory/` and stable
  project folders), bounded `MEMORY.md` indexes, HTTP/MCP file operations,
  verbatim `Discussions/` transcripts and single-call background consolidation
  after a five-minute pause or navigation. Frozen context uses indexes, user
  profiles and first-message BM25 topics; the encrypted fallback remains.
  Idempotent migration retains originals and writes an audit report. Removed
  trigger-phrase collection, class-based context, handoff memory, continuity
  summaries, core-file mirrors and their obsolete endpoints. Backend only;
  UI and agent wiring are separate.

- Opt-in local agent links to primary-brain Markdown memory through
  `GET/POST /api/brain/agents`: Claude Code native auto-memory settings and
  marked global instructions for Codex, OpenCode, Gemini CLI and documented Pi
  installations. Owned entries have one-time backups, clean removal, project
  memory mappings and automatic re-pointing; remote/paired agents remain
  unsupported. Backend only.

- Paired-machine terminals through the independent node `terminal` module,
  enabled by default (`loom node init --no-terminal` disables it). Machine-token
  WebSockets start a real PTY without SSH, with input, resize, exit codes,
  eight-terminal limits and owned process-group cleanup. The main reuses its
  terminal registry, request IDs, browser tickets and output replay; machine
  responses expose terminal capabilities. Backend only; no new dependencies.

- Backend machine metrics for this machine, paired nodes and Linux SSH machines:
  CPU, RAM, per-GPU utilization/VRAM, home filesystem disk usage, uptime and load.
  Read-only local/node samples are cached for two seconds; SSH samples/failures
  for ten seconds, with bounded concurrent aggregate collection. The independent
  node `observe` module is enabled by default (`loom node init --no-observe`
  disables it). Non-Linux local samples are partial; non-Linux SSH is unsupported.
  No new dependencies or UI changes.

- Optional node harness module (on by default; `loom node init --no-harness`
  disables it), with authenticated inventory, binary ACP WebSocket transport,
  directory browsing and workspace creation. Paired machines can run the same
  harness launchers as SSH machines through the hidden `node-bridge` command,
  retaining per-machine management/enabling and discussion consent. Agent
  processes have an eight-process limit and owned-group cleanup. Backend only.

- Engine service admission with FIFO model swaps that drain existing streams,
  resident-model batches, background priorities/grace, configurable idle VRAM
  unload and cross-process native generation protection. Native chat and Bench
  reload on demand; Bench model sweeps use the inference front's drain policy.
- Named, hashed inference API keys with model restrictions, concurrency/rate
  limits, persistent reported-token usage, rotation and legacy `default` key
  compatibility. Authenticated, node-aware `/api/engine/service` and
  `/api/engine/keys` control endpoints expose policy, live activity and keys.

- Engine-node pairing by a single-use, ten-minute Crockford code (`loom node
  pair`, first-start log, `POST /api/node/pair`, `POST /api/machines/pair`), with
  hashed storage, attempt/IP limits and explicit re-pairing. Reuses protected
  machine maintenance credentials without switching the active engine.
- Versioned node handshake (`handshake:1`, advertised `modules`) and read-only
  IPv4 LAN discovery (`GET /api/machines/discover`, UDP 2512), excluding linked
  nodes. Backend only; legacy address/token linking remains available.

- Always-on, zero-model-cost discussion handoffs at workspace and native turn
  ends, asynchronous coalescing, incremental encrypted records, in-place Brain
  working items and three-discussion project state. Project state is pinned on
  the first turn; own handoffs are included from 20 turns. Existing continuity
  settings control optional model refinement. Read handoffs through
  `GET /api/brain/continuity/handoff?discussion_id=` and the read-only Brain MCP
  tool `get_handoff` (discussion or project).

- Context-limit state and warnings for every workspace discussion; compaction
  with the discussion's selected Local/Cloud model or an advertised ACP
  `/compact` command, automatic Loom compaction at 75% when enabled, preserved
  display journals and compaction provenance.
- Continue-discussion API for the same project or a newly created project,
  with deterministic Brain handoffs, compaction recaps and bounded predecessor
  and project-state pinning.

- Brain › Memory › You: a global user profile always included first in context (core memory), editable and updatable by agents.
- MCP tab: "Take from your agents" replaces linked MCP files; the gateway's own `loom` entry is never offered.
- Brain page: Skills tab shows where the library lives (a primary-brain folder or Loom) and moves it; MCP tab leads with the agent gateway, servers and brain imports; Memory tab gains the automatic continuity card.
- Skills home in the primary second brain: backend detection and switching,
  non-overwriting migration with retained backups, safe harness link re-sync,
  note-index exclusion, and read-only Brain MCP skill discovery/read tools.
- One `/mcp/loom` Streamable HTTP gateway for Brain/memory and enabled MCP
  upstreams, preserving raw results and per-tool masks, with read-only upstream
  status, a dedicated hashed/rotatable token and explicit single-entry
  registration for Claude Code, Codex, OpenCode and Gemini CLI. Registered ACP
  harnesses avoid duplicating globally inherited MCP servers. The primary Brain
  carries secret-free `.loom/mcp.json` definitions for explicit disabled import.
- Automatic Brain continuity: idle discussion summaries and project/discussion
  working state, consent-aware local or connected-provider chat, run-now/settings/
  status APIs, reviewed fact candidates, and deterministic budgeted state pinning.
- Brain v2 cheap consolidation: background FR/EN heuristics propose reviewed
  memory candidates without model calls, with dedupe, pending caps and an
  automatic-collection toggle; opt-in discussion consolidation reuses
  distillation and writes candidates into the existing memory store.
- Context panel › In context: every part Loom adds to a discussion (memory
  items, Brain passages, project, primary brain, skills, instructions) with its
  class, why it is there and its token cost, plus the memory budget used.
- Brain v2 context engine: deterministic scoped memory packs with class and
  total token budgets, supersession/dedupe, ordered context explanations and
  budget summaries; memory usage updates only on sends.
- Brain › Memory: the items Loom and agents remember, grouped by class
  (reflexes, work in progress, procedures, facts and preferences, episodes),
  with scope, provenance and age; filter by class or status, search, add,
  edit (optionally keeping the previous version) and forget.
- Brain v2 memory items: scoped knowledge with provenance and retained history,
  Markdown/YAML files in the primary vault (encrypted fallback), HTTP/MCP
  operations, and a one-time import of accepted/legacy distilled items.
- Secondary brains: a second brain can be Primary (Loom's working memory and
  the only one written to), Context (passages added automatically) or
  Secondary (never added on its own; the agent is told it exists and searches
  it only when a request needs it). Secondary brains are read-only by default,
  with "ask before changing" or writable as options.
- OpenClaw in the agent catalog (ACP bridge `openclaw acp`, which needs its
  Gateway; official npm install and `openclaw update`; detected on connected
  machines too).
- Agent page: import discussions from any machine where the agent is managed
  (a session from another machine is continued here by the agent you use);
  machines where it is not installed get an Install button; Loom's machine
  shows every catalog agent as managed, installed or not; models are limited
  to 8 with "Show all".
- Agents: each agent on each machine (Loom's own included) has two separate
  choices, **Manage** (Loom follows it: account, versions, updates, history
  import) and **Use in Loom** (it can run discussions). On other machines both
  start off. Machines › a machine lists its detected agents with these two
  switches; the Agents page groups "Used in Loom" and "Managed" agents with a
  chip per machine, and **Add an agent** proposes agents detected on your
  machines, installs one here, or adds an ACP command.
- Agent page rebuilt: header with state, version, account and the one useful
  action; "On your machines" table (version and update, manage, use);
  Discussions with "In Loom" and "To import" tabs (sessions Loom itself opened
  in the agent are no longer offered for import); models as compact cards with
  their reasoning levels; one Settings card; technical details folded.
- Activity: subscription cards keep their own height and no longer repeat the
  agent's name in each quota; Bench lists only testable models and shows each
  adapter without a model-only mode once, with its reason.
- Edit the last message: a pencil on your last message lets you change it and
  resend; the previous exchange is removed and the agent restarts from the
  remaining history.

### Fixed

- ACP sessions restarted when Loom context changed between turns. Discussions
  now retain a frozen system snapshot; mutable memory and handoffs preserve
  native session continuity and cloud prompt-prefix caching. Local/Cloud query
  retrieval stays in outgoing-only user context, inspectors distinguish frozen
  items, and `POST /api/runtime/sessions/refresh-context` explicitly refreshes
  the next turn.

- Command output is shown again for Codex (output sent in `_meta` terminal
  chunks) and Antigravity (`tool_info.output`) instead of "No output".
- Antigravity in Cautious mode: refused commands now become a Loom approval
  request; once allowed, Antigravity resumes with exactly those actions.
- Large discussions open fast: sessions are sent without turn events, replayed
  events are sent once with long tool texts trimmed (full output on demand).
  An imported 100 MB Codex thread went from 58 MB to 4.6 MB on opening.
- Navigation labels follow the interface language; import page note spacing.
- Pi with DeepSeek through Loom: turning reasoning off now really disables
  DeepSeek's thinking (its models are declared with DeepSeek's thinking switch).
- Engine page: the running state, API and slots use the same rows as the rest
  of the page instead of a separate status card.
- Machines: one card per machine with its agents (used and managed), engine
  and open terminals. Terminals: the open list has the same frame and header
  as the terminal, and application previews moved below. Bench: one column
  (test, models in a grid, results). Workspace form and the project settings
  button in the sidebar are cleaned up.
- Every session panel menu (folder, mode, file protection, options) stays
  inside the panel.
- Session panel menus stay inside the panel (custom list instead of native
  selects), model names are cleaned and grouped ("deepseek · via Loom"), and
  Pi no longer shows its thinking level twice.
- Session panel: changing an agent's model no longer closes its session; when
  the agent offers that model, it switches in place and keeps its context,
  modes and options. Agents that fold the reasoning level into the model name
  (Antigravity) show one model choice and a separate reasoning level. The
  model choice is always shown (from Loom's catalog before the agent session
  exists), sections follow one order, and menus no longer overflow the panel.
- One engine page: **Models › Engine** shows what runs (state, start/stop,
  slots, OpenAI-compatible API, recent requests) then where and with what
  (location, llama.cpp, vLLM, installation). Local keeps Library and Hub;
  `#/local/engine` redirects.
- Faster interface: discussion lists (polled every 30 s by the sidebar and
  `/api/workspace`) carry turn metadata only (14 MB → 15 KB with one large
  imported thread), and opening a discussion no longer refreshes the sidebar
  once per replayed turn.
- Pi: its startup notice and provider retry messages are no longer shown as
  the answer; a failed turn now shows the model's real error (read from Pi's
  own session journal, since pi-acp does not forward it), e.g. "engine
  unavailable". Loom refreshes Pi's provider file before starting Pi, so cloud
  providers added since are listed.

### Changed

- Automatic continuity is off by default and frugal: it uses only an already-loaded local model (never loads one) and waits for two new user messages or 1,500 characters.
- Development builds are published only after CI passed on main.

- Navigation grouped by domain: **Models** (Local, Cloud), **Agents**,
  **Machines** (Machines, Terminals, Environment), **Brain** and **Activity**
  (Usage, Bench), with tabs inside each group. Machines is now a page of its
  own instead of a Settings section; old `#/settings/machines` links redirect.
- Agents page: each agent card shows where it is installed (this machine and
  every connected machine, with the version read there); an agent driven on
  another machine joins its family's card. Capability lists moved out of the
  overview, and the state reads "Connected" / "Not connected".
- Settings only hold Loom itself (General, Internet, Security and data,
  About). The engine moved to **Models › Engine**; workspaces and startup moved
  to **Machines** tabs. Old `#/settings/engine|startup|workspaces` links
  redirect.

## [0.2.10] - 2026-10-07

### Added

- Update channels: Settings › About › Updates can follow **Development**, an
  `edge` pre-release rebuilt after every merged change, instead of waiting for
  the next stable release. Works with the Linux system updater too.

## [0.2.9] - 2026-10-07

### Fixed

- Remote machines whose shell prints a banner on every SSH connection (for
  example `fastfetch` or a message of the day in `.bashrc`) now work: importing
  their harness discussions and running their harnesses no longer fails with
  "the agent does not respond to the ACP protocol", and harness versions in
  Settings › Machines no longer show the banner text.

## [0.2.8] - 2026-10-07

### Fixed

- A tool can no longer stay "running" forever: when a turn ends, unfinished
  tools are closed as not run. Antigravity actions refused in Cautious mode
  (it cannot ask for approval headlessly) now end with an explanation instead
  of a silent, endless "in progress".
- Settings spacing: notes inside cards have consistent padding and separators,
  notes below a card align with it, and grouped sections keep the same gap.
- The llama.cpp install recommendation is translated.
- Importing a harness session that is still open in the harness's own app (for
  example a Codex desktop conversation) now says so and asks to close it there,
  instead of a vague "could not reopen" error.
- Reading native usage no longer leaves one empty Claude Code project per
  reading in `~/.claude/projects`; it runs in a single stable directory.

## [0.2.7] - 2026-10-07

### Fixed

- Sending no longer fails with "the model, thread or its context changed" when
  automatic project context moves between preparation and sending: the draft is
  always prepared with its real text and resent once after a context change.
- Long discussions stay usable: past 128 KiB or 200 messages, the oldest whole
  messages are left out of what the model receives (with a notice) instead of
  refusing every new message. Stored history is unchanged.

### Added

- Pasting more than 2,500 characters turns the text into a `pasted-text-N.txt`
  attachment that can be removed, downloaded and expanded in the thread; the
  model receives the full text. Messages may now hold up to 64 KiB.

## [0.2.6] - 2026-10-05

### Added

- Select DuckDuckGo, self-hosted SearXNG, Brave Search or Tavily in Settings →
  Internet, with an explicit search test and encrypted remembered API keys.
  Search is independent of the Go/Crawl4AI page reader.
- Opt-in web search for cloud Chat Completions models that support function calls.
  This connector permits only `web_search`, with bounded calls/results and visible
  tool events; it does not expose host files, shell or private memory.

- `make dev` rebuilds uncommitted source into a foreground instance with separate
  development data. An explicit LAN listener allows phone testing before a
  release, with the same access authentication and no saved binding changes.
- Native harness discussion transfer between detected sources and connected
  destination harnesses, including linked machines. Portable transcripts retain
  source provenance and start a fresh destination session on the next user turn;
  native credentials, permissions, tool state and files are never copied.
- Linux systemd startup settings for installed Loom UI, engine and engine-node
  services, locally or over SSH. Linked nodes expose a dedicated engine startup
  policy; vLLM requires a cached model and starts offline. User services report
  whether lingering is available for startup before login.

### Fixed

- Synchronize compiled Windows version resources with the source version and
  reject stale resources in CI and release builds. The 0.2.5 draft was not published.

- Limit the model selector to 70% of the visible viewport and at most 520px,
  with scrolling inside the list and a persistent close button.
- Keep the last Usage quotas, native activity and cloud balances visible across
  page navigation and failed refreshes, with a visible quota refresh indicator.
- Place remote discussion import under each detected harness in machine settings,
  independently of whether that source harness is linked to Loom.

- Bound complete JSON responses and authentication requests, release suspended
  requests, reconnect idle event streams and refresh workspace state on resume.
  UI cancellation now settles independently of transport abort, and store
  notifications recover from throttled animation frames.
- Executor/workspace preparation and native configuration no longer hold the
  shared discussion lock during SSH/native calls. Concurrent changes are checked
  before saving, and sends/deletion cannot race a reserved configuration.
- Remembered cloud API keys survive restarts on headless hosts using a private
  encrypted credential store when the OS keychain is unavailable. Forgetting
  reports a removal failure rather than falsely claiming success.

## [0.2.4] - 2026-10-04

### Added

- Connected second brains from local folders, Obsidian or mounted stores and
  managed HTTPS/SSH Git checkouts. One source can be the writable primary with
  bounded Markdown write/edit tools for direct models and authenticated Brain MCP.
- Link a skills directory directly from a connected second brain.
- Compatibility for existing shared preference pages and stored project
  continuity metadata across executor changes.
- Project-scoped conversation retrieval over HTTP/MCP, including semantic search
  and direct passage reads derived from current project membership.
- Review/edit/keep/reject for newly distilled memory candidates; existing memory
  remains accepted. Source freshness states, optional multilingual embeddings
  and explicit incremental semantic auto-indexing.
- Native-import project attachment, immutable runtime/machine/session provenance
  and deduplication after route changes; fresh native execution by default in UI.

### Changed

- Brain navigation now presents second brains, Skills and MCP. Loom's own
  conversation, retrieval and reviewed-memory layers remain automatic instead
  of becoming project setup fields.
- Project setup now contains title, machine, workspace and default
  executor/model. Project conversations define their memory scope automatically;
  connected second brains are inherited with a bounded default retrieval budget.
- Project retrieval uses the current draft from the first turn; native local
  context is prepared once and blocks unreadable selected preferences.

### Fixed

- Confine second-brain file creation and edits with directory-root operations,
  validate managed checkout IDs before cloning and retain checkouts on rejected
  source configuration. Capture the owning indexer for background write refreshes.
- Serialize visible status, hardware and activity observations, bound stalled
  JSON reads and avoid rerendering unchanged UI selections.
- Keep anchored menus outside transformed parents, coalesce repositioning and
  dismiss on completed clicks so touch actions can finish.
- Cancel stale parameter/capability/estimate reads and show a retry on failure.
- Prepare discussion context and remote workdirs outside the global session
  lock; recheck edits, credentials, duplicate requests and run limits before send.
- Bound project semantic retrieval with lexical fallback and remote engine
  observation reads without limiting long engine mutations.

## [0.2.3] - 2026-10-03

### Fixed

- Switch existing harness discussions to direct local execution using the active
  engine's catalog, including remote nodes and linked servers. Reject missing or
  ambiguous choices instead of silently keeping the harness route; distinguish
  runtime/provider identity and keep the execution label visible on phones.
- Keep historical cloud rows in Usage eligible for API pricing and estimates;
  do not infer a subscription from the presence of a runtime ID.
- Give the mobile navigation drawer and page headers opaque, theme-aware surfaces.
- Keep model selection and anchored menus inside the visible viewport as screen
  size, content or the mobile keyboard changes.
- Open Settings on a mobile section index, with a back link from each section;
  retain the desktop navigation and avoid mounting hidden settings forms.
- Reflow Bench and Usage results with metric labels on narrow screens, preserving
  all native usage values. Wrap page actions, account quotas and long form controls;
  keep mobile dialogs scrollable and support screen safe areas.

## [0.2.2] - 2026-10-03

### Fixed

- Keep mixed benchmark queues, saved tests and history on the control plane when
  an engine node is selected; only local rows are dispatched to that node.

- Prevent duplicate native authorization-code submission even if the CLI repeats
  its prompt, and clear queued codes when login ends or is cancelled.
- Show the control plane's own hostname/version in the sidebar, independently
  of a linked engine's status/version. A main UI update no longer looks unapplied
  merely because its engine runs an older release.
- Distinguish missing native harness CLIs from missing ACP launchers, and use
  the same user-installed executable lookup for Antigravity reads and Codex quotas.
- Reject Antigravity bridge sessions when its native model catalog is unavailable
  instead of exposing an empty, apparently connected adapter.

### Added

- Bench model catalog independent of chat visibility, native Claude-account
  model-only runs with tool/MCP/customization suppression and account preflight,
  named prompt/output-budget tests, full responses and run history. Unsupported
  native adapters remain visible and non-executable. Cancellation is scoped to
  the owned node job on updated nodes; old nodes require a manual stop.

- Browser-account buttons for ChatGPT, Claude and Google in the harness-page
  dialog. Native CLIs retain OAuth and credentials; Loom handles only expiring
  links/codes, cancellation and a terminal fallback for other onboarding.
- Engine-node maintenance access and update controls for each SSH machine,
  independent of the active inference engine; credentials stay server-side.

### Changed

- Gemini CLI is removed from built-in harness, installation and machine choices.
  Saved discussions/configuration and user-installed CLIs remain untouched.
  Gemini cloud providers/models are independent and remain available.
- Usage refreshes retained Loom metrics every four seconds and connected native
  quotas/usage/provider balances every 30 seconds while visible, including
  immediate refresh on resume. Duplicate reads are bounded; failures keep stale
  observations and unsupported metrics stay unknown.
- Native quota I/O no longer holds the global cache mutex. Missing CLIs use the
  installation state without a redundant alarming probe banner.

## [0.2.1] - 2026-10-03

### Control plane audit

- Restrict anonymous control access to loopback Host and peer; close DNS-rebinding
  and credential-removal exposure paths. Require POST for remaining legacy
  actions, preserve dual read/write endpoints and reject malformed/oversized JSON.
- Revoke pending terminal tickets and established terminal/SSE/preview WebSocket
  access with its owner session or credential; bound tickets and ACP requests.
- Confine workspace downloads with one `os.Root` file handle; bound shell output
  during execution and crawler responses; refuse linked-engine redirects.
- Require patched Go 1.26.8+, update x/crypto, and add vulnerability/race/doc gates
  plus weekly dependency monitoring. Record scope and limits in
  `docs/control-plane-audit.md`.
- Reduce Brain ranking/quoted-search allocations and avoid whole-history copies
  for streamed runtime deltas while preserving ranking, privacy and persistence.

### Added

- Saved workspaces and per-machine defaults in Settings, first-run setup and harness discussions; project folder precedence and explicit save/create/default actions preserve existing files and discussions.
- Explicit harness connect/disconnect, connected-first grouping and native account login terminals. Installed CLIs alone no longer populate the selector; existing harness usage migrates without account reads.
- Native filesystem policy controls for known Codex ACP launchers, separate from Loom approval automation. Unsupported strict read confinement remains disabled; selected modes are reapplied before turns and unsupported native modes fail before prompting.
- Authenticated development previews for local/SSH HTTP apps, separate browser origins, one-time bootstrap, scoped cookies, assets/WebSocket/HMR proxy and owned stream/listener cleanup. HTTPS preview origins require explicit infrastructure configuration.
- Multiple linked Brain sources for folders, Git checkouts, Obsidian and mounted WebDAV, with source-scoped search, include/exclude rules, editing and explicit personal access. Source directories remain read-only; direct remote sync is unsupported.

### Changed

- Resources navigation is now Brain, with sources/context first and memory, skills and MCP together. Existing Resources links remain supported.
- Gemini is labelled Gemini CLI, distinct from the Antigravity executor.
- Runtime adapters use a typed synchronous event sink; the portable discussion no longer imports Antigravity's event type. Architecture docs distinguish the implemented stream from future protocol sketches.

### Fixed

- Track asynchronous skill distribution so test fixtures wait for background writes before removing their data directory. The unpublished 0.2.0 candidate exposed a cleanup race in CI and is superseded by this release.

- Repeated terminal opens are coalesced in the UI and optionally idempotent in the API; process-limit checking is serialized. Unix SSH terminals no longer start a nested login shell, preventing duplicate startup banners.
- Control-plane HTML rejects framing by developer applications. Legacy mutation routes (engine actions, vault lock, chat reset/stop and related controls) reject GET and require origin-protected POST. Preview upstreams do not receive Loom authentication, and closing a preview stops upgraded WebSocket connections too.

## [0.1.4] - 2026-10-03

### Added

- Linux `loom node init|serve|install|update|capabilities`: engine-only control API and streaming inference proxy, separate node state, machine credentials, shared native engine handlers, optional systemd user service and connection from the main Loom. No discussion, Brain, harness or interface services run in node mode.

- User-only `install.sh --node` with checksum/feature checks, separate binary, service start, retained custom home/listener, portable mode and installation rollback. Connected nodes can update their release binary from the main interface or `node update`, independently of the main Loom.
- Native node health/slots/props/metrics forwarding and local benchmarks. vLLM inference translates Loom's model alias while retaining explicit IDs and request parameters.

### Changed

- Default interface port is 2510 for foreground, desktop and installed services. Explicit ports remain supported; adjust existing URLs, tunnels, firewalls or reverse proxies when upgrading a service using the old default. Node control/inference defaults to loopback 2511.

### Fixed

- Node and privileged updater entry points skip full-app runtime registration, avoiding harness probes and main data creation before their isolated startup. The unpublished v0.1.3 candidate failed clean-environment installation validation and was superseded.

- SSH machines can be saved and edited with zero selected harnesses; detected harnesses remain optional. A machine saved without a harness list no longer crashes the edit dialog.
- Engine node controls retain the GGUF library while vLLM is selected, stop/restart the selected owned engine, and display the protected node endpoint instead of an internal port. Node path inspection never provisions full-app workspace directories. Presets/unload retain the private front binding, and remote chat uses the selected engine’s sampling configuration instead of a stale main-machine preset.

- Unix npm harness install/update falls back to an explicit user prefix when the global prefix is not writable, without sudo or changing npm configuration. User-installed binaries are preferred for inspection and execution; SSH makes the decision on the target machine.
- Engine installers reject unwritable source/environment destinations early. vLLM discovers user-installed uv/Python from service PATHs; noninteractive system build dependency installation cannot wait on a sudo password prompt.

## [0.1.2] - 2026-10-02

### Added

- Install official Loom releases from Settings → About, with confirmation, checksum verification, a retained rollback binary and verified reconnect after the interface restart. Linux system installs provision a narrowly scoped, clean-environment updater for the service user; existing installs require one-time administrator setup.

- Single-owner interface access password with browser session cookies, Settings controls for setup/change/sign-out, and masked `loom password` CLI setup/recovery. Browser passwords use salted Argon2id; persistent sessions are hashed, expire and are revoked on password changes. Existing control keys and `/v1` inference keys remain independent. Browser keys are removed from localStorage; login and browser mutations have origin protection and password attempts are rate-limited.

### Fixed

- `install.sh` can update a running Loom: the binary is replaced by rename instead of an in-place copy (which failed with "Text file busy"), and running `loom-ui` / `loom-engine` services restart on the new version.

## [0.1.1] - 2026-10-02

### Fixed

- Linux/macOS installation: `sudo loom install` and later `sudo loom …` commands created the user's data folder and `loom.db` as root, so the services (running as the user) could not use them and the web UI answered every request with 503. Data is now created for the user, and installations affected by 0.1.0 are repaired by running any `sudo loom` command (for example `sudo loom ui restart`).

## [0.1.0] - 2026-10-02

First public release.

### Added

- Shared discussions across local models, cloud providers and coding harnesses, with explicit context-sharing consent, per-response provenance, cancellation and non-destructive archive import. Local discussions retain the original Conversation pipeline, attachments, tools, reasoning, presets and compaction.
- Projects linking local or connected-machine folders, with shared instructions, selected context files, skills, MCP selections, default execution choices and opt-in Brain retrieval within a token budget. Discussion titles, project associations and additional instructions can be edited without rewriting history; a prepared-text preview includes the draft.
- Generic ACP v1 execution for Codex, Claude Code, Pi, Gemini and OpenCode, plus custom/SSH launchers including Hermes. Native tools, diffs, plans, settings, working roots, permission requests and reported usage appear in the shared journal. A deterministic development agent exercises these events without model calls.
- Antigravity through Loom's ACP bridge to its native CLI, with native models, access modes, tool observations, sessions and reported usage. Native authentication remains with the CLI; Loom supplies no provider keys or MCP servers. Codex app-server is retained for quota reads only.
- Native harness-session import and supported resumption, including **Resume in a terminal** on the harness's machine and in its working folder. Protocol-compatible Native / Loom model sources use launch configuration/environment; Pi's opt-in provider file uses environment references.
- Harness inspection and install/check/update controls for local and saved SSH machines, with bounded logs, refreshed offers/probes and opt-in idle automatic updates. Windows npm launchers and OpenSSH targets are supported. Unknown upstream versions remain unknown; Pi's installer package remains marked unverified and Antigravity updates are manual.
- Manifest-driven, opt-in distribution of owned `loom-*` skills, read-only linked skill folders and per-harness resource selections. Editable `LOOM_HOME/mcp.json` preserves extension fields, reloads editor changes and retains the last good configuration after invalid edits. Linked MCP sources can be adopted disabled, with explicit opt-in for environment values.
- Brain BM25 search over local sources, discussions and memory pages, incremental indexing, cited context packs, authenticated HTTP APIs and read-only Streamable HTTP MCP tools at `/mcp/brain`. Personal sources require explicit IDs and opt-in. See [Brain](docs/brain.md).
- Optional Brain semantic search using downloaded CPU GGUF embeddings, resumable vector checkpoints and hybrid ranking, or connected cloud embeddings with stored consent. On-request distillation stores individually deletable decisions, facts, todos and preferences with discussion/message provenance. Resources › Brain exposes source/search, indexing and distillation controls.
- Environment page and protected APIs for declared services, HTTP/TCP reachability matrices, opt-in local/SSH Docker observation and read-only Proxmox resources. Proxmox tokens use the OS keychain; certificate pinning requires explicit confirmation.
- Local and SSH terminals that replay recent output while Loom runs. Linux/macOS use PTY; Windows 10 1809+ uses native ConPTY with resizing, Unicode arguments/environment and owned process-tree cleanup. Connected Windows OpenSSH machines use interactive PowerShell. See [terminals](docs/terminals.md).
- vLLM installation in a Loom-managed Python environment on supported Linux NVIDIA CUDA / AMD ROCm hardware, with validated per-model parameters, Hugging Face safetensors library/search, advisory VRAM sizing, resumable downloads and idle upgrades. Settings › Engines exposes library, model settings, version, update and auto-update controls. See [engines](docs/engines.md).
- Direct links to running llama-server, vLLM or OpenAI-compatible servers, and remote management of another Loom's engine. llama.cpp installation, compilation, binary updates and opt-in idle automatic updates remain available.
- Usage page with retained Loom token counts, manual-price estimates, native harness activity over 7 or 30 days, and explicitly refreshed Codex/Claude Code/Antigravity/Hermes subscription quotas. Unknown metrics stay unknown and refresh never redeems resets. See [historical integration notes](docs/harness-retirement.md).
- Read-only cloud provider balances and key limits for connected OpenRouter, DeepSeek, Moonshot/Kimi and SiliconFlow accounts, displayed in Usage. Protected readers use bounded concurrent requests, five-minute session caching and sanitized errors; unsupported providers expose no balance capability. See [provider balances](docs/usage.md).
- Bench tests for local and cloud models, including local prefill/decode throughput, streamed cloud timing, reported token rates and cancellation. Cloud benchmarks require sharing consent.
- First-run guide for language, hardware, engine setup, a first llama.cpp model sized to the machine, harnesses, providers and machines; reopen it in Settings › About. English is the default UI language, with French available and saved through browser/shared preferences.
- PWA manifest, brand icons, contextual installation guidance and a public offline fallback. Conversations, credentials and API traffic are never cached; offline messages are not queued.
- Settings for vault locking/unlocking, decryption, recovery keys, additional key wraps, memory snapshots, opt-in Web Push and native GPU device selection. Optional OS keychain storage restores remembered cloud provider keys when available.
- OpenAI-compatible `/v1/models` and `/v1/chat/completions` server with native slots, live observations and request history; local GGUF library, Hugging Face downloads, saved presets and Essential/Advanced/Expert parameter controls with VRAM estimates.

### Changed

- One native ES-module UI with vendored Preact + htm and embedded fonts, directly included in the Go binary. The classic interface, `/classic` and the UI assembler are removed; `make check-ui` validates modules and regression tests.
- Common execution selector and contextual side panel, responsive dialogs/touch controls, preset ordering and contextual model drawers. Merely inspecting a model does not load it, connect a runtime or change the executor. Motion respects `prefers-reduced-motion`.
- Unified discussion SSE vocabulary, replay and one chat reducer for local/cloud/harness turns. Reconnection does not resubmit generation. Revision-checked sends/context edits and combined input bounds reject stale or oversized requests without silent truncation.
- llama.cpp router mode starts the engine once, then loads models through its API. Request-time load parameters create ephemeral variants without changing saved settings. Older engines or explicit single mode retain the legacy process-replacement path.
- Bare models use native `--fit on` when supported, leaving context/GPU layers unset unless explicitly configured. Nullable observed context per slot never loads a model or persists an advisory estimate.
- Ordered runtime registry with descriptor-driven capabilities and optional connect/quota dispatch; generic protected routes retain legacy aliases. Unsupported descriptors do not claim execution.
- Leaf packages extracted for store, platform, llama.cpp helpers, runtime protocols, discussions, tools, resources and generic web plumbing. Application state, lifecycle policy and domain handlers remain in Loom.
- Public README, contributor and architecture guidance updated for current workflows, English copy and new screenshot paths; private deployment references and obsolete screenshots removed.

### Security

- Model Markdown escapes raw HTML and neutralizes unsafe link schemes.
- Management APIs retain control-key authentication, vault-lock checks, bounded JSON and no-store responses. Network exposure requires a control key distinct from the inference key.
- ACP delegated filesystem operations enforce working-root confinement and bounded regular-file access; native commands/MCP execution retain upstream permissions. Full Loom permission mode requires explicit confirmation.
- Local storage and inference remain local by default; Loom adds no telemetry. External transcript/context sharing, cloud embeddings and remote distillation retain explicit consent requirements.

### Fixed

- Dialog placement and viewport-centered confirmations, including bounded scrolling and keyboard focus handling on small screens.
- Official llama.cpp binary selection, Linux CUDA runtime library installation and AMD-only ROCm selection.
- Historical response attribution no longer inherits the current model or fabricates metrics. Antigravity reasoning variants use discovered native IDs; end-to-end output-token rates remain distinct from llama.cpp decode throughput.
- Cloud send controls report missing credentials after disconnect/restart; offline guards preserve the current draft. Returning a shared thread to local preserves its original archive and rich pipeline.
- Snapshot restoration rejects invalid identifiers, empty snapshots and non-regular entries. Legacy plaintext control keys remain protective until hash migration succeeds.
- Occupied web ports are reported without stopping unrelated processes. Prebuilt engine extraction rejects escaping links and stale destination symlinks.
- Installer and in-app binary updates reject missing or invalid SHA-256 manifests. Windows retains only Loom's canonical installed binary.
- Release automation validates tagged source and prepares an unpublished draft; pushing a tag alone does not publish a release.
- Demo introduction starts at its heading on narrow screens. Public build instructions document direct UI embedding and the actual Makefile checks.
