# Codeman 1.52 source inventory

Source revision `6db166f3f8be0a2f6d0b5cae7dd6284e7af882b0`. These are literal HTTP registrations and named SSE constants from the TypeScript source. Dynamic registrations, middleware aliases and runtime availability require separate verification. The server exposes the versioned API aliases.

## src/web/routes/admin-routes.ts

- `DELETE /api/admin/users/:username`
- `DELETE /api/admin/users/:username/cases/:caseName`
- `GET /api/admin/users`
- `GET /api/admin/users/:username/cases`
- `PATCH /api/admin/users/:username`
- `POST /api/admin/users`
- `POST /api/admin/users/:username/logout`
- `POST /api/admin/users/:username/reset-password`

## src/web/routes/agent-session-routes.ts

- `GET /api/sessions/:id/inspect`
- `POST /api/sessions/:id/stage`
- `POST /api/sessions/:id/submit`

## src/web/routes/approval-routes.ts

- `GET /api/approvals`
- `POST /api/approvals/:id/answer`
- `POST /api/approvals/:id/dismiss`
- `POST /api/approvals/session/:sessionId/viewed`

## src/web/routes/case-routes.ts

- `DELETE /api/cases/:name`
- `DELETE /api/docker-exports/:filename`
- `DELETE /api/docker-hosts/:id`
- `DELETE /api/remote-hosts/:id`
- `GET /api/cases`
- `GET /api/cases/:caseName/ralph-wizard/file/:filePath`
- `GET /api/cases/:caseName/ralph-wizard/files`
- `GET /api/cases/:name`
- `GET /api/cases/:name/default-group`
- `GET /api/cases/:name/fix-plan`
- `GET /api/cases/agent-created`
- `GET /api/docker-exports`
- `GET /api/docker-exports/:filename`
- `GET /api/docker-hosts`
- `GET /api/docker-hosts/:hostId/containers`
- `GET /api/remote-hosts`
- `GET /api/remote-hosts/:hostId/sessions`
- `POST /api/cases`
- `POST /api/cases/:name/rename`
- `POST /api/cases/clone`
- `POST /api/cases/clone-preflight`
- `POST /api/cases/docker-adopt`
- `POST /api/cases/docker-link`
- `POST /api/cases/docker-quickcreate`
- `POST /api/cases/link`
- `POST /api/cases/remote-link`
- `POST /api/docker-cases/:name/export`
- `POST /api/docker-cases/:name/recreate`
- `POST /api/docker-cases/adopt-preflight`
- `POST /api/docker-cases/browse`
- `POST /api/docker-cases/import`
- `POST /api/docker-hosts`
- `POST /api/remote-hosts`
- `PUT /api/cases/:name/default-group`
- `PUT /api/cases/order`
- `PUT /api/docker-hosts/:id`
- `PUT /api/remote-hosts/:id`

## src/web/routes/cli-registry-routes.ts

- `DELETE /api/clis/:id`
- `GET /api/clis`
- `POST /api/clis`
- `POST /api/clis/:id/install`
- `PUT /api/clis/:id`
- `PUT /api/clis/custom/:id`

## src/web/routes/clipboard-routes.ts

- `POST /api/clipboard`

## src/web/routes/config-backup-routes.ts

- `GET /api/config-backups`
- `GET /api/config-backups/diff`
- `POST /api/config-backups`
- `POST /api/config-backups/:id/restore`

## src/web/routes/cron-routes.ts

- `DELETE /api/cron/jobs/:id`
- `GET /api/cron/jobs`
- `GET /api/cron/jobs/:id`
- `GET /api/cron/jobs/:id/runs`
- `GET /api/cron/runs`
- `POST /api/cron/jobs`
- `POST /api/cron/jobs/:id/run`
- `PUT /api/cron/jobs/:id`
- `PUT /api/cron/jobs/:id/enabled`

## src/web/routes/custom-model-routes.ts

- `DELETE /api/model-endpoints/:id`
- `GET /api/model-endpoints`
- `GET /api/model-endpoints/:id/running-status`
- `POST /api/model-endpoints`
- `POST /api/model-endpoints/:id/discover-models`
- `PUT /api/model-endpoints/:id`

## src/web/routes/discord-routes.ts

- `GET /api/discord`
- `POST /api/discord/test`
- `POST /api/sessions/:id/discord-notify`
- `PUT /api/discord`

## src/web/routes/doctor-routes.ts

- `GET /api/doctor`

## src/web/routes/edit-history-routes.ts

- `GET /api/sessions/:id/edits`
- `GET /api/sessions/:id/edits/:entryId`
- `POST /api/sessions/:id/edits/older`

## src/web/routes/file-routes.ts

- `DELETE /api/sessions/:id/files`
- `DELETE /api/sessions/:id/tail-file/:streamId`
- `GET /api/download`
- `GET /api/filesystem/browse`
- `GET /api/filesystem/preview`
- `GET /api/sessions/:id/attachments`
- `GET /api/sessions/:id/attachments/:attachmentId`
- `GET /api/sessions/:id/attachments/:attachmentId/preview`
- `GET /api/sessions/:id/attachments/:attachmentId/raw`
- `GET /api/sessions/:id/attachments/:attachmentId/thumbnail`
- `GET /api/sessions/:id/file-content`
- `GET /api/sessions/:id/file-preview`
- `GET /api/sessions/:id/file-raw`
- `GET /api/sessions/:id/file-thumbnail`
- `GET /api/sessions/:id/files`
- `GET /api/sessions/:id/folders/:folderId/files/:name/preview`
- `GET /api/sessions/:id/folders/:folderId/files/:name/raw`
- `GET /api/sessions/:id/folders/:folderId/files/:name/thumbnail`
- `GET /api/sessions/:id/tail-file`
- `POST /api/filesystem/mkdir`
- `POST /api/sessions/:id/attachments`
- `POST /api/sessions/:id/folders`
- `PUT /api/sessions/:id/file-content`

## src/web/routes/git-status-routes.ts

- `GET /api/sessions/:id/git-diff`
- `GET /api/sessions/:id/git-status`
- `POST /api/sessions/:id/git-fetch`

## src/web/routes/hook-event-routes.ts

- `POST /api/hook-event`

## src/web/routes/html-view-routes.ts

- `POST /api/sessions/:id/html-view`

## src/web/routes/inbox-routes.ts

- `GET /api/agent-inbox/summary`
- `GET /api/sessions/:id/inbox`
- `POST /api/sessions/:id/inbox`
- `POST /api/sessions/:id/inbox/ack`

## src/web/routes/local-model-routes.ts

- `DELETE /api/local-model`
- `DELETE /api/local-model/models`
- `GET /api/local-model`
- `POST /api/local-model/agent`
- `POST /api/local-model/cancel`
- `POST /api/local-model/install`
- `POST /api/local-model/resume`
- `POST /api/local-model/runtime`
- `POST /api/local-model/use`

## src/web/routes/mcp-sync-routes.ts

- `GET /api/mcp-sync`
- `POST /api/mcp-sync`

## src/web/routes/me-routes.ts

- `GET /api/me`
- `POST /api/me/password`

## src/web/routes/mux-routes.ts

- `DELETE /api/mux-sessions/:sessionId`
- `GET /api/mux-sessions`
- `GET /api/mux/foreign`
- `POST /api/mux-sessions/reconcile`
- `POST /api/mux-sessions/stats/start`
- `POST /api/mux-sessions/stats/stop`

## src/web/routes/orchestrator-routes.ts

- `GET /api/orchestrator/plan`
- `GET /api/orchestrator/status`
- `POST /api/orchestrator/approve`
- `POST /api/orchestrator/pause`
- `POST /api/orchestrator/phase/:id/retry`
- `POST /api/orchestrator/phase/:id/skip`
- `POST /api/orchestrator/reject`
- `POST /api/orchestrator/resume`
- `POST /api/orchestrator/start`
- `POST /api/orchestrator/stop`

## src/web/routes/plan-routes.ts

- `GET /api/sessions/:id/plan/history`
- `PATCH /api/sessions/:id/plan/task/:taskId`
- `POST /api/cancel-plan-generation`
- `POST /api/generate-plan`
- `POST /api/generate-plan-detailed`
- `POST /api/sessions/:id/plan/checkpoint`
- `POST /api/sessions/:id/plan/rollback/:version`
- `POST /api/sessions/:id/plan/task`

## src/web/routes/push-routes.ts

- `DELETE /api/push/subscribe/:id`
- `GET /api/push/vapid-key`
- `POST /api/push/subscribe`
- `PUT /api/push/subscribe/:id`

## src/web/routes/ralph-routes.ts

- `GET /api/sessions/:id/fix-plan`
- `GET /api/sessions/:id/ralph-status`
- `POST /api/ralph-loop/start`
- `POST /api/sessions/:id/fix-plan/import`
- `POST /api/sessions/:id/fix-plan/read`
- `POST /api/sessions/:id/fix-plan/write`
- `POST /api/sessions/:id/ralph-circuit-breaker/reset`
- `POST /api/sessions/:id/ralph-config`
- `POST /api/sessions/:id/ralph-prompt/write`

## src/web/routes/readmymind-routes.ts

- `DELETE /api/sessions/:id/intent`
- `GET /api/sessions/:id/intent`
- `POST /api/sessions/:id/readmymind`
- `PUT /api/sessions/:id/intent`

## src/web/routes/reboot-restore-routes.ts

- `GET /api/reboot-restore`
- `POST /api/reboot-restore/dismiss`
- `POST /api/reboot-restore/restore`

## src/web/routes/respawn-routes.ts

- `GET /api/sessions/:id/respawn`
- `GET /api/sessions/:id/respawn/config`
- `POST /api/sessions/:id/interactive-respawn`
- `POST /api/sessions/:id/respawn/enable`
- `POST /api/sessions/:id/respawn/start`
- `POST /api/sessions/:id/respawn/stop`
- `PUT /api/sessions/:id/respawn/config`

## src/web/routes/scheduled-routes.ts

- `DELETE /api/scheduled/:id`
- `GET /api/scheduled`
- `GET /api/scheduled/:id`
- `POST /api/scheduled`

## src/web/routes/search-routes.ts

- `GET /api/search`

## src/web/routes/session-routes.ts

- `DELETE /api/sessions`
- `DELETE /api/sessions/:id`
- `GET /api/history/sessions`
- `GET /api/sessions`
- `GET /api/sessions/:id`
- `GET /api/sessions/:id/active-tools`
- `GET /api/sessions/:id/last-response`
- `GET /api/sessions/:id/output`
- `GET /api/sessions/:id/ralph-state`
- `GET /api/sessions/:id/reachability`
- `GET /api/sessions/:id/run-summary`
- `GET /api/sessions/:id/terminal`
- `GET /api/sessions/:id/wait`
- `GET /api/sessions/:id/wait-output`
- `GET /api/sessions/unified`
- `POST /api/logout`
- `POST /api/quick-start`
- `POST /api/run`
- `POST /api/sessions`
- `POST /api/sessions/:id/auto-clear`
- `POST /api/sessions/:id/auto-compact`
- `POST /api/sessions/:id/auto-resume`
- `POST /api/sessions/:id/custom-model`
- `POST /api/sessions/:id/flicker-filter`
- `POST /api/sessions/:id/git-fetch-settings`
- `POST /api/sessions/:id/image-watcher`
- `POST /api/sessions/:id/input`
- `POST /api/sessions/:id/interactive`
- `POST /api/sessions/:id/keep-warm`
- `POST /api/sessions/:id/paste-image`
- `POST /api/sessions/:id/pin`
- `POST /api/sessions/:id/resize`
- `POST /api/sessions/:id/run`
- `POST /api/sessions/:id/send-key`
- `POST /api/sessions/:id/shell`
- `POST /api/sessions/:id/wake`
- `POST /api/sessions/adopt`
- `PUT /api/session-order`
- `PUT /api/sessions/:id/color`
- `PUT /api/sessions/:id/name`

## src/web/routes/status-telemetry-routes.ts

- `POST /api/status-telemetry`

## src/web/routes/system-routes.ts

- `DELETE /api/deepseek/web`
- `DELETE /api/subagents`
- `DELETE /api/subagents/:agentId`
- `GET /api/antigravity/status`
- `GET /api/away-digest`
- `GET /api/claude/status`
- `GET /api/codex/status`
- `GET /api/config`
- `GET /api/copilot/status`
- `GET /api/debug/memory`
- `GET /api/deepseek/status`
- `GET /api/deepseek/web`
- `GET /api/execution/model-config`
- `GET /api/gemini/status`
- `GET /api/grok/status`
- `GET /api/jcode/status`
- `GET /api/omp/status`
- `GET /api/opencode/status`
- `GET /api/pi/status`
- `GET /api/screenshots`
- `GET /api/screenshots/:name`
- `GET /api/session-lifecycle`
- `GET /api/sessions/:id/cpu-limit`
- `GET /api/sessions/:id/subagents`
- `GET /api/settings`
- `GET /api/stats`
- `GET /api/status`
- `GET /api/subagent-parents`
- `GET /api/subagent-window-states`
- `GET /api/subagents`
- `GET /api/subagents/:agentId`
- `GET /api/subagents/:agentId/transcript`
- `GET /api/system/repo-status`
- `GET /api/system/stats`
- `GET /api/system/update/check`
- `GET /api/system/update/status`
- `GET /api/token-stats`
- `GET /api/tunnel/info`
- `GET /api/tunnel/qr`
- `GET /api/tunnel/status`
- `GET /api/workflows`
- `GET /api/workflows/:runId`
- `POST /api/auth/revoke`
- `POST /api/cleanup-state`
- `POST /api/deepseek/install-profile`
- `POST /api/deepseek/web`
- `POST /api/screenshots`
- `POST /api/sessions/:id/cpu-limit`
- `POST /api/subagents/cleanup`
- `POST /api/system/span-displays`
- `POST /api/system/update`
- `POST /api/tunnel/qr/regenerate`
- `PUT /api/config`
- `PUT /api/execution/model-config`
- `PUT /api/settings`
- `PUT /api/subagent-parents`
- `PUT /api/subagent-window-states`

## src/web/routes/tab-layout-routes.ts

- `GET /api/tab-layout`
- `PUT /api/tab-layout`

## src/web/routes/team-routes.ts

- `GET /api/teams`
- `GET /api/teams/:name/tasks`

## src/web/routes/voice-routes.ts

- `GET /api/voice/status`

## src/web/routes/webhook-routes.ts

- `GET /api/webhook`
- `POST /api/webhook/test`
- `PUT /api/webhook`

## src/web/routes/webview-routes.ts

- `DELETE /api/webviews/:id`
- `GET /api/webviews`
- `PATCH /api/webviews/:id`
- `POST /api/webviews`
- `POST /api/webviews/:id/open`
- `POST /api/webviews/probe`

## src/web/routes/worktree-routes.ts

- `DELETE /api/cases/:name/worktrees/:worktree`
- `GET /api/cases/:name/worktrees`
- `POST /api/cases/:name/worktrees`

## src/web/server.ts

- `GET /api/crash-diag`
- `GET /api/events`
- `POST /api/crash-diag`
- `POST /api/events/subscribe`

## SSE names

- `admin:usersChanged`
- `approval:pending`
- `approval:resolved`
- `approval:updated`
- `attachment:detected`
- `auth:passwordChangeRequired`
- `case:created`
- `case:deleted`
- `case:linked`
- `case:order-changed`
- `case:renamed`
- `clipboard:write`
- `cron:jobDeleted`
- `cron:jobsChanged`
- `cron:runCreated`
- `cron:runUpdated`
- `custom-model:swapped-out`
- `docker:containerRecreated`
- `docker:exportComplete`
- `docker:exportFailed`
- `docker:imageBuildComplete`
- `docker:imageBuildFailed`
- `docker:imageBuildProgress`
- `docker:imageBuildStarted`
- `docker:importComplete`
- `hook:agent_working`
- `hook:elicitation_complete`
- `hook:elicitation_dialog`
- `hook:elicitation_response`
- `hook:idle_prompt`
- `hook:permission_prompt`
- `hook:prompt_submitted`
- `hook:stop`
- `hook:task_completed`
- `hook:teammate_idle`
- `image:detected`
- `mux:created`
- `mux:died`
- `mux:killed`
- `mux:statsUpdated`
- `orchestrator:completed`
- `orchestrator:error`
- `orchestrator:phaseCompleted`
- `orchestrator:phaseFailed`
- `orchestrator:phaseStarted`
- `orchestrator:planProgress`
- `orchestrator:planReady`
- `orchestrator:stateChanged`
- `orchestrator:taskAssigned`
- `orchestrator:taskCompleted`
- `orchestrator:taskFailed`
- `orchestrator:verification`
- `plan:cancelled`
- `plan:completed`
- `plan:progress`
- `plan:started`
- `plan:subagent`
- `remote:hostWakeFailed`
- `remote:hostWaking`
- `remote:reconnectExhausted`
- `remote:sessionDropped`
- `remote:sessionReconnected`
- `respawn:actionLog`
- `respawn:aiCheckCompleted`
- `respawn:aiCheckCooldown`
- `respawn:aiCheckFailed`
- `respawn:aiCheckStarted`
- `respawn:autoAcceptSent`
- `respawn:blocked`
- `respawn:configUpdated`
- `respawn:cycleCompleted`
- `respawn:cycleStarted`
- `respawn:detectionUpdate`
- `respawn:error`
- `respawn:log`
- `respawn:planCheckCompleted`
- `respawn:planCheckFailed`
- `respawn:planCheckStarted`
- `respawn:started`
- `respawn:stateChanged`
- `respawn:stepCompleted`
- `respawn:stepSent`
- `respawn:stopped`
- `respawn:timerCancelled`
- `respawn:timerCompleted`
- `respawn:timerStarted`
- `scheduled:completed`
- `scheduled:created`
- `scheduled:deleted`
- `scheduled:log`
- `scheduled:stopped`
- `scheduled:updated`
- `session:autoClear`
- `session:autoCompact`
- `session:bashToolEnd`
- `session:bashToolStart`
- `session:bashToolsUpdate`
- `session:circuitBreakerUpdate`
- `session:clearTerminal`
- `session:cliInfo`
- `session:completion`
- `session:created`
- `session:deleted`
- `session:error`
- `session:exit`
- `session:exitGateMet`
- `session:idle`
- `session:interactive`
- `session:keepWarm`
- `session:limitPauseScheduled`
- `session:limitResume`
- `session:limitResumeCancelled`
- `session:message`
- `session:needsRefresh`
- `session:orderChanged`
- `session:pinned`
- `session:planCheckpoint`
- `session:planRollback`
- `session:planTaskAdded`
- `session:planTaskUpdate`
- `session:promptCache`
- `session:ralphCompletionDetected`
- `session:ralphLoopUpdate`
- `session:ralphStatusUpdate`
- `session:ralphTodoUpdate`
- `session:respawnBreakerTripped`
- `session:running`
- `session:statusTelemetry`
- `session:terminal`
- `session:updated`
- `session:working`
- `sse:heartbeat`
- `subagent:completed`
- `subagent:discovered`
- `subagent:message`
- `subagent:progress`
- `subagent:tool_call`
- `subagent:tool_result`
- `subagent:updated`
- `tab:layoutChanged`
- `task:completed`
- `task:created`
- `task:failed`
- `task:updated`
- `team:created`
- `team:removed`
- `team:taskUpdated`
- `team:updated`
- `transcript:complete`
- `transcript:plan_mode`
- `transcript:tool_end`
- `transcript:tool_start`
- `tunnel:error`
- `tunnel:progress`
- `tunnel:qrAuthUsed`
- `tunnel:qrRegenerated`
- `tunnel:qrRotated`
- `tunnel:started`
- `tunnel:stopped`
- `webview:changed`
- `workflow:run_discovered`
- `workflow:run_removed`
- `workflow:run_updated`

## Loom consumers at baseline

- `internal/loom/capability_folder.go`
- `internal/loom/codeman.go`
- `internal/loom/codeman_client.go`
- `internal/loom/codeman_discover.go`
- `internal/loom/codeman_notifications.go`
- `internal/loom/codeman_quota.go`
- `internal/loom/machine_roles.go`
- `internal/loom/mcp_agents.go`
- `internal/loom/mcp_bridge.go`
- `internal/loom/mcp_bridge_session.go`
- `internal/loom/mcp_gateway.go`
- `internal/loom/mcp_orchestration.go`
- `internal/loom/orchestration.go`
- `internal/loom/orchestration_catalog.go`
- `internal/loom/preview_ports.go`
- `internal/loom/quota_accounts.go`
- `internal/loom/quota_store.go`
- `internal/loom/ui/next/js/app/activity.js`
- `internal/loom/ui/next/js/app/approvals.js`
- `internal/loom/ui/next/js/app/sections.js`
- `internal/loom/ui/next/js/app/sessions.js`
- `internal/loom/ui/next/js/features/agents/actions.js`
- `internal/loom/ui/next/js/features/agents/approvals.js`
- `internal/loom/ui/next/js/features/agents/attach.js`
- `internal/loom/ui/next/js/features/agents/client.js`
- `internal/loom/ui/next/js/features/agents/connection.js`
- `internal/loom/ui/next/js/features/agents/control.js`
- `internal/loom/ui/next/js/features/agents/conversation.js`
- `internal/loom/ui/next/js/features/agents/cron.js`
- `internal/loom/ui/next/js/features/agents/folder-tasks.js`
- `internal/loom/ui/next/js/features/agents/inspector.js`
- `internal/loom/ui/next/js/features/agents/labels.js`
- `internal/loom/ui/next/js/features/agents/layout.js`
- `internal/loom/ui/next/js/features/agents/nav.js`
- `internal/loom/ui/next/js/features/agents/new-session.js`
- `internal/loom/ui/next/js/features/agents/page.js`
- `internal/loom/ui/next/js/features/agents/panel-helpers.js`
- `internal/loom/ui/next/js/features/agents/panel-state.js`
- `internal/loom/ui/next/js/features/agents/quotas.js`
- `internal/loom/ui/next/js/features/agents/schedule.js`
- `internal/loom/ui/next/js/features/agents/settings.js`
- `internal/loom/ui/next/js/features/agents/side.js`
- `internal/loom/ui/next/js/features/agents/store.js`
- `internal/loom/ui/next/js/features/agents/terminal.js`
- `internal/loom/ui/next/js/features/conversation/turns.js`
- `internal/loom/ui/next/js/features/machines/cards.js`
- `internal/loom/ui/next/js/features/machines/detail.js`
- `internal/loom/ui/next/js/features/machines/page.js`
- `internal/loom/ui/next/js/features/previews/file-views.js`
- `internal/loom/ui/next/js/features/previews/navigation.js`
- `internal/loom/ui/next/js/features/previews/tab.js`
- `internal/loom/ui/next/js/features/settings/agent-access.js`
- `internal/loom/ui/next/js/features/settings/page.js`
- `internal/loom/ui/next/js/features/settings/policy.js`
- `internal/loom/ui/next/js/i18n/en.js`
- `internal/loom/ui/next/js/i18n/fr.js`
- `internal/loom/ui/next/js/ui/xterm.js`
- `internal/loom/web_notify.go`
- `internal/loom/web_orchestration.go`
- `internal/loom/web_server.go`
- `internal/loom/web_session_folders.go`
- `internal/loom/workspace_policy.go`
- `internal/loom/workspace_sessions.go`
- `internal/loom/worktree.go`
