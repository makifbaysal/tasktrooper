> `../server` is the source of truth for these endpoints; this copy exists so
> UI work does not need to read Go.
>
> **Reading the paths from this app:** every `/v1/...`, `/admin/...` and
> `/health` path below is called through `apiUrl()` (`src/lib/apiBase.ts`),
> which prefixes `VITE_API_BASE` — the desktop shell states it at runtime
> (`http://127.0.0.1:<port>`), and a browser dev build proxies it.

# API Specification

Every endpoint requires `Authorization: Bearer <SERVER_API_KEY>`.

`X-Request-ID` is accepted on requests; if omitted, the bridge generates one and returns it in the response header.

## POST /v1/chat/completions

Runs the agent loop with optional tool policy, session continuity, and RAG context.

**Request**

```json
{
  "model": "local",
  "messages": [{"role": "user", "content": "List files in /tmp"}],
  "stream": false,
  "session_id": "optional-uuid",
  "tool_policy": {
    "allow_tools": ["web_search"],
    "deny_tools": ["run_terminal"]
  },
  "file_ids": ["uuid-of-uploaded-file"]
}
```

**Response** — OpenAI-compatible `chat.completion` object.

Streaming (`stream: true`) returns SSE chunks for the final assistant message.

## GET /v1/models

Proxies LM Studio model list.

## GET /v1/tools

Returns tool definitions filtered by merged policy (config default + API key policy + request policy).

## GET /v1/tools/health

```json
{
  "servers": [
    {"id": "browser", "connected": true, "tool_count": 12},
    {"id": "github", "connected": false, "last_error": "connect: ..."}
  ]
}
```

## POST /v1/sessions

Creates a session. Requires PostgreSQL.

```json
{"title": "My chat", "model": "local"}
```

## GET /v1/sessions/{id}

Returns `session` and `messages` arrays.

## POST /v1/sessions/{id}/messages

```json
{
  "role": "user",
  "content": "Hello",
  "model": "local",
  "tool_policy": {},
  "file_ids": []
}
```

## POST /v1/sessions/{id}/cancel

Stops the agent turn the session has in flight. Optional body `{"reason": "..."}`.

```json
{"cancelled": true}
```

`cancelled: false` means there was nothing left to stop (the answer landed
before the request did) — a normal outcome, not an error. 404 for an unknown
session, 400 for a malformed id.

The stopped run's row ends as `cancelled` (and a later terminal write cannot
overwrite it), whatever the agent had already streamed is persisted as the
assistant message, and the SSE stream of the turn being stopped ends with a
normal `finish_reason: "stop"` frame plus `[DONE]` instead of an error frame.

## DELETE /v1/sessions/{id}

Deletes session and messages. Returns 204.

## POST /v1/jobs

Enqueues an async agent run. Requires PostgreSQL.

```json
{
  "model": "local",
  "messages": [{"role": "user", "content": "Long task"}],
  "tool_policy": {},
  "callback_url": "https://example.com/webhook",
  "file_ids": []
}
```

Returns `202` with job object (`status: pending`).

## GET /v1/jobs/{id}

Returns job status: `pending`, `running`, `completed`, `failed`, `cancelled`.

## GET /v1/jobs/{id}/result

Returns job result JSON when `status` is `completed`.

## DELETE /v1/jobs/{id}

Cancels pending/running jobs or deletes completed jobs.

## GET /v1/audit?limit=50

Returns recent tool call audit entries. Requires PostgreSQL.

## POST /v1/files

Multipart upload with `file` field. Chunks and embeds via LM Studio `/v1/embeddings`.

## GET /v1/files

Lists uploaded files.

## DELETE /v1/files/{id}

Deletes file, chunks, and disk storage.

## POST /v1/attachments

Multipart upload with `file` field (+ optional `repository_id` form value).
Binary attachments (images/documents) stored as BYTEA in Postgres — a parallel
concept to `/v1/files`, which feeds the RAG text pipeline and writes to local
disk under `DATA_DIR/files`. Max 10 MB (413 over the cap); content-type allowlist
(png/jpeg/webp/gif, pdf, plain/markdown/csv, json, zip, docx, xlsx) validated
after server-side sniffing (415 otherwise). Returns attachment metadata
(`{id, filename, content_type, size_bytes, sha256, ...}`, never the bytes).

## GET /v1/attachments/{id}

Raw bytes with the stored `Content-Type`, `Content-Disposition: inline` and
`Cache-Control: private, max-age=31536000, immutable` (rows are immutable).
Requires the normal Authorization header — the web UI fetches blobs and uses
object URLs instead of pointing `<img src>` at this endpoint.

## DELETE /v1/attachments/{id}

Deletes the attachment; task/message links cascade away.

## GET /v1/repositories/{id}/tasks/{taskId}/attachments

`{attachments: [AttachmentMeta], count}` for the task. `POST` to the same path
with `{"attachment_id": "..."}` links an already-uploaded attachment (task
existence is verified first); `DELETE .../attachments/{attachmentId}` unlinks
without deleting the attachment row. Single-task detail responses also carry
`attachments` alongside `documents`.

Chat: `POST /v1/sessions/{id}/messages` accepts `attachment_ids` (linked to
the persisted user message) and `GET /v1/sessions/{id}` returns each message's
`attachments`. Attachments are not injected into the LLM context.

## GET /metrics

Prometheus metrics: `bridge_requests_total`, `bridge_tool_calls_total`, `bridge_agent_iterations`, `bridge_llm_latency_seconds`, `bridge_mcp_errors_total`.

## GET /docs

OpenAPI 3.0 YAML spec.

## POST /admin/reload

Reloads config file and reconnects MCP servers. Does not restart the HTTP server.

## GET /health

No auth. Returns bridge and LM Studio status.

## GET /v1/releases

Every repository's releases, newest first — the Operations console's
"last deploy", deploy markers and Changes (it asks with `status=` for shipped
releases only, so drafts and pending cuts never use up a page). Query: `repository_id`, `component_id`, `status` (comma list of
release statuses), `before` (RFC3339 `created_at` of the last row already
shown, for paging) and `limit` (≤ 100, default 20). Answers
`{"releases": [...]}`, never `null`; a bad id, status or timestamp is 400.
`GET /v1/repositories/:id/releases` stays for one repository's page.

## GET /v1/usage?days=30&tz=Europe/Istanbul

Token usage for Settings → Usage, from the `llm_usage` ledger. Every model
call lands there with a `kind`: `cli` (one host agent CLI session — Claude
Code, Cursor, OpenCode, Antigravity), `api` (one call to a connected
provider) or `embedding` (an indexing/search vector; token count estimated).
`days` 1-365, default 30, counted as local calendar days in `tz` (IANA name,
default UTC) including today.

Response: `days`, `timezone`, `from`/`to` (`YYYY-MM-DD`), `generation`
(cli + api totals), `embedding` (totals), `by_model[]` (`kind`, `provider`,
`model` + totals; every kind), `daily[]` (`day` + totals; generation only,
days with rows only). Totals are `calls`, `prompt_tokens`,
`completion_tokens`, `cache_read_tokens`, `cache_write_tokens` —
`prompt_tokens` is the whole prompt and both cache counts are subsets of it.
`model` is `(default)` when the caller did not name one and `(unrecorded)`
for runs backfilled from before per-model tracking.

## Embedding provider & model

Settings has no embedding provider/model picker: embedding runs on a bundled,
self-downloading engine with no user-facing settings and no provider/model
choice. `LLMProvidersResponse` carries no `embedding_provider` /
`embedding_model` / `embedding_on_member_mac`, and this SPA calls none of
`PUT /v1/llm/embedding-provider`, `GET /v1/llm/embedding-models`,
`GET /v1/llm/embedding-status`, `POST /v1/llm/reindex-all` — those routes
still exist server-side (admin API) but nothing here should call them.

## Run activity (agent feed)

The activity feed (`components/activity`, `lib/activityFeed`) reads a run's recorded steps.

- `GET /v1/sessions/{id}/activity` → `{runs: SessionRun[]}`, newest first, at most 50.
- `GET /v1/runs/{runId}/steps[?since=<RFC3339 created_at>]` → `{steps: SessionStep[]}` ordered by
  `created_at`. With `since`, only steps with `created_at >= since` (inclusive, so the boundary step
  repeats: callers de-duplicate by `id`). `api.runSteps(runId, since?)`; `hooks/useRunActivity` and
  `hooks/useSessionActivity` poll incrementally with the last step's `created_at`.
- `GET /v1/runs/{runId}/plan` → `OrchestrationPlan`, `404` when the run has no plan; fetched only once an
  `orchestration_plan_created` step exists.
- Claude Code sub-agent steps carry `payload.parent_call_id` (the call id of the parent's `subagent`
  tool call); orchestrator sub-task steps carry `payload.task_key`. Older runs have neither.

## Board run control

The task drawer's stop / re-run buttons. Both return the run under a `run` key
(`{"run": {...domain.TaskAgentRun...}}`) and answer `503 service_unavailable`
when the build has no board runner wired.

- `GET /v1/repositories/{id}/tasks/{taskId}/reviews` → `TaskReviews`: each
  code_review round with every reviewer's verdict (`approve` / `reject`, or
  `pending` for a required reviewer of the open round). Read by the task
  drawer's detail poll (`CodeReviewApprovals`).
- `POST /v1/repositories/{id}/tasks/{taskId}/runs/{runId}/cancel` — stops a
  `pending`/`running` run and parks the task as **blocked** with the reason;
  recovery is a human dragging the task onto a column, which releases the block
  and lets that column's agent take it through normal dispatch. Optional body
  `{"reason": "..."}` (absent/empty is fine). Returns the **cancelled** run.
  `409 conflict` when the run already stopped.
- `POST /v1/repositories/{id}/tasks/{taskId}/runs/{runId}/rerun` — queues a new
  run of the **same agent** on the task's **current** state. The task does not
  move columns and the run named in the URL stays untouched history. Returns the
  **new** (`pending`) run. `409 conflict` when the run is still going, or when
  the task is blocked — a blocked task is recovered by moving it, not by
  re-running in place.

Both answer `404 not_found` when the run does not exist or belongs to a
different task than the one in the URL. Neither goes through the board
dispatcher: cancel would immediately fan fresh agents onto the task it just
stopped, and re-run would start every agent configured for the column rather
than the one asked for. Each records its own board event
(`task.run_cancelled` / `task.rerun_requested`).

## POST /v1/repositories/{id}/tasks/{taskId}/chat

Opens — or reopens — the chat thread a human talks about ONE board task in, and
returns the session to send messages to plus the agent answering there:

```json
{"session_id": "0f9b…", "agent_id": "3c4d…"}
```

Idempotent: a task has exactly one thread for its whole life, so pressing the
drawer's "discuss" button again returns the same `session_id` rather than
splitting the conversation across chats. If the task already has a clarification
thread (the chat an agent asked its questions in), that thread becomes the task
thread instead of a second one being opened. `agent_id` is `""` when no agent is
assigned to the task and nobody is subscribed to its column — the chat still
works, it just has no agent persona.

The thread differs from an ordinary repository chat in two ways:

- Its workspace is the task's own branch checkout
  (`<workspace_root>/task-<taskId>` on `feature/<task-key>`), not the
  shared mirror clone — so what the agent changes can be committed and pushed to
  the task branch and reach the pull request. A branch checkout that cannot be
  prepared fails the turn instead of silently falling back to the mirror.
- Every turn carries a compact task + PR context message (key, title, column,
  description, technical notes, acceptance criteria, branch, PR number/url) and
  the three PR tools (`get_task_pull_request`, `commit_task_changes`,
  `comment_on_pull_request`). The diff is deliberately NOT in the prompt; it is
  fetched per request through the tool.

`404 not_found` for an unknown repository or a task the repository does not own
(the repository scope is the ownership check), `400` for a malformed id, `503
service_unavailable` on a build with no board.

The pull request itself is now a task field — `pr_url` / `pr_number` on
`BoardTask` (migration 088) — written the moment a PR is opened
(`createDraftPRAsync`, the pipeline's pre-gate PR ensure, the code-review PR
ensure, and `commit_task_changes`). Before this it survived only as the text of a
`"Draft PR: <url>"` system comment.

## Task documents and annotations

`TaskDocument` carries `format: "markdown" | "html"` (absent → markdown); create/update accept it. The UI never
renders an HTML document outside the sandboxed analysis frame (see `.ai/frontend-components.md`).

An annotation is a comment pinned to a passage of one document by a text-quote selector:

```json
{"id": "…", "task_id": "…", "document_id": "…", "quote": "…", "prefix": "…", "suffix": "…",
 "body": "…", "status": "open", "reply": "", "created_by_type": "user",
 "created_at": "…", "updated_at": "…", "submitted_at": null, "resolved_at": null}
```

- `GET /v1/repositories/{id}/tasks/{taskId}/annotations[?document_id=]` → `{annotations}`.
- `POST /v1/repositories/{id}/tasks/{taskId}/documents/{docId}/annotations` `{quote, prefix, suffix, body}` →
  `201` annotation. Limits: quote ≤ 2000, body ≤ 4000, prefix/suffix ≤ 200 (mirrored as `ANNOTATION_*_MAX`).
- `PATCH /v1/repositories/{id}/tasks/{taskId}/annotations/{annId}` `{body?, status?: "open"}` → annotation. The
  body is editable only while `open`; `status: "open"` reopens a `resolved` one; anything else is `409`.
- `DELETE /v1/repositories/{id}/tasks/{taskId}/annotations/{annId}` → `204`, only while `open`.
- `POST /v1/repositories/{id}/tasks/{taskId}/annotations/submit` `{note?}` → `{submitted, task}`. Only in
  `analiz_review` (`409` otherwise) and only with ≥ 1 open annotation (`400`). Marks them `submitted`, posts one
  summary comment and moves the task to `need_revision`; the architect revises the same HTML document, resolves
  each annotation with a `reply`, and the task returns to `analiz_review`.

## Repository registration

- `POST /v1/repositories/open`, `POST /v1/repositories/import` and
  `POST /v1/repositories` all accept an optional `kind`
  (`backend|frontend|mobile|worker|monorepo`); an invalid value is a 400. Left
  out, the kind is detected from the working copy (Flutter/Xcode markers →
  mobile, several projects under `apps/`/`packages/` → monorepo, a
  react/vue/svelte/vite/next `package.json` → frontend, otherwise backend) and
  persisted with the row, instead of every repo landing on the column default.
  When detection lands on `monorepo`, `sub_projects: [{path, kind}]` is
  detected and persisted the same way — one row per sub-directory that looked
  like a project of its own, each independently classified. Distinct from
  `sub_repo_kinds` (a deduplicated set of kind values used only for GitHub
  Actions pipeline job routing): `sub_projects` is the addressable,
  human-curated list shown in the initial-setup dialog.
- `POST /v1/repositories/new` (`api.createNewRepository`) — a repository from
  scratch. Body `{ name, owner?, description?, project_ids?, role:
  ComponentRole, stack?, notes?, scaffold: boolean, docs: RepoDocKind[] }` →
  201 `{ repository, component_id, task: { id, key, title } | null }`. The
  server creates the local folder and a private GitHub repository, does NOT
  scan (there is no code yet), creates the root component with `role` and
  records the `docs` paths, and opens a bootstrap board task ("Set up
  <name>") that scaffolds the project (when `scaffold`) and writes the chosen
  reference docs plus the CLAUDE.md/AGENTS.md index in one PR; the repository
  is analyzed after that PR merges. `name` is sanitized server-side to
  lower-case `[a-z0-9._-]` (spaces → `-`, ≤100 chars; the UI mirrors it). A
  400's message (validation, directory exists, `git/GitHub setup failed: …`) is
  shown verbatim with Retry. A 500 whose message starts `repository "<name>"
  was created, but … failed` means the repository exists and a later step
  (root component / bootstrap task) failed — no Retry; setup is finished from
  the repository page. The add flow no longer calls `POST /v1/repositories`
  for an empty repository.
- `POST /v1/repositories/open` on a folder that is already registered starts a
  scan when that repository has none yet.
- `PATCH /v1/repositories/{id}` also accepts `release_engine`
  (`auto|github_actions|local`) — which machine builds/uploads a mobile store
  release. `auto` (default) is GitHub Actions, falling back to this machine;
  see Store operations below for `domain.ErrNoReleaseEngine`.
- `PATCH /v1/repositories/{id}` also accepts `kind` and now actually applies it
  (the field existed on the request but was never forwarded to the store).
  Note that `name` and `description` are applied unconditionally on this route:
  an omitted description clears the stored one. It also accepts `sub_projects`
  (replace-the-whole-list; applied only when the field is present, so omitting
  it leaves the stored list untouched) — send `[]` to clear it, e.g. when the
  kind is changed away from `monorepo` in the same request.
- `GET /v1/repositories/{id}/directories?path=` — lists the immediate
  subdirectories under `path` (repo-relative, root when omitted) inside the
  repository's working copy, skipping the same noise directories detection
  itself skips (`.git`, `node_modules`, `vendor`, `dist`, `build`, `.venv`,
  `target`, any dotdir). Response: `{path, parent, kind, entries: [{name, path}]}`
  — `parent` is `null` at the root, `kind` is `path`'s own detected kind
  (backend/frontend/mobile). Backs the folder picker for manually
  adding a `sub_projects` row when auto-detection found nothing or missed
  one; `path` is invalid (escapes the root, doesn't exist) → 400.
- `POST /v1/repositories/{id}/restore` — fetch a registered repository's code
  onto this machine, from the `remote_url` already on its record. 202 with
  the repository; the clone runs server-side and is
  watched through `git_restore` (`{status: running|completed|failed, root_path,
  error}`) by polling `GET /v1/repositories/{id}`. Offer it only when the
  repository read says `git_restorable` — the server refuses (400, message is
  the reason) whenever the folder exists, holds something that is not a
  repository, cannot be read, or no remote is recorded.

## Deploy targets

Four environments: `local`, `stage`, `preprod`, `prod` (`local` has no
pipeline category — nothing in CI ships to a developer's own machine, it is
just a recorded address + health check like any other).

- `GET /v1/deploy/templates?kind=backend` — recipe catalog (bodies stripped).
- `GET /v1/deploy/templates/{templateId}` — one recipe in full.
- `GET /v1/repositories/{id}/deploy/config?sub_project_path=` — saved targets + fitting templates + missing vars per env, scoped to one monorepo sub-project (`""`/omitted = the repository itself).
- `PUT /v1/repositories/{id}/deploy/targets` — upsert one (sub_project_path, env): `{sub_project_path, env, provider, template_id, vars, health_url, auto_rollback}`.
- `DELETE /v1/repositories/{id}/deploy/targets/{env}?sub_project_path=`.
- `GET /v1/repositories/{id}/deploy/targets/{env}/instructions` — recipe rendered with the target's vars (repository-scoped only, no sub_project_path).
- `POST /v1/repositories/{id}/deploy/targets/{env}/setup-task` — open the board task that authors the deploy workflow (repository-scoped only).

## Releases (migrations 159–161)

A component's delivery profile decides whether a merge deploys on its own (`on_merge`),
waits to be dispatched (`dispatch`), collects into a release a human cuts (`batch`), or
ships nothing (`none`) — the `DeliveryCard`/`DeliveryEditDialog` pair on the Deploy &
Runtime tab edit it. Every WRITE below additionally requires `confirm` to equal the
repository's name (same guardrail as the deploy-target rollback endpoints).

- `GET /v1/repositories/{id}/releases?component_id=&task_id=&limit=` — `{releases: Release[]}`,
  newest first; default limit 20, max 100 (`api.listReleases`).
- `GET /v1/releases/{releaseId}` — one release in full: status, mode/executor, commit/tag,
  `deploy` (incl. a batch release's `local_run`/`store_builds`), `checks` (health/smoke/new
  error groups), `verdict`, `rollback`, `tasks` (`api.getRelease`). Every release JSON also carries
  `rollback_proposal` — `{proposed_at, by: agent|human|system, reason: RollbackReason, note?,
  incident_id?}` or null: the release engineer's rollback with auto rollback off, waiting on a
  person — and `rollback_allowed` / `rollback_refusal` (`newer_shipped`, `newer_open`,
  `not_deployed`, `too_old`, `no_released`, `unresolved`, `wrong_status`, `not_configured` —
  this server has no git reverter, and every rollback starts with the revert; "" when allowed):
  what a rollback would answer right now. The **Rollback suggested** banner reads only these
  (`changes/rollbackSuggestion`); an issue's panel shows the release whose proposal names the
  issue or carries its `task_id`. `rollback_dismissal` — `{dismissed_at, incident_id?}` or null:
  a person dismissed the proposal (no actor is recorded); the release panel says "Rollback
  suggestion dismissed <when>" while no new proposal stands.
- `GET /v1/releases/{releaseId}/impact` — `ReleaseImpact` `{release_id, component_id, environment,
  deployed_at, window_minutes, pending, verdict, computed_at, signals: [{signal, unit, before,
  after, baseline, delta, delta_pct, higher_is_better, verdict}]}` (`api.getReleaseImpact`): the
  golden signals' means over the `window_minutes` before the deploy, after it and that
  after-window a day earlier; `pending` while the after-window is open; `verdict` the worst
  judged signal. The release panel's Impact section (re-read every minute while pending).
  `checks.impact` on a release is the soak's own read of it when the profile sets an impact
  threshold: `{checked_at, pending, verdict, signals: [{signal, before, after, delta?,
  delta_pct?, verdict, max_delta?, max_delta_pct?, breached?, settling?}], unchecked?}`
  (`unchecked` names the thresholds, `max_error_rate_delta` / `max_p95_delta_pct`, the soak did
  not judge: the signal unbound or unreadable, or — its check signal `settling` — still settling
  when the soak ended; the release panel says "not checked — still settling" for those, never
  passed, `releaseImpact#uncheckedThresholds`) — what the Changes feed's Impact column reads.
- `GET /v1/releases/{releaseId}/cut-preview` — `ReleaseCutPreview` for a `draft` release, or a
  `pending` one that has never deployed (a re-cut): suggested/previous version (highest semver
  among the last released version, the newest matching git tag, and any tag any of the
  component's releases ever carried), the tag it would carry, the commit, generated notes, its
  tasks. 409 off draft/re-cuttable-pending, or with no tasks.
- `POST /v1/releases/{releaseId}/cut` — `{confirm, version, notes}` → `Release`,
  `draft → pending` (or re-cutting a never-deployed `pending` release); freezes the
  component's current confirmed delivery profile, stamps every carried task's before-deploy
  confirmation, wakes the release engineer. 400 on an invalid version (also rejected: git ref
  syntax a tag could never hold); 409 while a carried task ships after an unreleased
  `deploy_depends_on` target. Driven by `CutReleaseDialog`.
- `POST /v1/releases/{releaseId}/deploy` — `{confirm}` → `Release`. `pending` only; claims the
  release before the side effect, so a side effect that started nothing at all (a transient
  error) returns it to `pending` for a retry rather than `failed` — only a definitive refusal
  becomes `failed`.
- `POST /v1/releases/{releaseId}/finish` — `{confirm, note}` → `Release`, every task moved
  to `released`.
- `POST /v1/releases/{releaseId}/rollback` — `{confirm, note}` → `Release`, always a manual
  (human) reason. Allowed on `failed`, `awaiting_verdict`, or `released` within 24 h of the
  verdict and still the newest; 409 with the reason otherwise (a newer release shipped or open).
  `rollback.mechanism` is `workflow_dispatch`, `revert_push` or `provider_rollback` (then
  `provider_deployment_id` / `promoted_deployment_id`); `progress_at` follows each side effect.
- `POST /v1/releases/{releaseId}/rollback-proposal/dismiss` — no body → `Release` with
  `rollback_proposal` null and `rollback_dismissal` set (`api.dismissRollbackProposal`; an empty
  answer is applied locally).
- `POST /v1/releases/{releaseId}/cut-proposal/dismiss` — no body → `Release` with `cut_proposal` cleared (the cut the release engineer prepared for a draft; nothing shipped, the draft stays open).
- `POST /v1/repositories/{id}/tasks/{taskId}/before-deploy/confirm` — no body. Stamps
  `before_deploy_confirmed_at` and, when the task sits in `done`, wakes the release engineer
  immediately. Driven by `TaskDetailDrawer`'s before-deploy Confirm button
  (`api.confirmBeforeDeploy`).
- `PATCH /v1/components/{componentId}` — existing body plus
  `"delivery": ComponentDelivery | null` (`verify` also takes `max_error_rate_delta`, percentage
  points ≤ 100, and `max_p95_delta_pct`, percent ≤ 1000; absent or 0 = not checked) (`api.updateComponentDelivery`); `null` clears the
  human override back to the detected profile. A save that newly CONFIRMS the profile opens
  releases for every task of that component already sitting in `done`, merged, with none yet.

**Removed.** `GET/POST /v1/repositories/{id}/deploy-packages` and its
`PATCH`/`DELETE`/`PUT .../tasks`/`POST .../release` siblings are gone — batch releases
(above) replace the deploy-package "release train". `trigger_release` (the old per-task
release dispatch) is gone too; a release now opens automatically at merge time, or joins a
draft.

## Pipeline setup task

`GET`/`PUT /v1/repositories/{id}/pipeline/config` are gone (Project Model
Phase 1 — see "Project model" below); only the setup task survives:

- `POST /v1/repositories/{id}/pipeline/setup-task` — open the board task that
  writes this repository's CI workflows (`api.createWorkflowSetupTask`). One at
  a time: while the last one exists and is not done/released, it answers 200
  with that task instead of opening another (201 when it opens a new one).
- `GET /v1/repositories/{id}/pipeline/setup-task` → `{task}` — that open task,
  `null` when none (`api.getWorkflowSetupTask`).

## GitHub connection

Settings → Integrations (`admin/GitHubCard`). `GET /v1/settings/github` → `{connected, login?, detail?}`;
`PUT /v1/settings/github {"token"}` verifies the personal access token against GitHub before storing
it encrypted (scopes: `repo`, `admin:repo_hook`, `read:org`); `DELETE` removes it. There is no OAuth
hop — nothing here can hold an OAuth app's client secret or receive GitHub's callback.

### This computer as a GitHub Actions runner

The same card's runner section (`admin/GitHubRunnerSection`, shown with `showRunner` on Settings →
Integrations only, not in the guided setup).

- `GET /v1/settings/github/runner` → `GitHubRunnerStatus` `{supported, enabled, labels, version,
  repos: [{repo, state, job?, last_job?, last_result?, last_finished_at?, error_code?, error_detail?}],
  candidates}`. `state` is `stopped | installing | starting | idle | busy | error`; `candidates` are
  the GitHub repositories of the install's projects plus the saved ones. Polled every 4 s while
  `enabled`.
- `PUT /v1/settings/github/runner {"enabled", "repos": ["owner/name"]}` saves and applies at once
  and answers the new status. A repository not already on the list is checked first; a refusal is a
  400 whose `type` is `github_runner_<code>` (`public_repo`, `needs_admin`, `not_found`,
  `forbidden`, `invalid_repo`, `too_many_repos`, `github_not_connected`, `github_error`), worded by
  `settings.github.runner.errors.<code>`. 503 `github_runner_unsupported_platform` where the server
  runs none.

## Issue sync (GitHub and Jira issues)

Settings → Integrations → Issue tracking (`admin/JiraCard`, `admin/IssueSyncCard`); the import
dialog (`issues/ImportIssueDialog`, from New task) and the task drawer's issue panel
(`issues/TaskIssueLink`).

- `GET /v1/issues/search?provider=github&repository_id=…|provider=jira&project=KEY[&q=…]` →
  `{issues: ExternalIssue[]}`; `imported_task` is set on an issue that is already on the board.
  400 `issue_source_not_configured` when GitHub/Jira is not connected (or the repository has no
  GitHub remote), 502 `issue_source_error` when the tracker failed.
- `POST /v1/issues/import {provider, key, repository_id}` → 201 `{task, link, import}`. `task` is
  the card opened straight from the issue; `import.conversion_status` is `"pending"` when the
  product manager is about to replace it with its own tasks, `""` when it stays. 409
  `issue_already_imported` carries `task_id`, `task_key`, `repository_id` at the top level.
- `POST /v1/issues/imports/{id}/convert` → 202 `{import}` (pending again); 409
  `issue_conversion_unavailable` when no conversion can run or this one cannot be repeated.
- `GET /v1/repositories/{id}/tasks/{taskId}/issue-link` → `{link, import}`, both `null` for a
  task that came from no issue. `import.conversion_session_id` is the product manager's chat
  (`GET /v1/sessions/{id}` gives its `agent_id` for the chat route).
- `GET|PUT|DELETE /v1/settings/jira` — `{connected, site_url, email, display_name?}`; PUT takes
  `{site_url, email, api_token}` and checks them with Jira first (400 `invalid_jira_site` /
  `jira_auth_failed`). The token is never returned. `GET /v1/settings/jira/projects` →
  `{projects: [{key, name}]}`.
- `GET|PUT /v1/settings/issue-sync` — `{label, github_auto_import, jira_auto_import, write_back,
  convert_with_pm, jira_projects: [{project_key, repository_id}]}`.

## MCP servers

Settings → MCP Servers (`pages/MCPServersPage`). `GET /admin/mcp-servers` →
`{servers, count, oauth_redirect_uri}`; each server carries `access` (`all` | `listed`,
absent on an old server = `all`) and `auth` (`none` | `oauth_connected` | `oauth_needed` |
`oauth_expired`). Create/update send `access` from the form's "Available to" select (new
servers default to `listed`). The "listed by" names are computed client-side from
`GET /admin/agents` (`tool_policy.allow_mcp_servers`, exact id or `*` pattern —
`lib/mcpAccess`).

- `POST /v1/mcp/servers/{id}/oauth/start` (`api.startMCPOAuth`, optional
  `{client_id, client_secret}`) → `{authorization_url, expires_at}`; the page opens the URL
  with `lib/mcpAccess.openAuthorizationPage` (the bridge's existing `openExternal` in the
  desktop shell, a new tab in a browser), then polls the list every 2 s until the server's
  `auth` is `oauth_connected` (gives up after 5 min). A 400 `oauth_client_required`
  (`isOAuthClientRequiredError`) opens `admin/MCPOAuthClientDialog`, which shows
  `oauth_redirect_uri` and retries with the entered client.
- `POST /v1/mcp/servers/{id}/oauth/disconnect` (`api.disconnectMCPOAuth`) → 204.
- The browser, not this app, calls `GET /oauth/mcp/callback` on the backend.

## Cloud accounts & environments (Phase 2)

Replaced the old one-account-each `/v1/settings/vercel*` and `/v1/gcloud/*` (plus
the hosting-link endpoints, `/v1/repositories/{id}/hosting/*`): a repository's
components now bind to a provider-neutral environment, read through one or more
connected accounts. JSON shapes mirror `server/internal/domain/cloud.go`'s tags
exactly. Errors: `{error, code}`; a rejected credential is 400 with
`code:"cloud_auth"` (`api.isCloudAuthError`), 404 unknown id, 502 provider
unreachable.

Accounts (Settings → Integrations, `admin/CloudAccountsCard` + `CloudAccountDialog`):

- `GET /v1/cloud-accounts` → `{accounts: CloudAccount[]}` (never carries secrets).
- `POST /v1/cloud-accounts` `SaveCloudAccountRequest {provider: "vercel"|"gcp"|"aws", label?, fields}`
  → 201 `CloudAccount`. Verified with the provider before storing.
  `fields`: vercel `{token, team_id?}` · gcp `{service_account_json}` · aws
  `{access_key_id, secret_access_key, session_token?, region}`.
- `PATCH /v1/cloud-accounts/{id}` `{label?, fields?}` → `CloudAccount` (re-verified
  when `fields` is given — this is how a credential is replaced).
- `POST /v1/cloud-accounts/{id}/verify` → `CloudAccount` (`status` ok|error, `status_detail`).
- `DELETE /v1/cloud-accounts/{id}` → 204 (environments bound through it keep their
  rows but lose live data).
- `GET /v1/cloud-accounts/{id}/resources?refresh=1` → `{resources: CloudResource[]}` (cached 60s).

Environments (a repository's Deploy & Runtime tab, one per `ComponentEnvironment`;
listed in `GET /v1/repositories/{id}/model` → `environments`, suggestions surface
in `review` with `kind:"environment"`, rendered by `projects/model/ReviewList`):

- `PUT /v1/components/{componentId}/environments/{env}`
  `SaveEnvironmentRequest {account_id?, resource?, url?, health_url?}` →
  `ComponentEnvironment` (source user, confirmed). `{env}` ∈
  production|staging|preview|development. With `account_id` a `resource` is
  required (picked from that account's resources); without one it is a custom
  environment and `url` is required.
- `PATCH /v1/environments/{envId}` `{status?: "confirmed"|"dismissed"|"suggested", account_id?, resource?}`
  → `ComponentEnvironment` — choosing one of the row's `candidates` means sending
  its `account_id` + `resource.ref` with `status:"confirmed"` (`api.patchEnvironment`).
- `DELETE /v1/environments/{envId}` → 204.
- `GET /v1/environments/{envId}/overview` → `EnvironmentRuntime {environment, detail?, deployments[], errors[], unavailable?,
  errors_supported, preview_access?}` — `errors_supported: false` hides the Errors tab; `preview_access
  {protected, mode, bypass_configured}` is set only for a `per_branch` environment.
- `GET /v1/environments/{envId}/logs?since=&until=&min_severity=&q=&limit=&cursor=` → `RuntimeLogPage` (default: last hour, 200).
- `GET /v1/environments/{envId}/errors?since=` → `{errors: RuntimeErrorGroup[]}` (default last 24h).
- `GET /v1/environments/{envId}/deployments?limit=` → `{deployments: CloudDeployment[]}` — only that
  environment's own deployments; a preview deployment carries `pr_number?` and `branch_url?`.
- `GET /v1/repositories/{id}/tasks/{taskId}/previews` → `{previews: TaskPreview[]}` — one row per component
  with a `per_branch` environment, for the task's branch (`status: "none"` = nothing deployed yet); empty
  when no component has one (`board/TaskPreviewsSection` then renders nothing).
- `POST /v1/environments/{envId}/errors/task` body `RuntimeErrorGroup` → 201 `BoardTask`.

A `ComponentEnvironment` with `per_branch: true` (PREVIEW on Vercel) stores no single `url`: Vercel builds one
deployment per PR/branch push, and the row's health is the newest preview deployment's state.

`RepositorySummary.environments[]` (`EnvironmentSummary`) comes from stored health
only — cheap, no provider call — and is what `projects/hub/EnvironmentChips`
renders per component on the projects hub.

## Roles, task types & workflows

Task types (`task`/`analiz`/`bug`/`technical`/`design` plus anything custom) and their
per-column workflow stages are data now, not a closed enum — edited under
Settings → Roles / Settings → Workflows (`pages/RolesSettingsPage.tsx`,
`pages/WorkflowSettingsPage.tsx`). `TaskType` (`api.ts`) is a plain `string`;
`hooks/useTaskTypes.ts` loads the list and `lib/project-board.ts`'s
`taskTypeOptions`/`taskTypeLabel` read it, falling back to the built-ins
(with their locale strings) until the list has loaded.

- `GET /v1/roles` → `{roles:[{id,key,name,description,required_tools:[],assignments:[{agent_id,agent_name,areas:[]|null,priority}],purposes:[]}]}`.
  `areas: null` means "any area"; `purposes` lists which system duties (below)
  currently point at this role.
- `POST /v1/roles` `{key,name,description,required_tools}` → 201. `PUT
  /v1/roles/{id}` `{name,description,required_tools}` (key is immutable after
  creation). `DELETE /v1/roles/{id}` → 204.
- `PUT /v1/roles/{id}/assignments` `{assignments:[{agent_id,areas,priority}],confirm_grant_tools}`
  → `200 {saved:true,role,granted_tools?}` or `422
  {saved:false,missing_tools:{<agent_id>:[..]}}` when an assigned agent's tool
  policy is short of the role's `required_tools` — the UI opens
  `components/workflow/MissingToolsDialog.tsx` and resubmits with
  `confirm_grant_tools:true`. The 422 is a normal outcome, not a thrown error.
- `GET /v1/agents/{agentId}/roles` → `{roles:[{role_id,key,name,areas}]}`. `PUT
  /v1/agents/{agentId}/roles` `{roles:[{role_id,areas}],confirm_grant_tools}` —
  same 200/422 shape as the role assignments PUT, mirrored the other
  direction. Edited from `components/agent/AgentRolesSection.tsx`, composed
  into `pages/AgentColumnsPage.tsx`.
- `GET /v1/role-purposes` → `{purposes:[{purpose,role_id|null}]}`. `PUT
  /v1/role-purposes/{purpose}` `{role_id|null}`. Purposes are hook names, not
  roles: `system_task_assignee` (who answers a system-created task) and
  `repo_profiler` (who runs repository profiling) — edited as "System duties"
  on the Roles page.
- `GET /v1/task-types` → `{task_types:[{key,label,key_prefix,position,is_default,is_defect,assignee_role_id,assignee_mode,behaviours:[{key,params}],built_in,task_count}]}`.
  `assignee_mode` is `none` (leave whatever was requested), `default` (fill
  only when nothing requested) or `override` (always fill from the role,
  replacing anything requested).
- `POST /v1/task-types` `{key,label,key_prefix,clone_from?}` → 201.
  `clone_from` copies another type's behaviours/stages as a starting point.
  `PUT /v1/task-types/{key}` `{label,key_prefix,position,is_default,is_defect,assignee_role_id,assignee_mode,behaviours}`
  — `409` when changing `key_prefix` on a type that already has tasks. `DELETE
  /v1/task-types/{key}` → `204` or `409` (has tasks, or is the default type).
- `GET /v1/task-types/{key}/workflow` → `{task_type,stages:[{id,column_slug,position,on_path,kind,behaviours:[{key,params}],instructions,participants:[{role_id,mode,instructions,position}]}]}`.
  `kind` is one of `intake|queue|work|review|approval|rework|parked|terminal`.
  A board column with no stage row for a type has no behaviours and routes to
  the assignee (today's custom-column behaviour).
- `PUT /v1/task-types/{key}/workflow` `{stages:[…]}` → `200` or `422
  {error,problems:[{column_slug,field,message}]}` — the UI
  (`components/workflow/StageEditor.tsx`) shows each problem inline under the
  stage/field it names, expanding that stage automatically is not required
  since problems are visible as a per-row badge before expansion too.
- `GET /v1/workflows` → `{workflows:[{task_type,stages}]}` (every type at
  once).
- `GET /v1/workflow/behaviours` → `{behaviours:[{key,scope,label,description,params:[{name,type,options?,required}]}],kinds:[..],areas:[...]}`.
  `scope` is `stage` or `type`; `params[].type` is `column|string|enum|bool`.
  Entirely drives `components/workflow/BehaviourPicker.tsx` — no behaviour key
  is hardcoded client-side.
- `GET /v1/agents/{agentId}/subscriptions` → `{column_slugs:[...],
  subscriptions:[{column_slug,task_types:[]|null}]}`. `PUT` accepts
  `{subscriptions:[...]}` (superset of the legacy `{column_slugs:[...]}` body,
  which is still accepted server-side); `task_types: null` wakes the agent for
  every type on that column, a non-null array filters to those types.
  `pages/AgentColumnsPage.tsx` edits this per column, alongside the agent's
  roles (`AgentRolesSection`).

The old `/v1/settings/analiz-assignment` route and `analiz_assignee_*`
`AppSettings` fields are gone — any role can now hold the
`system_task_assignee`/analysis-assignment duty, not just a hardcoded
analyst agent. `/settings/analiz-assignment` redirects to `/settings/roles`.

## Task assignee

A board task is assigned to an agent only (`assignee_agent_id`); there is no person assignee.

| Call | Contract |
|---|---|
| `PATCH .../tasks/{taskId}` | `assignee_agent_id` is `domain.Nullable`: omitted leaves it, `null` unassigns, a value assigns. Do not narrow the type to one spelling. |

## `sync_warning` on the index status

Set to `err.Error()` when a reindex pass's git pull from origin fails, so the index
still runs (indexing slightly old code beats refusing) but a caller can say the code
it describes may be behind. Cleared by the next pass that pulls cleanly.

## Deploy metadata

Three optional task fields carry the release runbook, and one relation type carries
shipping order.

- Task fields (`before_deploy`, `after_deploy`, `rollback_plan`, all nullable markdown)
  ride on `domain.BoardTask` and are accepted by `POST /v1/repositories/{id}/tasks` and
  `PATCH /v1/repositories/{id}/tasks/{taskId}` — the PATCH follows the usual optional-pointer
  contract (omitted leaves the value, `""` clears it). `before_deploy` is now a gate, not
  just a checklist comment: an `on_merge` component refuses the merge, and a `dispatch`
  component refuses `deploy_release`, while any carried task's steps are unconfirmed
  (`before_deploy_confirmed_at`, confirmed on the task via `api.confirmBeforeDeploy` — see
  "Releases" above); editing the field's text clears a prior confirmation. `rollback_plan`
  is read back into a rollback's `manual_steps`; `after_deploy` is posted as one system
  comment per task once a release finishes.
- `PATCH /v1/repositories/{id}/tasks/{taskId}` also accepts `deploy_depends_on:
  [{target_task_id | target_key}]`, which REPLACES the task's `deploy_depends_on` relations
  and leaves every other relation type alone (`[]` clears them, omitting the field changes
  nothing). `POST .../tasks` accepts the same edges through the existing `relations` array
  with `relation_type: "deploy_depends_on"`. A task may not depend on itself (400); a cycle
  is refused where the edge is written. The relation renders the generated ordering block in
  `before_deploy` and no longer gates a release directly — the old `TriggerRelease`-time
  check was removed along with `trigger_release` itself.

## Production incidents

- `POST /v1/repositories/{id}/incidents` — the alert webhook. Accepts Alertmanager, Sentry,
  GCP Cloud Monitoring and generic `{title, severity, env, detail, fingerprint, resolved}`;
  `?env=` and `?source=` fill what the payload omits. A recovery payload resolves the
  matching incident (202 when nothing matched).
- `GET /v1/incidents?repository_id=&env=&status=open,triaging&limit=` — list, newest `last_seen`
  first (default limit 100, max 500 — anything above is read as 100). The console always asks for
  500 and says so when a full page comes back. `env` is matched as stored, so the console filters
  environments itself through `lib/environmentLabel`, and lists a label it does not know on its own.
- `GET /v1/incidents/{incidentId}` — incident with its timeline. `remedy_author` says who wrote
  the current proposal (`auto_triage`, `agent`, `human`).
- `POST /v1/incidents/{incidentId}/triage` — re-run the remedy engine; it always writes an
  `auto_triage` proposal, so the console asks first when a person or an agent wrote the current one.
- `POST /v1/incidents/{incidentId}/remedy` — record a proposal `{kind, summary, steps, evidence, confidence, rollback}`
  (`api.proposeIncidentRemedy`; author defaults to `human`, which later machine triage leaves alone;
  400 without a summary). Moves the incident to `proposed`, or `fixing` under the auto-fix policy.
- `POST /v1/incidents/{incidentId}/resolve` · `POST /v1/incidents/{incidentId}/ignore`.
- `PUT /v1/repositories/{id}/incident-policy` — `{incident_policy: off|suggest|auto_fix}`.

### Alert connections (alert ingest tokens)

Operations → Alert connections (`pages/ops/OpsAlertConnectionsPage`). Types `AlertToken`, `AlertTokenInput`,
`CreatedAlertToken` in `src/api.ts`.

- `GET /v1/repositories/{id}/alert-tokens` — `api.listAlertTokens(repositoryId)` →
  `{tokens: [{id, label, default_env, created_at, last_used_at}] | null}`, newest first; never the token.
  `last_used_at` is null until an alert is accepted.
- `POST /v1/repositories/{id}/alert-tokens` — `api.createAlertToken(repositoryId, {label, default_env?})`
  (label 1–100 characters; `default_env` one of `prod`·`preprod`·`stage`·`local`, `prod` when left out) →
  201 `{id, label, default_env, created_at, token, ingest_path}`. The **only** answer that carries the
  plaintext `token`: the UI shows `<api base><ingest_path>` in the creating dialog and keeps it nowhere else
  (no cache, URL or storage; the listed row is rebuilt without it, `alertConnections#listedToken`).
  400 bad label/env (shown as worded), 404 no repository, 503 no token store on this server.
- `DELETE /v1/repositories/{id}/alert-tokens/{tokenId}` — `api.deleteAlertToken(repositoryId, tokenId)` → 204;
  404 when unknown or another repository's (the UI drops the row either way).
- `POST /v1/alerts/ingest/{token}` — called by the alerting tool, never by this app. No API key; same payloads
  as the incident webhook above, `?env=`/`?source=` honoured (each snippet adds `?source=<tool>`). Per token:
  60 requests/min (burst 10) and 20 new incidents/hour, then 429 `{"error":"rate_limited"}`. Local mode
  listens on `127.0.0.1` on a port picked at each launch, so an external tool needs a tunnel that follows it.

## Observability data sources, signals and recipes

Operations → Data sources (`pages/DataSourcesPage`, `components/operations/sources/*`).
Shapes mirror `server/internal/domain/datasource.go` / `observability.go`; the server's
`.ai/api-spec.md` is the contract. Errors are flat `{error}`, plus `fields` (400, per key a
code: `required`, `invalid`, `not_permitted`, `unknown_field`, `invalid_option`, `too_long`,
`secrets_required`) or `code` (`unsupported` 422, `bad_query` 400, `upstream` 502). `ApiError`
carries `fields`; read them with `dataSourceFieldErrors(e)`.

- `GET /v1/data-source-kinds` → `{kinds: DataSourceKindInfo[]}` (`api.listDataSourceKinds`). A
  kind's `fields` (`{key, label, help, type: text|url|secret|select|headers|cloud_account|
  store_credential, required, options, placeholder, show_when, secret, provider?, default?,
  destination?, multiline?}`) are the whole add/edit form;
  `show_when {auth: "bearer"}` shows a field only while `auth` is `bearer`, and `required` applies
  only then. `options` and `show_when` are never null. A `cloud_account` field (`provider`
  `gcp|aws`) holds the id of a connected cloud account of that provider, picked from
  `listCloudAccounts()` (`DataSourceFieldInput`); the save checks it (`not_found`,
  `wrong_provider`). Kinds today: `prometheus`, `gcp_monitoring` (`cloud_account_id`,
  `project_id`), `aws_cloudwatch` (`cloud_account_id`, `region`; its query language is JSON,
  `{namespace, metric, stat, dimensions?, period?}` or `{expression, metrics?, period?}`). A cloud
  kind's empty `name` becomes `<kind label> · <account label>`. The direct broker kinds (`kafka`:
  `bootstrap_servers` text, `sasl_mechanism` select, `username`, secret `password`, `tls` select,
  secret `ca_cert` shown with `tls: on`; `rabbitmq`: `url`, `username`, secret `password`,
  `vhost`; `nats`: `url`, secret `token`) have capabilities `metrics` + `queues`, a JSON query
  each (`{"group", "topic"?, "metric"?}`, `{"queue", "metric"?}`, `{"stream", "consumer"?,
  "metric"?}`), and read **live state only**: a series is one point, now, whatever the range, and
  a window that ended over 5 minutes ago answers no series and a warning. `multiline: true`
  (Kafka's `ca_cert`, GA4's `service_account_json`) draws the field as a text area
  (`dataSourceSchema#isMultilineField` reads only the flag). `destination: true` (Kafka's
  `bootstrap_servers`) marks the `host[:port]` list a kind connects to: refused at save as
  `invalid` / `not_permitted` like a `url`, and moving it to another host set (hosts compared
  case-insensitively, a trailing dot ignored, in any order — `dataSourceSchema#addressMoved`)
  asks for the stored secrets again; while the source holds secrets the field says so ("Changing
  this asks for the saved credentials again."). Kafka with SASL PLAIN, TLS off and a broker off
  this computer saves with `info.detail` ending in a warning.
  **F4 kinds** (labels, help, placeholders and query hints in `locales/*/opsTelemetry.ts`,
  `telemetryKinds`, spread into `operations.sources.kinds`): `google_play_vitals`
  (`store_credential`, `package_name`), `app_store_metrics` (`store_credential`, `app_id`) and
  `sentry` (`url` default `https://sentry.io`, `org`, secret `token`); `loki`, `tempo` (`url`,
  `auth`, `token`/`username`/`password`, `headers`) and `elasticsearch` (`url`, `index`,
  `time_field`, `message_field`, `level_field`, `auth` none|basic|api_key, secrets `password`,
  `api_key`, `headers`); `posthog` (`url` default `https://us.posthog.com`, `project_id`, secret
  `personal_api_key`), `ga4` (`property_id`, `auth` cloud_account|service_account,
  `cloud_account_id` (gcp) or secret `service_account_json`, `multiline`), `plausible` (`url`,
  `site_id`, secret `api_key`), `datadog` (`site` select, default `datadoghq.com`; secrets
  `api_key`, `app_key`; capability `metrics` only) and `newrelic` (`region` us|eu, `account_id`,
  secret `api_key`; `metrics`, `rum`, `crashes` — no NRQL comments). `app_store_metrics` declares
  `metrics` and `crashes`; neither APM kind declares `traces`. A field type `store_credential` (`provider` `google_play`|`asc`) names the
  workspace's store credential and its value is that provider: the form offers it from
  `listStoreCredentials()` (configured or not; an unsaved one is "No … is saved yet" + Settings →
  Integrations), and its save refusals `not_found` / `wrong_provider` / `not_permitted` have words
  of their own. A field's `default` prefills a new source's draft (`dataSourceSchema#emptyDraft`).
  A store kind's list address is the app it reads (`package_name` / `app_id`). An option is
  looked up with its dots as `_` (`dataSourceSchema#optionKey`; `t()` splits keys on dots), so
  Datadog's sites have labels (`kinds.datadog.fields.site.options.datadoghq_com`, …).
  **`tasktrooper_telemetry`** (server branch `feat/telemetry-native-source`; not drawn yet): label "TaskTrooper
  Telemetry", capabilities `metrics`, `logs`, `traces`, `errors`, **no fields** — it reads the connection saved in
  Settings → TaskTrooper Telemetry (`/v1/telemetry/settings`), so the add form has nothing to fill (a hint pointing
  at that Settings card is all it needs, and it can be disabled while `GET /v1/telemetry/status` says
  `configured: false`). The server makes the source on its own (name `TaskTrooper Telemetry`) once that connection
  is saved; deleting it is remembered, and adding it back is `POST /v1/data-sources {kind: "tasktrooper_telemetry"}`.
  One per install: a second create is 400 `fields: {kind: "duplicate"}` (new field code). Its query language is
  JSON `{"service", "env"?, "endpoint"?, "metric"?, "quantile"?}` (metric `requests` | `error_ratio` | `errors` |
  `latency` | `retries` | `dead_letters`; env `*` = every environment); recipe `tasktrooper-telemetry` (params
  `service`, `env`). While the connection is cleared it verifies `error` with a "not configured" detail.
- `GET /v1/data-sources` → `{data_sources: DataSource[]}`; `GET /v1/data-sources/{id}` → one
  (`listDataSources`, `getDataSource`). `DataSource` = `{id, kind, name, config, secrets_set,
  status: ok|error|unverified, status_detail, info: {version, detail}, verified_at (null until
  the first success), created_at, updated_at, capabilities}`. A secret value never comes back,
  only its key in `secrets_set`.
- `POST /v1/data-sources {kind, name?, config, secrets}` → 201 `DataSource`
  (`createDataSource`). Always saved, then verified: an unreachable source comes back with
  `status: "error"` and `status_detail`. Secret fields (`secret: true`, and every `secret` or
  `headers` type) go in `secrets`. `headers` is one string, one `Name: value` per line
  (framing headers and `Metadata-Flavor` / `X-aws-ec2-metadata-token(-ttl-seconds)` refused).
  Empty `name` → the URL's host.
- `PATCH /v1/data-sources/{id} {name?, config?, secrets?}` → `DataSource`
  (`updateDataSource`), saved `unverified` and verified again. A key given replaces it, `""`
  removes it, a key left out is kept; a field hidden by `show_when` loses its value. Moving a
  `url` to another origin (scheme, host case-insensitive, port with 80/443 implied) requires
  every stored secret the result keeps to be in `secrets` (a new value or `""`), else 400
  `fields: {secrets: "secrets_required"}`. The UI sends a secret only when typed or removed.
- `DELETE /v1/data-sources/{id}` → 204 (`deleteDataSource`). `POST /v1/data-sources/{id}/verify`
  → `DataSource`, 200 either way (`verifyDataSource`).
- `GET /v1/data-sources/{id}/discover?match=&limit=` → `{metrics, truncated, recipes:
  [{recipe_id, matched_metric}]}` (`discoverDataSource`). `match` is a case-insensitive
  substring filter, `limit` defaults to 1000 (max 5000; the drawer asks for 200); recipe
  detection runs over the whole inventory. A broker entry fills the query box with its JSON
  (`dataSourceSchema#inventoryQuery`), except a RabbitMQ queue whose name holds `*` (a pattern
  in a query): it is listed, not offered (`DiscoveredMetrics` `canPick`) — only the
  rabbitmq-direct recipe's escaped `queue` param names it.
- `POST /v1/data-sources/{id}/query {query, from, to, step_seconds}` → `{series: [{name,
  labels, points: [[unix_ms, value|null]]}], warnings}` (`queryDataSource`). RFC3339 range,
  `step_seconds` 0 = about 600 points; at most 90 days, 11 000 points per series, 500 series
  (a warning says so).
- `GET /v1/signals` → `{signals: [{id, kind, unit, roles, aggregation}]}` (`listSignals`);
  `GET /v1/recipes` → `{recipes: [{id, source_kind, applies_to: {technology,
  messaging_system}, detect: {metric}, params, signals: {signal_id: query}, tables?: {queues:
  {columns, key_labels, queries}}, origin}]}` (`listRecipes`). Read-only: there is no recipe write API. `applies_to` also carries
  `resource_kind` and `resource_params` (which bound cloud resource a recipe fits, and which of its
  ref's fields fill which param), and `store_platform` / `store_params` (a linked store app's).
  `defaults` (optional) is a param's value when a binding leaves it empty (Datadog's
  `metric_prefix`): the binding editor shows it as the input's placeholder and sends it for an empty
  input (`signalBinding#paramValue` — PUT still requires every declared param). `tables` may name
  `queues`, `endpoints`, `pages`, `referrers`, `countries`, `devices`, `crashes`, `signatures`.
  Signals have `kind` metric|log|trace|error; the binding editor lists only the sources whose
  declared capabilities feed that kind (`signalBinding#bindableSources`: metrics, logs, traces,
  errors — a kind declares only what it implements, so no kind list is kept here) and never
  previews a non-metric one (the server answers 422).

## Signal bindings, series and golden metrics

Which data source feeds one signal of one component in one environment, and the reads built on
that (`pages/ops/entity/EntitySignals`, `EntitySummary`, the explorer's golden columns; hooks in
`hooks/useOpsSignals`). Shapes mirror `server/internal/domain/signal_binding.go`; the server's
`.ai/api-spec.md` ("Signal bindings and series") is the contract. `env` absent → `production`.
Errors as the data source routes (`fields` 400, `bad_query`, `unsupported`, `upstream`); times
are RFC3339.

- `SignalBinding` = `{id, component_id, environment, signal, data_source_id, data_source_name,
  data_source_kind, recipe_id, params, query, status: confirmed|suggested|dismissed, source:
  detected|human|ai, rendered_query, needs_params, created_at, updated_at}`. A raw `query` wins
  over a recipe; `needs_params` lists recipe params with no value (then `rendered_query` is "").
- `GET /v1/components/{id}/signals?env=` → `ComponentSignals {component_id, role, environment,
  signals: [{signal, kind, unit, golden, status: bound|suggested|unbound, binding, suggestions}]}`
  (`api.getComponentSignals`): the role's signals in catalog order, then any other with a binding.
  `POST …/signals/suggest?env=` runs the detector and answers the same (`suggestComponentSignals`),
  plus `source_offers: [{kind, config, recipe_id, params, signals, store_credential?}]` (`[]` on
  every other answer): a data source of a kind none exists of (a mobile app's linked store app →
  `google_play_vitals` / `app_store_metrics`). The Signals page shows each as a card
  (`signals/SourceOfferCards`, `signals/sourceOffers`); Connect opens `DataSourceForm` on
  `{kind, values: config}` (the store credential filled in), and once `POST /v1/data-sources`
  answers, PUTs the offered recipe and params for each offered signal through the new source. Its
  credential unsaved → Connect is disabled with a link to Settings → Integrations.
- `PUT /v1/components/{id}/signals/{signal}?env= {data_source_id, recipe_id?, params?, query?}` →
  the confirmed binding (`bindComponentSignal`), replacing the slot's in place and dropping its
  pending suggestions. 400 `fields`: `data_source_id`, `recipe_id` (`required` | `invalid` |
  `invalid_option`), `params.<name>` (`required` | `unknown_field` | `too_long`), `query`. The
  editor sends exactly the recipe's declared params, or `{data_source_id, query, params?}` (a
  custom query keeps the non-empty params it was opened with; a binding with both a recipe and a
  query opens on the query, which is what the server reads). Field errors land on their inputs;
  the rest are worded from `operations.signalBinding.errors.<code>`, never the raw key.
- `POST /v1/signal-bindings/{id}/confirm` → binding (`confirmSignalBinding`); 400 `fields
  {"params.<name>": "required"}` for a suggestion still missing one (the page opens the editor).
  `POST …/dismiss` → 204 (409 `confirmed` for the confirmed one); `DELETE /v1/signal-bindings/{id}`
  → 204 (`dismissSignalBinding`, `deleteSignalBinding`). A 409 (`confirmed`, `conflict`) or 404
  on any of them is toasted from `operations.signalsPage.writeErrors` and re-reads the list
  (`signals/signalBinding#signalWriteError`).
- `POST /v1/components/{id}/signals/preview {signal, data_source_id, recipe_id?, params?, query?,
  from, to, step_seconds?}` → `{rendered_query, series, warnings}` (`previewComponentSignal`),
  validated as PUT; the editor sends the console's range and `charts/signalChart#autoStepSeconds`.
- `GET /v1/components/{id}/series?env=&signals=a,b&from=&to=&step_seconds=&compare=1` →
  `{from, to, step_seconds, signals: [{signal, unit, bound, live?, series, previous, error}]}`
  (`getComponentSeries(id, {env, signals, from, to, stepSeconds, compare})`, one request per page).
  A quantile signal whose query takes `$__quantile` answers series `p50`, `p75`, `p95`, `p99` (or
  `p95 <name>` for several) — latency charts draw all four in palette order, a web vital reads
  only `p75` (`web/webVitals#vitalRead`), and an alert rule's chart filters to the quantile it is
  judged at; `previous` is the window before, already shifted onto this one. `live: true` (absent
  otherwise): the bound source reads only the value now (a direct broker kind), each series one
  point and `previous` empty — the console shows the value, not a chart
  (`queues/queueSignals#isLiveSignal` reads only the flag).
  `error.code` ∈ `unknown_signal`, `needs_params`, `unsupported`, `bad_query`, `upstream`,
  `timeout`, `not_found`, `error`; unbound = `bound: false`, no error. 90 days / 11 000 points max.
  `previous_error` (optional): the previous period could not be read while the window's own
  series stand — the Summary notes it under the chart. The server answers within its overall
  budget (~30 s); the client waits 45 s (`OPS_SIGNALS_TIMEOUT_MS`), as for golden (~25 s).
- `GET /v1/operations/golden?env=&from=&to=&component_id=a,b` → `{generated_at, components:
  [{component_id, signals: [{signal, unit, bound?, live?, value, previous, spark}]}]}` (`getOpsGolden`).
  Only active components with at least one confirmed binding are listed (at most 200, by name),
  each with **all** its role's golden signals (`catalog/observability/golden.yaml`, mirrored by
  `ROLE_VIEWS[role].golden`): an unbound or failing one answers `null`s and an empty spark;
  `bound: false` marks the unbound ones (a server without the flag leaves it out, and then the
  Summary reads bound from the series answer and the explorer says "no value, or no data source
  bound"). The explorer sends **no** `component_id` (a list of ids outgrows the URL) and picks its
  rows from the answer, polled every 120 s; the Summary sends its one id, every 60 s. `value` is
  the window's last non-null point (p95 for a quantile signal), `previous` the one a span
  earlier. Window ≤ 30 days (`OPS_GOLDEN_MAX_WINDOW_MS`: the client asks for the last 30 days of
  a longer range and says so), rounded to the minute, cached 60 s. `live: true` as for the series
  route: `value` is the live value, `previous` null and `spark` one point — the explorer and the
  Summary tile then show the value with no sparkline, titled / footed as live.
- `GET /v1/components/{id}/queues?env=` → `ComponentQueues {component_id, environment, read_at,
  queues: [QueueTable]}` (`api.getComponentQueues(id, env)`, 45 s deadline; `hooks/useOpsSignals#
  useComponentQueues`, polled every 30 s while visible — the server keeps an answer 30 s, so
  `read_at`, shown as "Read <relative time>" in each card's header with the cache in its title
  (`tables/TableReadAt`), can be older than the request).
  `QueueTable` = `{signal_binding_id, signal, data_source_id, data_source_name, recipe_id,
  messaging_system, params, columns: [{key, label, unit}], key_columns?, rows: [{<column key>:
  string|number|null}], truncated, error: {code, message}|null}` — `signal` is the naming
  binding's signal, whose editor a table error opens (`queueSignals#tableSignal`); `key_columns`
  name a row (Kafka `topic`, `partition`; RabbitMQ `queue`; NATS `consumer`; a recipe's
  `key_labels`) and are styled as keys, left and medium weight: one table per distinct thing
  the component's **confirmed** `queue.*` bindings read, as the source holds it now — a recipe's
  `tables.queues` (Prometheus/CloudWatch exporters) or a broker kind's own table (Kafka: one row
  per partition, `topic`, `partition`, `committed_offset`, `end_offset`, `lag`, `member_id`,
  `client_id`; RabbitMQ: `queue`, `state`, `ready`, `unacked`, `consumers`, `publish_rate`,
  `deliver_rate`, `ack_rate`; NATS: `consumer`, `pending`, `ack_pending`, `redelivered`,
  `waiting`). A column with a `unit` is a measure, one without names the row. A binding with no
  table (a raw PromQL query, a recipe without `tables`) has none. Each table stands alone:
  `error.code` ∈ `needs_params`, `bad_query`, `unsupported`, `upstream`, `timeout`, `not_found`,
  `error`, with no rows; the call answers 200 either way (400 bad `env`, 404 unknown component).
  At most 500 rows per recipe table (`truncated`). The Queues page reads it only once the
  signals list has a confirmed `queue.*` binding.
- `GET /v1/components/{id}/endpoints?env=`, `…/web?env=&table=pages|referrers|countries|devices`
  (default `pages`, another name 400), `…/crashes?env=` → `ComponentTables {component_id,
  environment, read_at, tables: [{signal_binding_id, signal, data_source_id, data_source_name,
  recipe_id, table, params, columns, key_columns?, rows, truncated, error}]}` (`read_at`, `signal`
  and `key_columns` — the recipe table's `key_labels` — as for queues: a read error the binding
  fixes opens `SignalBindingEditor` on `signal`, `tables/useTableBindings`) (`api.getComponentEndpoints`, `getComponentWeb`,
  `getComponentCrashes`; `hooks/useOpsTables`, 60 s, 45 s deadline): one table per bound recipe
  that declares one of the view's tables — `http.*` bindings' `endpoints` (otel-http,
  datadog-apm, newrelic-apm: the source's key label — `http_route`, `resource_name`, `facet` —
  then `rpm` req/min, `error_pct` %, `p95_ms` ms), `web.*` bindings' web table (posthog-web,
  ga4-web, plausible-web, newrelic-browser: `path`/`referrer`/`country`/`device`, `browser`,
  `os`, then `views`, `visitors`, …), `mobile.*` and `errors.issues` bindings' `crashes` (play-vitals,
  sentry-mobile: `issue`, `type`, `cause`, `location`, `users`, `reports`, `last_version`,
  `last_seen`, `link`) and `signatures` (app-store-metrics: `issue`, `type`, `cause`, `weight` %,
  `build`). Columns are read from `columns`, never assumed. A single-query table keeps the
  source's order, a joined one is ranked by its first value column; the UI sorts by the headline
  measure, largest first (`tables/componentTables`). Errors per table as the queues route's.
  Each recipe reads a fixed window before the instant, not the console's range, so those pages
  turn the time range off and each card says its window (`componentTables#tableWindow`, from the
  recipe or, for a custom query, the source kind and the query's own `days` / NRQL `SINCE`):
  web tables (ga4-web, plausible-web, posthog-web, newrelic-browser) 7 days, Play 7 days, Sentry
  14 days, Datadog 10 minutes, New Relic APM 1 hour; any other says "the source's own recent
  window" and links `docs/data-sources.md#table-windows`.
- `GET /v1/components/{id}/traces?env=&since=&until=&min_duration_ms=&limit=` → `{component_id,
  environment, bound, data_source_id, traces: [{id, root_service, root_name, start, duration_ms,
  span_count, error}], error}` (`api.getComponentTraces(id, {env, since, until, minDurationMs,
  limit})`, `hooks/useOpsTraces#useComponentTraces`, 60 s): through the confirmed `traces.spans`
  binding; ≤ 7 days (`OPS_TRACES_MAX_WINDOW_MS`, the page cuts the range to its last 7 days and
  says so), `limit` 1–100 (the page asks 50). Unbound → `bound: false`; a binding read error is
  `error` (series codes), 200 either way; 400 `fields` for a bad window / limit.
- `GET /v1/operations/traces/{traceId}?env=&component_id=` → `{trace: {id, spans: [{id,
  parent_id?, service, name, kind?, start, duration_ms, status: unset|ok|error, status_message?,
  attributes}], truncated}, component_id, data_source_id}` (`api.getOperationsTrace`;
  `getComponentTrace` is the per-component twin). 1–32 hex digits; 404 not held, 422 `unbound`,
  502, 504. `useTraceView` asks with the component first and, on 422 `unbound`, again without it
  (every traces source of the environment), naming the component it was found through.

## Alert rules (migration 189)

A rule watches one catalog `signal` of a component environment (through its confirmed binding)
or a raw `query` on `data_source_id` — never both. Refusals: 400 `{"error", "fields"}` (codes
`required`, `invalid`, `invalid_option`, `too_long`; keys `name`, `component_id`,
`environment`, `signal`, `query`, `data_source_id`, `condition.op`, `condition.window_seconds`,
`condition.for_seconds`, `severity`, `channels`, `days`, `limit`), 404 an unknown rule, 422
`code: "unbound"` where a rule must be read and its signal has no confirmed binding.

- `AlertRule` = `{id, name, component_id, environment, signal, data_source_id, query, condition:
  {op: gt|lt|change_pct_gt|change_pct_lt|rising|no_data, threshold, for_seconds, window_seconds},
  severity, channels, open_incident, enabled, state: ok|pending|firing|no_data, state_since,
  last_value, last_evaluated_at, error_count, last_error, created_by: human|ai, created_at,
  updated_at}`. `created_by: ai` is a rule the release engineer's signal job proposed (saved
  disabled); the table and the panel badge it "AI". `error_count` / `last_error` (≤ 300 bytes)
  are the evaluations in a row whose read failed for a reason that says nothing about the value
  and the last such failure: the rule held its state through them, and past 10
  (`ALERT_READ_FAILURES_AS_NO_DATA`) the read counts as no data. While `error_count` > 0 the table
  puts a warning icon by the state (its title the count and error) and the panel a warning notice
  ("held its state for N evaluations; after 10 it reads as no data") with the last error
  (`alertRules#readFailures`); a working read or an edit zeroes both. `threshold` is always a number: the
  level for `gt`/`lt`, the floor for `rising` (above it and higher than one window earlier),
  a percent for the change ops (`last_value` is then that percent), unused by `no_data`. The
  server tests `pct > threshold` for `change_pct_gt` and `pct < threshold` for `change_pct_lt`;
  the editor words them "rises by more than X%" / "falls by more than X%", takes X as a size
  and sends −X for a fall.
  Quantile signals are read at p95, `web.*` at p75 (both in the series read, which answers
  p50/p75/p95/p99, so the rule panel charts either from it); several series → the worst. Defaults:
  environment production, severity medium, channels `[]` (no notification), enabled, window 300 s
  (60–86 400), for 0 (≤ 604 800). `channels` ⊆ `desktop, in_app, ios_push, slack, email,
  webhook`; `GET /v1/notification-channels` → `{channels: [{kind, available}]}`
  (`api.listNotificationChannels`) says which deliver here — the editor offers those, lists the
  rest as coming later, and keeps any the rule already names until cleared; a write naming one
  that does not deliver is refused with `channels: unavailable`, an unknown kind with
  `invalid_option`. With `open_incident` a firing ingests an issue (source
  `alert_rule`, payload `{rule_id, rule_name, component_id, …}`) and channels are unused.
- `GET /v1/alert-rules?component_id=&env=` → `{rules}` (`api.listAlertRules`; the console sends
  no `env` and filters itself, so a link to another environment's rule still finds it).
- `GET /v1/alert-rules/{id}` → Rule (`api.getAlertRule`, a `?rule=` the list lacks).
- `POST /v1/alert-rules` → 201 Rule; `PATCH /v1/alert-rules/{id}` → Rule (absent fields kept; the
  enabled switch sends `{enabled}` only); `DELETE /v1/alert-rules/{id}` → 204 (a firing rule is
  resolved first).
- `GET /v1/alert-rules/{id}/events?limit=` → `{events: [{at, from_state, to_state, value,
  incident_id}]}`, newest first (`api.listAlertRuleEvents`, limit 100).
- `POST /v1/alert-rules/backtest` a rule's fields + `days` (1–14) → `{fires: [{start, end, peak}],
  series: [{name, points}], step_seconds}` (`api.backtestAlertRule`, 60 s deadline): `end` null
  while still firing; `series[0]` is named after the signal (or `query`), a change rule adds
  `change_pct`. The editor sends it with `channels: []`; a rule's panel replays itself with it
  (back to the window's start, 1–14 days) to chart what the series read cannot answer — a
  change rule's percent change. A rule on a `live` signal shows its value, not a chart.
- `POST /v1/alert-rules/suggest {component_id, environment}` → `{rules: [Rule without id/state]}`,
  nothing saved (`api.suggestAlertRules`).
- Alert notifications link to `/operations/entity/<component id>/alerts?rule=<rule id>`; release
  ones (`rollback_suggested`, `release_rolled_back`) to `/operations/changes?release=<id>`; the
  proposal itself is the release's `rollback_proposal`. Every role's entity has an Alerts tab,
  so the alert link always opens.

## Operations: Errors inbox and Logs explorer

The console's two cross-component reads (`pages/ops/OpsErrorsInboxPage`, `OpsLogsPage` and the
entity Errors / Logs sub-pages). Shapes mirror `server/internal/domain/opsquery.go`
(`OpsErrors`, `OpsLogs`, `OpsUnavailable`); the server's `.ai/api-spec.md` is the contract. One
fan-out over every confirmed, bound environment of one kind; an environment that fails is listed
in `unavailable` and never fails the answer. `env` absent → `production`. `componentIds` goes out
as one comma list in `component_id` (`opsQueryString`). Both calls carry a longer deadline than
the 20 s read default (errors 120 s, logs 75 s): the server reads 4 environments at a time and
gives each 20 s.

- `GET /v1/operations/errors?env=&since=&component_id=&include_ignored=` → `{groups: OpsErrorGroup[], unavailable,
  truncated, ignored_count?}` (`api.listOpsErrors({env, since, componentIds, includeIgnored})`). Every group carries
  `definition` — `{id, name, category, severity, action}` of the active error definition it matches, or
  `null` (see "Error definitions and AI suggestions"); groups an `ignore` definition matches are left out
  unless `include_ignored=1`, and `ignored_count` (only when non-zero) says how many. `OpsErrorGroup` = the
  per-environment `RuntimeErrorGroup` plus `component_id`, `repository_id`, `environment_id`,
  `provider`, and for a group read through an `errors.issues` binding (Sentry) `data_source_id`,
  `provider: "sentry"` and the zero `environment_id` (`ZERO_UUID`; `errors/errorGroups#isBindingRow`:
  keyed by the source, no resource; its task goes through its component, below). A component
  that only a binding feeds (no connected environment) is read all the same, so the console-wide
  inbox and Logs explorer always read; "Nothing is connected" is shown only when the answer is
  empty and nothing in scope runs in the environment. `since` RFC3339, default 24 h ago, clamped server-side to 30 days back
  (`OPS_ERRORS_MAX_WINDOW_MS`; the inbox clamps too and says so). There is no `until`: a custom
  range that ends in the past still counts to now, and the inbox says that. Vercel and `per_branch`
  environments have no error surface and are skipped silently. Sorted `new` first, then
  `last_seen`, then `count`. `truncated`: more than 50 environments matched.
- `GET /v1/operations/logs?env=&since=&until=&component_id=&min_severity=&text=&limit=` →
  `{entries: OpsLogEntry[], unavailable, truncated}` (`api.listOpsLogs({env, since, until,
  componentIds, minSeverity, text, limit})`; `text` trimmed, empty left out). `OpsLogEntry` =
  `RuntimeLogEntry` plus `component_id`, `environment_id` (and `data_source_id` with the zero
  environment id for a line read through a `logs.lines` binding). `until` defaults to now, `since` to an
  hour before; limit default 200, max 500. Newest first. **Older page:** the same query with
  `until` = the oldest `timestamp` shown, passed as returned (full precision). `until` is
  inclusive, so the entries at that instant come back: `query/opsQuery#appendOlder` drops them as
  a multiset (identity = environment, timestamp, severity, message, request, trace, fields); the
  live tail does the same at the newest instant with `since` (`prependNewer`). `truncated`: the
  window holds more than was returned.
- More than 10 environments match with no `component_id` → 400 `{error: "too_many_environments",
  code, matched, max_environments}`. `ApiError.details` carries the whole JSON body;
  `opsTooManyEnvironments(e)` → `{matched, max}` or null. The explorer then asks for entities
  (none preselected).
- `unavailable[]` = `{component_id, environment_id, data_source_id?, code, message}` (a binding
  read names its source, linked to `/operations/sources?source=`), `code` ∈ `not_connected`
  (link: the repository's Deploy & Runtime tab), `cloud_auth` (link: Settings → Integrations),
  `provider_error` (the server's message is shown), `timeout` (Refresh retries; never cached).
- A group becomes a board task through the per-environment `POST
  /v1/environments/{environment_id}/errors/task` (`api.createErrorTask`), with the group's
  `RuntimeErrorGroup` fields only (`errors/errorGroups#runtimeGroup`). A binding group (a
  `data_source_id`, no environment) goes through `POST /v1/components/{component_id}/errors/task`
  (`api.createBoundErrorTask`) with `BoundErrorGroup` = `{data_source_id, environment?,
  fingerprint, message, count, first_seen, last_seen, sample?, source?, new?, external_url?}` —
  the console's environment (`production` when absent; `errors/errorGroups#boundGroup`) → 201
  `BoardTask`; 400 a malformed `data_source_id` or unknown `environment`, 404 an unknown
  component or data source. `canCreateTask` is false only for a binding row with no source.

## Error definitions and AI suggestions (migration 191)

What one kind of runtime error means and what it sets off, the release engineer's suggestion jobs,
and a component's observability readiness. Shapes mirror the server's `domain/error_definition.go`,
`ai_job.go`, `observability_readiness.go`; its `.ai/api-spec.md` section of the same name is the
contract. Refusals: 400 `{"error", "fields"}` (`required`, `invalid`, `invalid_option`,
`too_long`, `not_permitted`; keys `name`, `repository_id`, `component_id`, `match`,
`match.fingerprint|message_regex|exception_type|endpoint|status|attributes[.<key>]`, `category`,
`severity`, `action`, `alert_threshold[.count|.window_seconds]`, `rationale`, `evidence`; the
enable route `goals`, `target`, `otlp_endpoint`), 404 an unknown id, 409 `code: "not_suggested"`
(`isNotSuggestedError`), 409 `code: "too_many_definitions"` on create — the repository already
holds 200 active and suggested definitions (`isTooManyDefinitionsError`; the editor words it
from `errorDefinitions.errors.too_many_definitions`), 409 `code: "no_release_engineer"` and 503
`code: "unavailable"` (`aiJobRefusal(e)`). A proposal past the 200 is rejected with `fields:
{definitions: too_long}`; a `fields` key the form has no input for is worded from
`errorDefinitions.errors.fields.<key>.<code>` when there is one.

- `ErrorDefinition` = `{id, repository_id, component_id|null, name, match: {fingerprint?,
  message_regex?, exception_type?, endpoint?, status?, attributes?}, category:
  bug|expected|dependency|infrastructure|user_error, severity, action: none|ignore|alert|incident|task,
  alert_threshold: {count, window_seconds}|null, source: human|ai|code, status:
  active|suggested|dismissed, rationale, evidence[], task_id|null, firing_since|null, created_at,
  updated_at}`. Every set match field must hold; `message_regex` is RE2 (≤ 512). A threshold only
  on `alert` (default 10 in 3600 s) and `incident` (default 1 in 3600 s); count 1–1 000 000, window
  60–604 800 s.
- `GET /v1/error-definitions?repository_id=&component_id=&status=` → `{definitions}`, newest first
  (`api.listErrorDefinitions`; the Definitions page reads every status at once and splits them
  itself). `component_id` also answers the repository-wide ones.
- `POST /v1/error-definitions` → 201 (`source: human`, `status: active`); `PATCH
  /v1/error-definitions/{id}` (absent keeps, `component_id: ""` repository-wide, `alert_threshold:
  null` clears, `match` replaces); `DELETE …/{id}` → 204; `POST …/{id}/accept` / `…/dismiss` → the
  definition (`api.create|update|delete|accept|dismissErrorDefinition`). The editor sends every
  field it holds on a PATCH and `alert_threshold: null` once the action takes none.
- `POST /v1/error-definitions/suggest {repository_id, component_id?, environment?, mode?:
  errors|code}` → 202 `{job_id, job}` (`api.suggestErrorDefinitions`); `POST
  /v1/components/{id}/signals/ai-suggest?env=` → 202 `{job_id, job}`
  (`api.suggestComponentSignalsAI`); a running job of the same kind and scope is answered instead
  of a new one. `GET /v1/ai-jobs/{id}` → `AIJob` = `{id, kind: define_errors|error_catalog|map_signals,
  repository_id, component_id, environment, status: running|done|failed, session_id, result_summary,
  error, created: [{kind: error_definition|signal_binding|alert_rule, id, name, rationale?}],
  created_at, started_at|null, updated_at, finished_at}` (`api.getAIJob`, read every 3 s while
  running by `hooks/useAIJob`). `started_at` is null while the job waits for one of the 2 slots
  (the card says "Waiting for …"). A job is never parked on a usage limit: it fails with the
  limit's notice in `error`, which the card shows as written. A failed job that asked a question
  names its chat in `session_id`; the UI reads `GET /v1/sessions/{id}` for the agent and opens
  `/agents/<agent>/chat/<session>`.
- `GET /v1/components/{id}/observability?env=` → `{component_id, environment, role, provider,
  signals: [{signal, status, golden}], instrumentation: {otel, sentry, datadog, prometheus, posthog,
  crashlytics, newrelic, web_vitals}, suggestions: [{goal, code}]}` (`api.getComponentObservability`);
  codes `golden_unbound|golden_partly_unbound|no_tracing_sdk|no_log_source|no_rum|no_crash_sdk|queues_unbound`,
  worded under `operations.observability.codes` (an unknown one shown as sent).
- `POST /v1/components/{id}/observability/enable {environment?, goals: [metrics|traces|logs|rum|crash|queues],
  target: own_cloud|self_hosted|otlp_endpoint, otlp_endpoint?}` → 201 `{task_id, task_key}`
  (`api.enableComponentObservability`); the dialog links `/board?task=<task_id>`.

## Store operations

- `PUT /v1/store/credentials/{provider}` — save+validate a store console credential (`provider`:
  `asc` or `google_play`). Body `{"data": {"key_id", "issuer_id", "p8"}}` for `asc`, or
  `{"data": {"service_account_json"}}` for `google_play`. Validated against the console
  (`ValidateAuth`) before anything is persisted; 204 on success, 400 when the input itself is
  invalid (unknown provider, or the console rejects the credential), 500 on a backend/config
  failure (e.g. the secrets cipher isn't configured).
- `GET /v1/store/credentials` — `[{provider, configured, updated_at}]`, one row per known
  provider (`asc`, `google_play`) even when never saved (`configured:false`, zero
  `updated_at`) — never the payload.
- `DELETE /v1/store/credentials/{provider}` — 204; 400 on an unknown provider, same
  validation as the PUT.
- `GET /v1/repositories/{id}/store/apps` — `[]domain.MobileStoreApp`, the repo's per-platform
  store lifecycle rows.
- `POST /v1/repositories/{id}/store/apps/{platform}/verify` — re-run `VerifyOnboarding` against
  the store API right now (the "I did the console step, check it" button) instead of waiting
  for the next monitor sweep; returns the resulting row.
- `GET /v1/store/credentials/{provider}/apps` (`api.listStoreCredentialApps`) — the picker's
  source: `{listing_available, apps: StoreAppRef[]}`. `listing_available:false` is a normal
  200, never a 5xx — Play has no listing endpoint at all, only the separate Reporting API,
  which a service account may not reach; the UI falls back to a manual identifier field.
- `PUT /v1/repositories/{id}/store/apps/{platform}/link` (`api.linkStoreApp`) — body
  `{identifier, store_app_id, name}`, binds the repo/platform to one picked app; returns the
  updated `MobileStoreApp`.
- `GET /v1/repositories/{id}/store/apps/{platform}/tracks` (`api.storeAppTracks`) — reads the
  three channels live and refreshes the row's cache; returns `StoreTracks`.
- `POST /v1/repositories/{id}/store/apps/{platform}/promote` (`api.promoteStoreChannel`) — body
  `{from, to, confirm, user_fraction?}`, one channel forward at a time (internal→external→production);
  `to=production` needs `confirm`; Android into production starts a staged rollout at
  `user_fraction` ∈ (0, 1] (left out: everyone; 400 outside it); 409 when the app isn't ready
  for the move.
- `POST /v1/repositories/{id}/store/apps/ios/submit` · `…/ios/release` (`api.submitIOS` /
  `api.releaseIOS`) — `{confirm}`. Submit also sets `review_state` waiting so the monitor
  follows the review. The console gates both on the production track just read: submit a
  `draft` pending version, release an `approved` one (App Store's `PENDING_DEVELOPER_RELEASE`).
- `POST /v1/repositories/{id}/store/apps/android/rollout` (`api.setAndroidRollout`) —
  `{user_fraction, confirm?}`, (0, 1]; 0 is refused (Play reads it as completed); 1
  completes the rollout and needs `confirm`.
- `POST /v1/repositories/{id}/store/apps/{platform}/build` (`api.startStoreBuild`) — body
  `{engine?}` (`auto|github_actions|local`, defaults to the repo's `release_engine`); 409 when
  neither engine can run it (`domain.ErrNoReleaseEngine`) — the task card is parked on
  `human_decision`, not retried.

Mobile release now runs through a pipeline-generated `scripts/mobile-release.sh` (one script,
a thin workflow calls it) instead of the four deleted platform deploy templates
(`ios-app-store`/`android-google-play`/`flutter-app-store`/`flutter-google-play`) and
`mobile-qa-build`; publishing is store-link + app-pick above, mobile QA is the repo's own
`local_run` doc (`scripts/dev.sh`).

## Verification settings & environment inventory

- `PUT /v1/repositories/{id}/test-strategy` — `{test_strategy: local|stage|per_step}`.
  `local` runs workspace tests only, `stage` (default) deploys to staging when a task
  enters ready_for_qa, `per_step` also deploys at code_review.
- `GET /v1/repositories/{id}/env-inventory` — variable **names** declared by the repo's
  `.env.example`-style files (root + two levels for monorepos; real `.env` files are never
  read) plus the deploy targets, so "what does this need and where does it answer" is one
  call. Deploy targets carry `base_url` (the environment's DNS entry) next to `health_url`.

## Project model

Replaced the old repository profile, in Phase 1: instead of one agent-written
markdown brief, a repository now has a structured model — components, checks,
links, resources — built by a deterministic scan. Agents fetch project facts
through tools themselves rather than reading a server-maintained note.
JSON shapes are the Go types' JSON tags exactly: `server/internal/domain/project_model.go`
(Component, ComponentCheck, ComponentLink, SystemResource,
ProjectScan, `Fact<T>`, enums), `scan_result.go` (ScanResult, inside
`ProjectScan.result` only), `project_model_requests.go` (patch/request bodies,
RepositoryModel, ProjectsOverview, ProjectDetail, ReviewItem, summaries),
`repository.go` (Repository, RepositoryDocs).

`Fact<T>`: `{ detected?: T, override?: T, confidence?: "exact"|"high"|"medium"|"low", evidence?: [{path, line?, note?}] }`.
Effective value = `override ?? detected`; "edited by you" = override present;
reverting to detected means sending `null` for that field in a PATCH.
`Patch<T>` in request bodies: field absent = leave, `null` = clear the
override, a value = set it.

Errors: `{ "error": "message" }` with 400 (bad input), 404 (unknown id), 409
(a scan is already running — body still carries `{scan}`), 500.

- `GET/POST /v1/projects`, `GET/PATCH/DELETE /v1/projects/{id}`,
  `PUT /v1/repositories/{id}/projects` (`{project_ids: []}`) — unchanged, basic
  project CRUD and repo↔project membership.
- `GET /v1/projects/overview` → `{ projects: ProjectOverview[], unassigned: RepositorySummary[] }`
  — the projects hub's one call. `GET /v1/projects/{id}/overview` → the same
  `ProjectOverview` plus `review: ReviewItem[]` across its repositories.
  `ProjectOverview.type` (`"empty"|"single_repo"|"monorepo"|"multi_repo"`) is
  computed; `cross_projects`/`cross_links`/`shared_resources` are empty for an
  independent project.
- `GET /v1/repositories/{id}/model` → `RepositoryModel`: `{ repository,
  shape: "single"|"monorepo", components, checks, links (outgoing),
  incoming_links, resources, linked_components (display info for other
  repositories' components a link points at), review, latest_scan?,
  findings? }`. `findings` is every code-health finding of the repository, any
  status (absent from a server that predates them).
- `POST /v1/repositories/{id}/scans` → 202 `{ scan }` (409 while one is
  already running). `GET /v1/repositories/{id}/scans/latest` → `{ scan:
  ProjectScan | null }` and `GET /v1/scans/{scanId}` → `{ scan }` (neither
  carries `result`). `ProjectScan.events[]`: `{stage, done, summary?, at}`;
  stages in order: clone, inventory, shape, components, stack, checks, links,
  deploy, findings, match. Import (`POST /v1/repositories/import|open`, `POST
  /v1/repositories`) now starts a scan instead of the old profile refresh —
  poll `GET /v1/repositories/{id}/scans/latest` every 1s until `status` is
  `succeeded`/`failed`. The add flow gives up client-side (the scan keeps
  running on the server) when `scan` is still `null` after 20s or the scan is
  still going after 5 min.
- Edits: `POST /v1/repositories/{id}/components` (`NewComponentRequest
  {path, name?, role}`) → 201; `PATCH /v1/components/{id}` (`ComponentPatch
  {name?, role?, commands?: {<purpose>: string|null}, gates?, docs?, status?,
  reviewed?}` — `reviewed: true` acknowledges a component a later scan found
  on its own, clearing `Component.needs_review`).
  `POST /v1/components/{id}/checks` (`NewCheckRequest {name, purpose,
  local_commands:[{dir, argv}], gate}`) → 201; `PATCH`/`DELETE
  /v1/checks/{id}` (manual checks only — a CI-sourced check 400s on DELETE;
  dismiss it instead via the PATCH `status`; `CheckPatch` also takes
  `reviewed?`, clearing `ComponentCheck.needs_review` the same way). `POST
  /v1/links`
  (`NewLinkRequest {from_component_id, to_component_id? | to_resource?:
  {kind, vendor?, name}, protocol, detail?}`) → 201; `PATCH`/`DELETE
  /v1/links/{id}` (same manual-only rule as checks; retargeting a suggested
  link with `PATCH` confirms it; `LinkPatch` also takes `to_resource_id`, to
  point a link at an existing `SystemResource` instead of typing a new one).
  The "add component" folder picker reuses
  the existing `GET /v1/repositories/{id}/directories?path=`.
- **Code-health findings** (migration 185): `ComponentFinding {id,
  component_id? (absent = repository-wide), rule, category, severity:
  "high"|"medium"|"low", occurrences, evidence: SourceEvidence[], status:
  "open"|"accepted"|"false_positive"|"resolved", status_reason?, task_id?,
  task?: {id, key, title, column}, resolved_at?}`. `rule` keys
  `findings.rules.<rule>.title|description` in every locale. `PATCH
  /v1/findings/{id}` (`{status?: "open"|"accepted"|"false_positive",
  reason?}`) → the finding; accepted and false-positive findings stay closed
  on every later scan, resolved is the scan's to set (400). `POST
  /v1/repositories/{id}/findings/task` (`{finding_ids, title, notes?,
  task_type?, priority?}`, open findings only, ≤50) → 201 `{task: BoardTask,
  findings}`; the server writes the task's description for the agent.
- **Resource unification** (merging duplicate `SystemResource`s a scan split,
  e.g. "Database" + "PostgreSQL" from the same connection string):
  `SystemResource` gains `name_locked: boolean` (true once a person renames
  it; a later scan no longer overwrites the name). `GET /v1/resources` →
  `{resources: WorkspaceResource[]}` — every resource in the workspace with
  ≥1 non-dismissed link, sorted by kind then name:
  `WorkspaceResource {resource: SystemResource, users: ResourceUser[],
  projects: ProjectRef[], link_count: number}`,
  `ResourceUser {repository_id, repository_name, project_ids: string[],
  component_id, component_path}`. `PATCH /v1/resources/{id}`
  (`{name: string}`) → `SystemResource`, renames it and sets `name_locked`.
  `POST /v1/resources/{id}/merge` (`{into_resource_id: string}`) →
  `SystemResource` — moves every link of `id` onto `into_resource_id` and
  deletes `id`; future scans keep resolving `id`'s signals to the target.
  `POST /v1/resources/{id}/split` (`{link_ids: string[]}`) → 201
  `SystemResource` — moves only those links (which must currently point at
  `id`) onto a fresh copy of it, confirmed.
- **Removed, the UI must not call them:** `GET /v1/repositories/{id}/profile`,
  `POST /v1/repositories/{id}/profile/refresh`,
  `/v1/repositories/{id}/dependencies*`, `GET /v1/projects/{id}/dependencies`,
  `GET`/`PUT /v1/repositories/{id}/pipeline/config`. Phase 2 additionally removed
  `/v1/settings/vercel*`, `/v1/vercel/*`, `/v1/repositories/{id}/vercel/project`,
  `/v1/gcloud/*`, `/v1/repositories/{id}/gcloud/resource` and
  `/v1/repositories/{id}/hosting/*` — see "Cloud accounts & environments (Phase 2)".
  Deploy targets, store, incidents, deploy ops,
  `POST /v1/repositories/{id}/pipeline/setup-task`, docs tasks, index, local
  preview, lifecycle gates and test strategy are unchanged.

## Maps & review (Phase 3)

JSON shapes are `server/internal/domain/project_map.go`'s Go tags exactly
(ProjectMap, MapNode, MapEdge, WorkspaceMap, WorkspaceMapProject,
WorkspaceMapRepository, WorkspaceMapEdge, WorkspaceSharedResource, MapTier),
plus the Phase 1/2 types above.

- `GET /v1/projects/map` → `WorkspaceMap` — registered **before**
  `/v1/projects/{projectId}`, so `"map"` is never read back as a project id.
  Every project with its repositories and component summaries; `edges` exist
  only between projects that actually link (aggregated per ordered project
  pair); `shared_resources` only for a resource linked from ≥2 projects.
  Independent projects appear with no edges — `projects/map/WorkspaceMapView`.
- `GET /v1/projects/{projectId}/map` → `ProjectMap` — `nodes` are every active
  component of the project's repositories (tier by role; libraries get tier
  `"library"`), every resource they link to (tier `"data"`/`"external"`,
  `shared_with` = the other projects linking it), plus FOREIGN component
  nodes (`foreign: true`) for components of other projects on either end of a
  cross-project link; `edges` are links (confirmed + suggested; dismissed
  excluded) with `cross_project` set when one end is foreign. Node ids:
  `c:<componentId>` / `r:<resourceId>`. Health/provider come from the
  component's production environment. Drives `projects/map/ProjectArchitectureMap`,
  the project page's Architecture tab (default the moment the project has a
  repository).
- Review kinds added to `ReviewItem.kind`: `"component"` (a component a later
  scan found — `Component.needs_review`) and `"check"` (a REQUIRED check a
  later scan added — `ComponentCheck.needs_review`). Acknowledge with `PATCH
  /v1/components/{id} {"reviewed": true}` / `PATCH /v1/checks/{id}
  {"reviewed": true}`; dismissing still uses the existing `status:
  "dismissed"` — see `projects/model/ReviewList`.
- `ComponentLink.target_host` / `target_port`: what an unresolved URL pointed
  at. When an environment is later bound whose URL host/domain equals it, the
  link is re-matched to that component automatically (exact match →
  confirmed, `auto_confirmed`). Display-only on the UI side; nothing here
  writes these fields.
- `EnvironmentRuntime.unavailable_code`: `"not_connected" | "cloud_auth" |
  "provider_error"` — `RuntimePanel` reads this to decide Reconnect
  (`cloud_auth`) vs Connect (`not_connected`), never the `unavailable` message
  text.

## Design systems

JSON shapes are `server/internal/domain/design_system.go` and
`application/designsystem`'s view structs (Go tags exactly); `api.ts` mirrors
them as `DesignSystemVersion`, `DesignTaskRef`, `ProjectDesignSystemView`,
`RepositoryDesignSystemView`, `EffectiveDesignSystem`,
`DesignSystemGenerateResult`. One **base** per project (`scope: "project"`);
a repository may add a **layer** (`scope: "repository"`) that adds/overrides
tokens, each layer with a `rationale`. `tokens` is a DTCG tree (groups are
objects, a token is `{$value, $type?}`, aliases are `"{color.primary}"`).
Versions are proposed by a `design` task (key prefix `D`, run by the
`ui-designer` agent) and approved by approving that task in `analiz_review`
on the analysis review page — the `design` workflow's `done` stage has the
`approve_design_system_on_enter` behaviour, which approves every version the
task proposed and supersedes the one each replaces.

- `GET /v1/projects/{projectId}/design-system` → `ProjectDesignSystemView
  {project, current?, pending[], versions[], repositories[{id,name,kind,layer?,pending_layer,builds_on_this_project,ambiguous}], request?}`
  — `current` is the approved base, `pending` the `in_review` proposals,
  `versions` every version newest first, `request` the latest design task the
  tab opened (`{id, repository_id, key, title, column, open}`).
- `POST /v1/projects/{projectId}/design-system/generate` `{notes?}` → `201
  {task: BoardTask, created: true}`, or `200 {task, created: false}` when a
  design task for the project is already open; `409` when the project has no
  repository (the UI says so and links to `/projects/new?project=<id>`).
- `GET /v1/repositories/{id}/design-system` → `RepositoryDesignSystemView
  {repository_id, repository_name, repository_kind, effective:{repository_id, project?, base?, layer?, tokens, ambiguous?}, base_project_id?, project_choices[{project, base_version?}], pending_layers[], layer_versions[], overrides[], lint[], request?}`
  — `effective.tokens` is the base merged with the layer; `overrides` lists
  the token paths the layer overrides; `ambiguous` is true while the
  repository belongs to several projects with a base and none was chosen;
  `lint` checks the merged tokens.
- `POST /v1/repositories/{id}/design-system/generate` `{notes?}` → same shape
  as the project generate.
- `PUT /v1/repositories/{id}/design-system/base-project` `{project_id: string | null}`
  → `RepositoryDesignSystemView`; `null` goes back to the automatic choice.
- `GET /v1/design-systems/{id}` → `DesignSystemVersion`.
- `GET /v1/repositories/{id}/design-system/files` → `{files: [{path, content}]}` —
  `DESIGN.md`, `design/tokens.json`, `design/tokens.css` and (when there is an
  inventory) `design/INVENTORY.md`, rendered from the effective version; an
  empty list when the repository follows no design system (`DesignSystemFile`).
- `GET /v1/design-files/{scope}/{id}` (`scope`: `task` | `project` | `repository`) →
  `DesignFileManifest {path, exists, installed, name?, pages, modified?, error?}`;
  `GET …/pages/{pageId}/preview` → PNG (fetched as a blob, `api.fetchDesignFilePreview`);
  `POST …/open` and `POST …/reveal` → 204. `FigCraftFileCard` renders them on a
  design task's drawer, its review page, the designs a task builds on and the
  Design System tabs, and renders nothing until the file exists.
- `GET /v1/repositories/{id}/tasks/{taskId}/design` → `TaskDesign
  {references: [{task_id, key, title, task_type: "design", column, repository_id, documents: TaskDocument[]}], design_system?: {project_id?, project_name?, base_version?, layer_version?, ambiguous?}}`
  — the approved design tasks this task derives from or is blocked by, with
  their documents (the same ones every run on the task receives in its
  prompt), and a summary of the design system its repository follows (absent
  when there is none). Their screenshots are read separately with
  `GET /v1/repositories/{repository_id}/tasks/{task_id}/attachments`.

**Lint.** Every `DesignSystemVersion` (in both views and `GET
/v1/design-systems/{id}`) carries `lint?: DesignLintFinding[]`, computed on
read and omitted when empty; `RepositoryDesignSystemView.lint` is always
present. A finding is codes and values only — `{code, severity: "error" |
"warning", path?, related_path?, value?, ratio?}` with `code` one of
`unresolved_alias` (`value` = the alias), `invalid_color` (`value`),
`contrast_below_aa` (`path` + `related_path`, `ratio` vs AA's 4.5),
`empty_group` (`path`) and `missing_section` (`value` = the DESIGN.md section,
e.g. "Do's and Don'ts"; project bases only). The UI words them
(`lib/designLint.ts`).

**Design documents.** A design task's documents follow a title convention the
UI reads (`lib/design-system.ts`): `design: <feature>` (HTML, one canvas
holding every screen and variant; the older `design: <screen> · <variant>`, one
per variant, still reads), `handoff: <screen>` (markdown), `design system: <name> v<N>`
(HTML), `design review: <screen>` (HTML). Choosing a variant on the review page
posts a human task comment through `POST …/tasks/{taskId}/comments` with the
exact text `Chosen variant: <document title>` — an English marker the designer
agent looks for; the newest such comment is the current choice.

Read through `hooks/useDesignSystem` (`useProjectDesignSystem`,
`useRepositoryDesignSystem`: per-id cache-then-refresh, re-polled every 10s
while `request.open`). Every version carries `source_task_id`,
`source_task_key` and `source_task_repository_id` (read from the source task);
the last addresses the task's review page
(`/repositories/{source_task_repository_id}/tasks/{source_task_id}/analysis`).
Only when it is absent (an older server, a deleted task) does
`projects/designsystem/DesignTaskLink` fall back to `/board?task=<id>`, resolving
the repository with `GET /v1/tasks/lookup?key=` on a plain click.

## Embedding map (UMAP source data)

The browser runs UMAP (umap-js); the backend's job is to pick the right chunk
embeddings, L2-normalize them, and reduce them to a manageable number of
dimensions before they cross the wire. A raw 3072-float embedding × 2000 chunks
is ~25 MB of JSON; the same points at 50 dimensions are ~400 KB.

- `GET /v1/embedding-map/sources` — what can be visualized, so the UI can build
  its selectors.

  ```json
  {
    "files": {"available": true, "chunk_count": 412, "document_count": 7},
    "repositories": [
      {"id": "uuid", "name": "local-llm", "branch": "main", "index_id": "uuid",
       "chunk_count": 8321, "file_count": 640, "indexed_at": "2026-08-05T10:00:00Z"}
    ]
  }
  ```

  Only repositories with a workspace index holding at least one chunk appear. A
  repository indexed on several branches contributes **one** row, picked
  deterministically: most chunks, ties to the most recently indexed, then index
  id. `indexed_at` is `null` for an index that never completed.

- `GET /v1/embedding-map?source=files|code&repository_id=&limit=&dims=` — the
  projection itself.

  - `source` is required; anything other than `files`/`code` is `400`.
  - `repository_id` is required (and must be a uuid) when `source=code`, else
    `400`. Ignored for `files`.
  - `limit` defaults to 2000, `dims` to 50. Out-of-range values are **clamped**
    (limit 100…5000, dims 2…128), never rejected — they are viewer controls.
  - `dims` is additionally capped by the source's own embedding width — a
    64-wide embedding answers `dims=128` with `"dimensions": 64`. The response's
    `dimensions` field is authoritative; never assume it equals what was asked.

  ```json
  {
    "source": "code",
    "repository_id": "uuid-or-empty-string",
    "branch": "main",
    "dimensions": 50,
    "total": 8321,
    "sampled": 2000,
    "truncated": true,
    "points": [
      {"id": "uuid", "group_id": "uuid-or-path", "group_label": "src/api.ts",
       "chunk_index": 0, "snippet": "first ~200 chars, whitespace-collapsed",
       "language": "typescript", "symbol": "fetchTasks", "vector": [0.12, -0.4]}
    ]
  }
  ```

  `vector` is exactly `dimensions` long on every point. For `source=files`,
  `group_id` is the `files.id` and `group_label` the filename; for
  `source=code`, both are the repository-relative file path, `chunk_index` is a
  0-based ordinal within that file (start line, then id), and `language` /
  `symbol` carry the chunk's tree-sitter metadata (empty string when unknown).

  `total` is what is stored, `sampled` is what came back. When `total > limit`
  the rows are sampled **evenly** over a stable ordering — every point is a
  step of `floor(rn·limit/total)` over `(path, start_line, id)` — not the first
  N, which would show only the alphabetically-first files. The sample is stable:
  the same request returns the same points. `sampled` can also fall below the
  sampled row count when a stored embedding is unusable (zero, NaN/Inf, or of a
  different width than its neighbours after an embedding-provider switch); such
  rows are dropped rather than plotted at the origin.

  An empty source is `200` with `"points": []` and `"total": 0`, not an error —
  including `source=code` for a repository that has never been indexed.

- `POST /v1/embedding-map/locate` — where code-search hits sit on the map.
  Body `{ "repository_id", "anchor_ids": string[] (≤ 5000), "chunk_ids": string[] (≤ 50) }`;
  `anchor_ids` are the ids of the points the map currently shows, `chunk_ids`
  the ids code search returned. Answers `200 { "locations": [{ "chunk_id",
  "anchor_id", "similarity" }] }`: each chunk's most similar anchor, in request
  order, unknown ids omitted; a chunk that is itself an anchor maps to itself.
  The UI draws numbered rings at the anchors' positions.

Reduction is PCA computed in-process (`application/embedmap`): L2-normalize,
mean-center, then block power iteration with Gram-Schmidt deflation against the
covariance action `Xᵀ(Xv)` — the d×d covariance matrix is never materialized.
It is deterministic down to the last bit, including the parallel decomposition,
so a client may cache a projection and diff it against a later one.

## TaskTrooper Telemetry (Settings → TaskTrooper Telemetry, Operations → Telemetry)

The app server holds the address and API key of a TaskTrooper Telemetry server and relays reads to it; the key never
reaches this bundle.

- `GET /v1/telemetry/settings` → `{ base_url, configured }` (never the key).
- `PUT /v1/telemetry/settings` `{ base_url, api_key? }` → the same shape; `api_key` omitted keeps the stored key, `""` clears it.
- `POST /v1/telemetry/settings/test` → `{ ok, error? }`.
- `GET /v1/telemetry/status` → `{ configured, reachable }`; the screens' gate (`TelemetryGate`) reads it.
- `GET /v1/telemetry/proxy/<path>?<query>` → the product's own `GET /api/v1/<path>` as JSON (`api.telemetryGet(path, query)`).
  Read-only. `409 { code: "telemetry_not_configured" }` when unset (the screen falls back to the connect guidance),
  `502 { code: "telemetry_unreachable", error }` when the product does not answer.

The paths the screens read (below `/api/v1`): `services`, `services/{name}` (+ `/series`, `/endpoints`, `/dependencies`,
`/deploys`, `/endpoints/{id}` (+ `/series`, `/rca`)), `environments`, `traces`, `traces/{id}`, `logs`, `logs/series`,
`errors`, `errors/{fingerprint}`, `incidents`, `incidents/{id}/events`, `monitors`, `deploys`, `kpis`. The second wave adds `overview/series`, `service-map`, `infra/hosts` (+ `/{host}`), `infra/k8s/clusters` (+ `/{cluster}`), `infra/k8s/workloads`, `infra/k8s/pods` (+ `/{uid}`), `infra/k8s/events`, `infra/databases` (+ `/{id}/queries`), `infra/clusters`, `infra/clusters/{id}/groups/{group}/lag`, `infra/groups`, `infra/topics`, `serverless/summary`, `serverless/functions` (+ `/{id}`), `apps/{app}/summary|series|pages|sessions|errors|app-starts`, `replays` (+ `/{sessionId}`), `profiles/types|top|flamegraph|series`, `ai/overview`, `ai/calls`, `loadtests/scenarios`, `loadtests/runs` (+ `/{id}`, `/{id}/series`). Every root is already in the server allowlist; nothing here writes. The product answers only the
windows `15m 30m 1h 6h 24h 7d`: the console's picks round up (`lib/telemetryHub#telemetryRange`).

## Audience research (Audience screen)

Synthetic personas written from a project's brief, studies that ask them the same questions, reports, and 1:1 conversations. Every
model call runs on the user's own agent runtime through the app server; the full route table is in `server/.ai/api-spec.md`
("Audience research"). The bundle reads: `api.audienceRuntime` (`{ ready, agent?, provider? }`), `api.audiences` /
`api.audience(id)` (detail with `personas`, `studies`, `build_calls`), `api.audienceStudies` / `api.audienceStudy(id)` (detail with
`report`, `answers[]`, `follow_ups[]`, `running`), and the actions `createAudience`, `updateAudience`, `buildAudience`,
`planAudienceStudy`, `startAudienceStudy`, `cancelAudienceStudy`, `askAudienceResearch`, `askAudienceEveryone`,
`followUpAudiencePersona`, `audienceThread`, `sendAudienceMessage`. Errors with `type: "audience_no_runtime"` show the
connect-an-agent guidance. A build and a study are asynchronous: the pages poll every 3-4 s while one is `building`, `running` or
`synthesizing`, and for 3 minutes after a question to everyone.

## Repository setup checklist

`api.getRepositoryReadiness(id)` → the checklist behind the setup line (`ReadinessCard`) on the repository page's Overview tab
(`components/projects/repository/ReadinessCard`); `api.runReadinessStep(id, step, approve)`,
`api.runReadinessAll(id, approveTasks)`, `api.setReadinessStepSkipped(id, step, skipped)` and
`api.setReadinessDismissed(id, dismissed)` act on it. Contract and statuses: `server/.ai/api-spec.md`
("Repository setup checklist"). The `toolchain` step is `unknown` from the server and resolved in the app
from the desktop shell's toolchain report (`lib/readiness.ts`).
