# Tool Reference

## Built-in Tools

### `run_terminal`

Executes a shell command and returns combined stdout/stderr.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `command` | string | yes | Shell command to run via `sh -c` |
| `working_dir` | string | no | Override working directory for this call |

A non-zero exit produces `isError: true` (with the exit status and the output as content), as do timeouts, sandbox rejections and invalid arguments. It used to be reported as a success, which hid every failing command from the agent loop's error-streak guard and from the run's tool stats.

A `sed -n '<from>,<to>p'` read of fewer than 200 lines gets a line appended to its output pointing at `read_file`: paging a file through a small shell window costs one agent turn per window.

### `read_file`

Reads a workspace file with line numbers. Registered unconditionally (no semantic index required), confined to the workspace root, and part of `CodeExplorationTools` — so every tool-scoped agent has it, including on unindexed repositories. `domain.RestrictCodeToolsForVerification` takes it back out of QA's policy in `in_qa`/`ready_for_qa`, and out of the whole `CodeExplorationTools` set in `human_uat`, where nobody reads code.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `path` | string | yes | File path relative to the workspace root |
| `offset` | integer | no | First line to return, 1-based (default 1) |
| `limit` | integer | no | Lines to return (default and maximum 800) |

Output is `path — lines A-B of N`, the numbered lines, then either `[end of file]` or the offset to continue from. One call is capped at 12,000 characters — below `tools.max_tool_output_chars` (16,000), so the loop never cuts the middle out of a listing. Directories, binary content and files over 20 MB are refused with the alternative named.

Exists because the deployment had no read tool: agents read source with `run_terminal: sed -n '630,640p'` and slid the window ten lines at a time, spending sixty of eighty iterations scrolling.

### Workspace write tools

`write_file`, `edit_file`, `edit_lines`, `delete_file`, `move_file` — everything an agent does to a file, without the shell. Registered unconditionally, confined to the workspace root, and `.git` plus the root itself are refused outright. They are **not** in `CodeExplorationTools`; they ride with `run_terminal` in `workspaceToolAllowPatterns` and `roleShellTools`, so an agent kept away from the shell does not get them (migration 090 grants them to every agent whose policy already carries `run_terminal`).

Every result states what changed — the count, the line numbers, the region as it now reads — so a run never has to spend a second turn grepping to confirm an edit landed.

| Tool | Parameters | Notes |
|---|---|---|
| `edit_file` | `path`, `old_string`, `new_string`, `replace_all` | Refuses an ambiguous match unless `replace_all`; refuses a no-op; preserves the file mode. Returns `N occurrences replaced at line a, b, c`. |
| `edit_lines` | `path`, `mode` (`replace`/`insert_after`/`delete`), `start_line`, `end_line`, `text` | Takes the line numbers `read_file` prints. `insert_after: 0` inserts at the top. Returns the changed region with its new numbering. |
| `write_file` | `path`, `content` | Creates parent directories, adds a trailing newline, preserves an existing file's mode. For a new file or a whole rewrite. |
| `delete_file` | `path`, `recursive` | A non-empty directory needs `recursive: true`. |
| `move_file` | `from`, `to`, `overwrite` | Rename or move; creates missing parents; refuses to clobber without `overwrite`. Says that imports of the old path are not updated. |

They exist because `run_terminal` was the only writer: a change meant `sed -i` (one file, one pattern, per turn, silent about what it matched) and a new file meant a heredoc, which allowlist mode rejects for containing a backtick or `$(`.

### `fetch_url`

Fetches a URL over HTTP GET.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `url` | string | yes | Must start with `http://` or `https://` |

For `text/html` responses, visible text is extracted (tags stripped). Response body is truncated to `tools.web.max_response_bytes`.

### `download_file`

Downloads a binary asset (image, font, icon) from a URL and saves it inside the workspace. The binary sibling of `fetch_url`, which decodes bodies as text and corrupts binaries — before this tool an agent could only reference assets it had no way to materialize, committing `<img>` tags that rendered as broken-image placeholders.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `url` | string | yes | Direct URL of the asset itself, not a page that shows it |
| `path` | string | yes | Destination path relative to the workspace root |

Same URL guard as `fetch_url`; path confined to the workspace, `.git` protected. Refuses `text/html` responses (a landing page saved as `.png` is the bug this tool prevents), non-2xx statuses, empty bodies, and anything over 10 MB. Rides with the workspace write tools in `domain.WorkspaceWriteTools`, so verdict columns (review/QA) lose it with the other writers. Registered under `tools.web.enabled`.

### `web_search`

Keyless. Queries DuckDuckGo (form POST to `html.duckduckgo.com`, browser headers, `kl=wt-wt`) and falls back to Bing when DuckDuckGo answers 202 or a challenge page; the result block ends with `source: duckduckgo|bing`.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `query` | string | yes | The search query |
| `max_results` | int | no | Default `tools.search.max_results`; clamped to 10, `<= 0` means the default |

One retry per backend under a second user agent, spent only on a challenge page, 429 or 5xx — never on a blocked destination, refused connection or oversized body. 1s minimum gap between outbound requests; 64-entry/10-minute cache of non-empty answers only; 512 KB response cap, and a result list past the cut is `response too large` with the next backend tried; same-host redirects only; URL-policy rejections reach the model as `blocked by the outbound URL policy`, detail in the log. Registered whenever `tools.search.enabled` — there is no key to be missing.

### `search_boilerplate_catalog`

Searches a shared boilerplate repository's `.ai/catalog.yaml` for an existing starter stack (backend/frontend/mobile/worker) before an agent writes new project code from scratch — copy the matched entry's `path` instead of generating files by hand.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `query` | string | no | Free-text filter over id/type/language/framework/tags/description. Omit or leave empty to list the full catalog. |

Which repo it searches is the admin-editable `boilerplate_catalog_repo` setting (`GET/PUT /v1/settings`; defaults to `github.com/makifbaysal/boilerplates`), read fresh on every call — no restart needed after changing it. Response JSON: `{repo, branch, query, count, entries: [{id, path, type, language, framework, tags, description, status}], hint}`.

## Board Tools

Board tools (`internal/adapter/tools/board`) are registered when the board/repository services are wired; they operate on tasks, criteria, projects, and pipelines rather than the shell/web.

### `list_team` and the assignee guard

`list_team` returns `{count, team, available_to_add}`. `team` is the enabled agents (`name`, `role`, `subagent_type`, `enabled`, `roles`, `subscribed_columns`); `count` is its length. `available_to_add` is the disabled agents (`name`, `catalog_slug`, `role`, `roles`), which the user switches on from the pencil ("Edit team") next to "Team" in the sidebar. The product manager assigns only to `team` and suggests an `available_to_add` agent when none fits (rule `suggest-missing-agent`).

`create_board_task` refuses a disabled assignee, given by name, UUID or resolved from `assignee_role`, with the `guard.board_assignee_disabled` text: the agent (or every disabled holder of the role) is named, the task is not created, and the model is told to keep it in backlog unassigned until the user adds the agent. `claim_board_task` is the running agent claiming for itself and is not affected.

### `list_ready_tasks`

The unblocked queue — the `bd ready` of Beads: `backlog` and `todo` tasks with no unfinished `blocks` blocker, sorted critical → high → medium → low, then by `task_number` (oldest first). Optional `column` (`backlog`|`todo`) and `assigned_to_me` (the run's agent from `registry.AgentIDFromContext`; an error outside a run). Repository-scoped like `list_board_tasks`; no `repository_id` argument. Returns `{tasks: [...], count}` with `tasks` never null.

It exists because `list_board_tasks` shows the whole board and leaves the model to work out for itself which cards are actually startable — a job it does by reading every card's `blocked_by` and guessing at columns. The service (`repository.Service.ListReadyTasks`) reads every unfinished `blocks` edge in ONE query (`TaskRelationStore.ListUnfinishedBlockers`) and filters in memory, so the answer costs two queries regardless of board size. Tasks parked in `blocked` never appear: the column filter excludes them before the blocker check runs.

### `get_pipeline_status`

Returns the most recent QA-gate pipeline run for a task (jobs attached). Agents call this after landing in `need_revision` to see exactly what failed — the same report is also proactively injected into the run's system prompt in that case (see `internal/application/board/runner.go`).

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task_id` | string | yes | Board task UUID |

Response JSON: `{status, trigger, created_at, note, jobs: [{name, status, exit_code, output?}]}`. `output` is present only for jobs with `status: "failed"`, tail-truncated to 4,000 characters. If the task has no pipeline runs yet, the tool returns `{"message": "no pipeline for this task"}` rather than an error.

Repository-scoped like the other task tools: the task is resolved against the agent's context-bound repository (registry context), so a `task_id` from another repository returns not-found instead of that repository's build logs.

### `get_task_preview`

The task branch's per-branch preview deployment (`internal/adapter/tools/board/task_preview.go`, backed by `cloud.Service.TaskPreviews`). Read-only, held by `qa-agent` and `product-manager`. Optional `task_id` (UUID or board key; defaults to the run's task), repository-scoped like `get_pipeline_status`.

It looks at every active component whose `preview` environment is `per_branch` (bound to a Vercel project) and asks Vercel for the newest non-production deployment of the task's branch — the PR's head branch when GitHub is connected, else `domain.TaskBranchName` — preferring the one built from the PR head commit.

Response JSON: `{branch, pr_head_sha?, previews: [...], note?}`. Each preview is the `TaskPreview` of `GET /v1/repositories/:id/tasks/:taskId/previews` plus:

| Field | Meaning |
|---|---|
| `built_from_pr_head` | `commit_sha` is the PR head (absent when the head is unknown) |
| `open_url` | `branch_url` (else `url`); for a protected preview with a Protection Bypass for Automation it carries `x-vercel-protection-bypass=<secret>&x-vercel-set-bypass-cookie=true` |
| `request_headers` | `{"x-vercel-protection-bypass": "<secret>"}` for HTTP clients, protected previews only |
| `notes` | still building, older than the PR head, failed build, or protected with no bypass (the human creates one in the Vercel project's Settings → Deployment Protection) |

The bypass secret reaches only this tool's output: the HTTP API returns `bypass_configured`, never the secret, and nothing logs it.

### `start_task_preview`

Starts (or reuses) the task branch's LOCAL preview (`internal/adapter/tools/board/local_preview.go`, backed by `application/localpreview.Service`): checks the branch out into the task workspace, detects a run command, starts it, and returns its `http://localhost` URL — the fallback for a repository with no per-branch Vercel preview and no stage environment. Held by `qa-agent` and `product-manager`; neither has a shell, so this is their only way to launch the product themselves. Previews are per task: several tasks of one repository can run at once (a second one gets a free `PORT`/`SERVER_PORT`/`QUARKUS_HTTP_PORT`), and a task's column move stops only its own.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task_id` | string | no | Board task UUID or key; defaults to the run's task |

If this repository already has an active preview for THIS task (`starting`/`running`), it is returned as-is rather than restarted. Otherwise a new one is started, replacing any preview the repository had for a different task. Either way, the call polls the preview's status for a few seconds before returning, since a dev server usually prints its URL quickly.

Response JSON: `{status, url?, branch, command, detail?, log_tail?, note}`. `url` is empty until the process has printed a `http://localhost:<port>` line; `log_tail` (last 15 lines) is included when the preview failed or the URL has not appeared yet. `note` tells the caller what to do next: open `url` with `browser_navigate`, call the tool again because no URL has appeared, or report `detail`/`log_tail` on the task because the preview failed.

Never production — this is the task's own branch, running on this machine.

### `notify_task_agent`

Held by `product-manager`. After the PM has changed a task with `update_board_task` (description, criteria), this makes sure the agent working it hears of the change (`internal/adapter/tools/board/notify_task_agent.go`, backed by `application/board.ChangeRequests`).

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task_id` | string | yes | Board task UUID or key |
| `summary` | string | yes | What changed; at most 4000 characters |
| `interrupt` | bool | no | Stop the current pass and restart the same agent. Refused without `user_approved` |
| `user_approved` | bool | no | The stakeholder said yes to the interrupt |

The request is always stored first, as an informational task comment by the PM starting `Change request from PM:` (visible in the task drawer like any comment). Delivery depends on this install's runner: with a run holding the task the outcome is `agent_notified` (the run reads the comment at the end of its turn, in `sweepChangeRequests` before the criteria sweep and the hand-off, as a follow-up in the same CLI session; a CLI run cannot take a message mid-turn) or, with `interrupt`, `interrupted` (`Controller.InterruptRunAs`: the run is cancelled and the same agent starts again, workspace kept); with no run here it is `stored`. Every later run reads the newest five change requests in its opening context (`changeRequestsMessage`), and a revision resume carries them too. Criteria are always read fresh from the database, so a criterion added mid-run reaches the criteria sweep.

### `record_test_cases` / `set_test_case_result` / `list_test_cases`

The task's test round, stored next to its acceptance criteria (`task_test_cases`, migration 130). QA writes it; every other role reads it.

| Tool | Args | Notes |
|---|---|---|
| `record_test_cases` | `task_id`, `cases[]` | Upsert by `title`. Case: `title`, `category` (happy_path/boundary/negative/auth/empty_state/regression/visual/async/other), `status` (planned/passed/failed/skipped/invalid), `expected`, `actual`, `evidence`, `notes`, optional `criterion_id`. |
| `set_test_case_result` | `test_case_id`, `status`, `actual?`, `evidence?`, `notes?` | Empty fields keep their stored value. |
| `list_test_cases` | `task_id` | Returns the cases plus a status summary. |

Refused: `failed` without `actual`, `invalid`/`skipped` without `notes`, duplicate titles in one batch, a `criterion_id` from another task. `testCaseGate` refuses a forward move out of `ready_for_qa`/`in_qa` when the task has no cases or any case is still `planned`.

### `cancel_criterion`

Drops one acceptance criterion from scope with a reason (`task_acceptance_criteria.canceled/cancel_reason`, migration 131). Args: `criterion_id`, `reason`, optional `canceled` (default true). The reason is stored and posted as a task comment; the criteria gates treat a cancelled criterion as settled, never as met. Granted wherever `set_criterion_completed` is.

### `get_project_brief`, `list_component_checks`, `list_links`

The structured project model's agent-facing surface (`internal/adapter/tools/projectmodel`), replacing the old markdown profile and `update_project_profile`. All three resolve their repository from the run context the way the board tools do, with an optional `repository_id` argument to override it; a call with neither gets an error naming both ways out. None of these is injected into a run's context automatically — an agent calls them on demand.

- **`get_project_brief`** `{component?, area?}` — the repository overview: what the repository (or the named component) is, its stack, its components and their commands, git conventions, reference docs, what runs where, what it talks to, and the CI checks to run before handing off. `component` is a component's own path; `area` is a role like `backend`, ignored when `component` is set.
- **`list_component_checks`** `{component?}` — JSON per component: each CI check's workflow, job, purpose, gate, local command in display form (`cd <dir> && <argv>`), and whether it is required/missing. This is how a run finds the exact command CI runs.
- **`list_links`** `{component?, direction?}` — JSON list of what a component talks to and what talks to it: `direction` is `out`/`in`/`both` (default `both`). Each entry names the other end (`repo/path` for a component, `name (kind)` for a system resource), protocol, env vars, status, confidence and reason.

Granted: all three to `system-architect`, `backend-developer`, `frontend-developer`, `mobile-developer`, `qa-agent` (every role that writes or reviews code) and, narrower, `get_project_brief` + `list_links` to `product-manager`.

### `get_design_file`

- **`get_design_file`** `{task_id?, repository_id?}` — the ui-designer's FigCraft file for its design task (`application/designfile`). `DESIGN_FILES` is `~/Documents/TaskTrooper Designs` (`TASKTROOPER_DESIGNS_DIR`). The first call copies the design system file the task builds on (the repository's layer file, else its base project's) to `tasks/<task id>.figcraft`; a task's file is never overwritten afterwards. Approving a design-system task (`designfile.Approver` around `ApproveForTask`) copies its file over the design system file of each approved version's scope. The ArtCraft MCP templates (`domain/mcp_template_artcraft.go`: figcraft, vectorcraft, photocraft, anicraft, effectcraft, filmcraft, lightcraft, solidcraft, soundcraft — `listed`, on when the CLI is found: `TASKTROOPER_ARTCRAFT_DIR`, `~/artCraft/<app>-cli/`, the toolchain install (`~/.local/bin`, `%LOCALAPPDATA%\Programs\<app>-cli`), the macOS app bundle, then PATH — `domain.ArtCraftCLI`; `mcp.Service.ReconcileArtCraft` re-points each server at boot and switches it on the first time its CLI appears, recording `<id>@on` in `mcp_template_seeds` so a later switch-off stays). The desktop toolchain installs figcraft, vectorcraft and photocraft (pinned GitHub release assets) and recommends them for the ui-designer read the home folder and write only `DESIGN_FILES`; the ui-designer names figcraft, vectorcraft and photocraft.

### `get_design_system`, `propose_design_system`

The design system's agent-facing surface (`internal/adapter/tools/designsystem`, migration 178).

- **`get_design_system`** `{repository_id?, project_id?}` — the design system a repository follows: the project `base`, the repository's own `layer` and the merged DTCG `tokens`; `project_id` instead returns that project's approved base, pending proposals and each repository's layer. Read-only and in `workspaceReadAlwaysTools`, so every tool-scoped agent holds it. A run in a repository that has a design system also carries a short "Design system" block (versions + DESIGN.md excerpt) next to the project context.
- **`propose_design_system`** `{scope, project_id?, repository_id?, design_md?, tokens?, inventory_md?, rationale?}` — a new pending version of a project's base or a repository's layer, from the `design` task the run is working (refused from any other task type: approving that task is what approves the proposal). A base needs `design_md`; a layer needs a `rationale` and cannot set a token to `null`. A second call for the same target from the same task replaces its pending version.

- **`request_design_system`** `{scope, project_id?, repository_id?, notes?}` — opens the design task that derives or updates a design system from existing code (`designsystem.Service.RequestForProject` / `RequestForRepository`, the same as the Design System tabs), or returns the one still open for that target (`created: false`). The caller then makes its own work wait with `update_board_task` `blocked_by`.
- `get_design_system` `files: true` adds `files` (`domain.DesignSystemFile`: DESIGN.md, design/tokens.json, design/tokens.css, design/INVENTORY.md). Every version in either tool's result carries `lint` (`domain.LintDesignSystem`).

Granted: `get_design_system` to every agent; `propose_design_system` to `ui-designer`; `request_design_system` to `ui-designer`, `system-architect`, `product-manager`.

### `attach_to_task` on `browser_screenshot` and `mobile_screenshot`

`{attach_to_task: true, title?}` also stores the image as an attachment of the run's task (`port.TaskImageAttacher`, `attachment.Service.AttachToTask`; `adapter/tools/toolattach`), so the human sees it under the task. Without a task in context the flag is ignored and the result says so; a failed save never fails the screenshot.

### `telemetry_*` (TaskTrooper Telemetry)

Tools over the connected TaskTrooper Telemetry (`adapter/tools/telemetry`). Reads go through the same allowlisted service the UI
proxy uses; the five writes go through its separate agent write path (`telemetry.Service.Write`, see the API spec).
Without a connection each answers with the `guard.telemetry_not_configured` text. Answers over ~48 KB are halved list by list and
wrapped `{truncated:[{field,total,shown}], hint, data}`.

- **`telemetry_get_incident`** `{incident_id}` — the incident and its timeline (`rootCause` is a hint only).
- **`telemetry_list_incidents`** `{state?, service?, endpoint? ("METHOD /route"), since? (epoch ms), limit? (20, max 100)}`.
- **`telemetry_get_service`** `{service, range?, env?}` — health, endpoints with ids, deploys, dependencies.
- **`telemetry_explain_endpoint`** `{service, endpoint (slug or "METHOD /route", looked up), range?, env?, baseline? (prev|1d|7d)}` — the root-cause comparison of one endpoint and its dependencies against a baseline window.
- **`telemetry_search_logs`** `{service?, level? (exact), q?, trace_id?, route?, range?, env?, before?, limit? (50, max 200)}`.
- **`telemetry_search_traces`** `{trace_id? (alone: one trace), service?, endpoint? ("METHOD /route"), errors_only?, min_ms?, sort?, range?, env?, limit? (10, max 100)}`.
- **`telemetry_list_errors`** `{fingerprint? (alone: one group with its stack), service?, route?, status?, range?, env?, limit? (20, max 100)}`.
- **`telemetry_list_deploys`** `{service?, range?, env?}`.
- **`telemetry_list_slos`** `{service? (serviceId), slo_id? (alone: one)}` — KPIs with SLI, budget and burn rates.
- **`telemetry_list_monitors`** `{service?, endpoint?, kind?, suggestions? (proposed default|all|none)}` — monitors (with `source`) plus code-analysis alert suggestions.
- **`telemetry_list_load_tests`** `{run_id? (alone: one run), scenario_id?}` — runs, scenarios without their spec, target domains (host, verified, method; never the token).
- **`telemetry_api_get`** `{path, query?}` — any other readable route (infra, apps, replays, profiles, ai).

Writes (release engineer only). Each except `telemetry_stop_load_test` acts only with `user_approved: true`; without it the answer
is `{dry_run, would_send:{method,path,body}, approval_needed, …}` and nothing is written (the audience tools' pattern; the agent asks
with `ask_user` on a card). Telemetry stamps what they create `source: "agent"`, and a `replace_id` must name a record an agent created
(checked before approval is asked for, and again on send).

- **`telemetry_propose_monitor`** `{monitor, preview_range? (24h), replace_id?, user_approved?}` — validates kind / severity / op, states the window (5m, anomaly 15m); without approval it also replays the monitor (`POST monitors/preview`, series trimmed to the last 60 buckets).
- **`telemetry_propose_slo`** `{slo, replace_id?, user_approved?}` — an endpoint target ref must be "METHOD /route"; latency needs `good.thresholdMs`.
- **`telemetry_accept_suggestion`** `{suggestion_id, threshold?, severity?, channels?, user_approved?}` — the dry run shows the suggestion.
- **`telemetry_run_load_test`** `{scenario_id? | scenario:{name, spec}, environment? (staging default|production), user_approved?}` — exactly one of the two; a draft scenario is refused; the target host must be a verified domain (exact, or a subdomain of a DNS-verified one); a new spec without `gate` gets `{abortErrorRate: 0.5, abortP95Ms: 10000}`; a host that is the run's repository's `prod` deploy target (base or health URL) is refused unless `environment: "production"`.
- **`telemetry_stop_load_test`** `{run_id}` — no approval: it only takes load away.

Who holds them (`application/catalog/role_tools.go`, mirrored in each `catalog.yaml`): the release engineer all of them, with
`propose_incident_remedy` and `resolve_incident` (the flow is the `telemetry-incident-response` skill); developers (backend, frontend,
mobile, data, game) and QA the diagnose set `telemetry_get_service`, `telemetry_explain_endpoint`, `telemetry_search_traces`,
`telemetry_search_logs`, `telemetry_list_errors`; the security agent logs, traces and errors; the architect `telemetry_get_service`;
the product manager `telemetry_get_service` and `telemetry_list_slos`.

### `get_environment`, `query_runtime_logs`, `list_runtime_errors`, `list_deployments`

The runtime picture of a component's environment (`internal/adapter/tools/runtime`), read through `cloud.Service` — the Phase 2 cloud accounts/environments API that replaced the standalone Vercel/GCloud settings. All four resolve their repository the way the project-model tools do (`repository_id` optional, run context otherwise) and their component the same way: `component` is a component's own path, or `.`/omitted resolves to the repository's only component — with more than one and no path given, the error lists every path to retry with.

- **`get_environment`** `{component?, environment?}` — every environment of the resolved component (or just the one named), each with provider, resource, URL, health URL, status and whether it is actually bound (an account + a resource, not just a suggestion or a custom URL). This is the lookup the other three need before they can read anything live.
- **`query_runtime_logs`** `{component?, environment? (default production), since? (default "1h"; a duration like "30m", "2h", "1d"), min_severity?, text?, limit? (default 100, max 500)}` — the environment's own application logs, newest first: timestamp, severity, message, and path/status_code when the entry carries them. A `note` field says when the provider capped the window.
- **`list_runtime_errors`** `{component?, environment? (default production), since? (default "24h")}` — runtime errors grouped and deduplicated (native grouping where the provider has it — GCP Error Reporting — a message fingerprint otherwise): message, count, first/last seen, a `new` flag (first occurrence falls inside this window — the "started with this deploy" signal), and up to the first 10 lines of a sample.
- **`list_deployments`** `{component?, environment? (default production), limit? (default 10)}` — the environment's recent deployments as the provider reports them (status, commit, branch, URL, timestamps), newest first.

The three runtime reads all resolve one *bound* environment first and refuse with the same clear sentence when there is none: `"no <environment> environment is bound for <component> — the human connects it on the repository's Deploy tab"` — never `cloud.ErrNotConnected` verbatim. `get_deploy_logs` (Prod Ops & Deploy Tools, below) is unrelated and stays: it reads a CI/Actions job's output, not the running application's own logs.

Granted: all four to `backend-developer`, `frontend-developer`, `mobile-developer`, `qa-agent`; `get_environment` + `list_runtime_errors` to `system-architect`; `get_environment` alone to `product-manager` (`internal/application/catalog/role_tools.go`'s `roleRuntimeReadTools`).

### `list_task_documents`

Reads the documents attached to a board task, in position order. The read half of `add_task_document`, added by migration 106 to `roleBoardReadTools` and backfilled to every existing agent that already holds `list_task_comments`.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task_id` | string | no | Board task UUID or its board key. Defaults to the run's own task, like the other task-ref arguments. |
| `document_id` | string | no | Only this document. Required together with `offset` when the task has more than one. |
| `raw` | boolean | no | Return an `html` document's HTML source instead of its text rendition. |
| `offset` | integer | no | Character offset into the returned content (a previous call's `next_offset`). |
| `limit` | integer | no | Characters of content per document: default 12000 for raw html, unlimited otherwise, at most 100000. |

Response JSON: `{task_id, count, documents: [{id, title, content, format, position, created_by_type, created_by_id, created_at, updated_at, rendered_as?, content_offset?, content_total_chars?, next_offset?}]}`.

An `html` document comes back as its **text rendition** by default (`rendered_as: "text"`, `application/htmldoc.Text`: headings as `#` lines, lists as `-`/`1.` items, table rows as `| a | b |`, `pre` fenced, SVG reduced to `[diagram: <title>]`, styles and markup gone). `raw: true` returns the HTML source instead — what the architect needs before revising it — windowed at 12000 characters so one result stays under the native loop's 16000-character tool-output cap (which cuts the middle of an oversized result); `next_offset` is present while more remains. Markdown documents are returned whole unless `offset`/`limit` is passed.

It exists for the reason `list_task_comments` does — a kit that ships only the writer gets a model that "checks the documents" by writing one — and it became load-bearing when an analysis stopped committing its spec to the repository. An analysis task's report is a `task_document` on that task and nothing else: no `docs/` commit, no file on any branch. An implementation task names its analysis with a `derived_from` relation, `board.Runner` reads that analysis's documents into the run's context automatically (an html report as its text rendition, 1 MiB budget), and this tool is how a run re-reads a long plan halfway through or looks at an analysis it was not handed.

### `add_task_document` / `update_task_document`: `format` and `edits`

Both accept `format: "markdown" | "html"` (migration 164). `add_task_document` defaults to markdown; `update_task_document` keeps the document's current format unless `format` is given. HTML is sanitized on save by `repository.Service` (see `.ai/api-spec.md` → "Task documents and analysis review") and limited to 1 MB — over it the tool returns an error. The `require_repo_grounding` gate applies to both formats. A write of an html document returns the document without its `content` (`content_chars` instead): the agent just sent the body, and echoing a report back costs context.

`update_task_document` also takes `edits: [{old_text, new_text}]` as an alternative to `content`: each `old_text` must occur exactly once in the document as edited so far and is replaced in order; any miss or ambiguity fails the whole call and saves nothing. It exists because a long html report cannot always be re-sent whole — the revision flow reads the source in windows and changes the passages the reviewer commented on.

### `list_document_annotations` / `resolve_document_annotations`

The agent's side of the passage-level review of an analysis report (migration 164, `internal/adapter/tools/board/annotations.go`). Granted to `system-architect` (`architectToolPolicy`); migration 164 backfills both to every existing agent that holds the `analyst` role and `update_task_document`.

| Tool | Args | Notes |
|---|---|---|
| `list_document_annotations` | `task_id?`, `status?` (`open`/`submitted`/`resolved`) | `{task_id, count, annotations: [{id, document_id, document_title, quote, prefix?, suffix?, comment, status, reply?, created_at, submitted_at?, resolved_at?}]}`. `submitted` ones are the latest review's comments, waiting for an answer. |
| `resolve_document_annotations` | `task_id?`, `items: [{id, reply}]` | Marks each `open`/`submitted` comment `resolved` with the reply (1–2000 characters). Items are independent: `{resolved: n, annotations, failed?: [{id, error}]}`; the call is an error only when nothing was resolved. `created_by_type` stays the human's. |

A revision run whose task has `submitted` comments is also handed them in its context (`board.Runner.reviewAnnotationsMessage`, "## Review comments on your analysis document", capped at 20000 bytes with the omitted count and a pointer to `list_document_annotations`). The expected sequence: `list_task_documents raw:true` → `update_task_document` (edits or content) on the same document → `resolve_document_annotations` once for every comment. `advance_on_document` then moves the task back to `analiz_review` because the run used `update_task_document`.

### Task ordering arguments (`create_board_task` / `update_board_task`)

Three arguments on the task-writing tools, all pointing the same way — **this task comes after the ones you list** — so a model never has to reason about which end of a relation it is holding:

| Argument | Relation written | Enforced by |
|---|---|---|
| `blocked_by: ["T-1"]` | `blocks`, with the BLOCKER as `source_task_id` | `board.WorkOrder` in the dispatcher parks the card on `domain.ResourceWorkOrder`; `board.WorkOrderSweeper` (woken by the blocker finishing, 5 min backstop) releases it when every blocker reaches done/released or disappears. `repository.Service.validateMoveAllowed` additionally refuses a move into `todo`/`in_progress`. |
| `deploy_depends_on: ["T-1"]` | `deploy_depends_on`, source = this task | The release engine holds the task back until every target is `released`: `merge_task_pull_request` refuses an `on_merge` task, `deploy_release` a `dispatch` release, and a human's cut a `batch` release (`ErrDeployDependencyPending`); one comment names the blockers, and `finish_release` on the blocker wakes the waiting task. |
| `derived_from: ["A-12"]` | `derived_from`, source = this task | Nothing — it is provenance, not order. It is what feeds the analysis's documents into the run. |
| *(no argument)* | `discovered_from`, source = this task, target = the task the run was working on | Nothing — provenance only. Written automatically by `create_board_task` inside a task run (migration 136) so an agent cannot forget where a task came from; skipped when `derived_from` already names that same task. It never feeds documents: only `derived_from` is read by `AnalysisReferences`. |

`blocked_by` ADDS (a blocker one planner learned must not be dropped by another); `deploy_depends_on` REPLACES (the release path reads the set as a whole). Both refuse a cycle at the point the edge is written, naming the chain that closes it. The ordering is also regenerated into the task's `before_deploy` runbook inside a fenced block — see `.ai/api-spec.md` → "The generated ordering block in `before_deploy`".

### `attach_task_file`

Attach an already-uploaded file (image/document) to a board task. Use when the conversation/task context references an uploaded file that belongs on the task. Part of `roleBoardCreateTools` (product-manager, system-architect); backfilled to existing installs by migration 081.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task_id` | string | yes | Board task UUID or its board key (e.g. `"T-1"` work, `"B-1"` bug, `"A-1"` analysis) |
| `attachment_id` | string | yes | UUID of the already-uploaded attachment (`POST /v1/attachments`) |

Response JSON is the linked attachment's metadata (`{id, filename, content_type, size_bytes, sha256, ...}`). The task must exist in the resolved repository and the attachment must exist, otherwise the tool errors instead of writing an orphan link.

### `delete_board_task`

Deletes a board task permanently, with its comments, criteria, documents and relations. Product-manager only (`roleBoardDeleteTools`); backfilled to existing installs by migration 092. It exists because the PM previously had no board write meaning "this should not be here": asked to merge three tasks into one, it opened a fourth and left the three standing.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task_id` | string | yes | Board task UUID or its board key (e.g. `"T-1"` work, `"B-1"` bug, `"A-1"` analysis) |
| `reason` | string | no | Why it is being deleted (e.g. `"merged into DE-4"`). Only trace left once the row is gone. |
| `force` | boolean | no | Delete a task that is no longer in `backlog`/`todo`. |

A task outside `backlog`/`todo` is refused without `force`: the result is `{"deleted": false, "reason", "task", "hint"}`, not an error, and the hint points at `move_board_task`. A successful delete returns `{"deleted": true, id, key, title, column, priority, repository_id, delete_reason}` — the flat `id`/`key`/`title` is what the session action ledger builds the chat's "Task deleted" card from, since the board row no longer exists to read.

### `get_task_pull_request`

Reads the pull request opened for a board task: state (`open`/`closed`, plus
`draft`/`merged`/`mergeable_state`), head and base ref, head SHA, the changed-file
list, the review comments (path/line/author/id/`in_reply_to`), the PR conversation
comments, and a size-capped unified diff. Granted to the developer roles,
`system-architect`, `qa-agent` and `product-manager`; backfilled to existing
installs by migration 088.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task_id` | string | no | Board task UUID or its board key (e.g. `"T-1"` work, `"B-1"` bug, `"A-1"` analysis). Omit in a task-scoped chat — the task in the run context is used. |
| `include_diff` | boolean | no | Include the unified diff (default `true`). Set `false` when only the state, files or comments are needed. |

Response JSON is `domain.TaskPullRequest`: `{known, number, url, title, state,
draft, merged, mergeable_state, head_ref, base_ref, head_sha, additions,
deletions, changed_files, files: [{path, status, additions, deletions,
previous_path}], review_comments: [{id, author, body, path, line, in_reply_to,
url, created_at}], comments: [...], diff, diff_truncated, note}`.

A task with no PR returns `{"known": false, "note": "No pull request has been
opened for this task yet…"}` rather than an error — an error result reads to a
model as a broken system and it then reports the PR as unreachable instead of
absent. The same holds when GitHub is not connected or the recorded URL carries no
readable number: the link comes back with `note` explaining what is missing. The
diff is capped at 40,000 characters and `diff_truncated` says when it was cut; the
file list is capped at 500 entries and `note` says so when `changed_files` exceeds
it.

### `commit_task_changes`

Commits the task's working copy, pushes it to the task branch, ensures the PR
exists, records `pr_url`/`pr_number` on the task, and returns what landed.
**This is the only way an edit an agent made reaches the pull request** — writing
the file is not enough, because the board runner's post-run commit only happens on
a board run, not in a chat. Granted to the developer roles only: a reviewer that
could commit would put its own name on the branch it is judging.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task_id` | string | no | Board task UUID or board key. Omit in a task-scoped chat. |
| `message` | string | yes | Commit message describing what changed and why, in the imperative. |

Response JSON is `domain.TaskCommitResult`: `{committed, branch, sha,
changed_files, pr_url, pr_number, message}`.

`committed: false` is a normal result, not an error: either the workspace matches
the branch already (detected by comparing HEAD before and after the commit, so a
change made entirely of new files is not mistaken for no change) or the task has no
working copy on this machine. Returning an error there would make the model retry a
no-op until its iteration budget was gone. Opening the PR is best-effort — GitHub
refuses a PR whose head has no commits beyond base, which is exactly the
nothing-to-commit case — and the failure is reported in `message`.

### `comment_on_pull_request`

Posts a comment on the task's PR, or answers one review comment inside its own
thread. Granted to the developer roles and `system-architect`.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task_id` | string | no | Board task UUID or board key. Omit in a task-scoped chat. |
| `body` | string | yes | Comment text (markdown). |
| `reply_to_comment_id` | integer | no | Id of the review comment to answer (from `get_task_pull_request`'s `review_comments`). Omit for a new top-level PR comment. |

Replying in-thread matters: a top-level comment leaves the reviewer's thread
unanswered and GitHub keeps showing it unresolved. Errors (rather than a
"nothing happened" result) when the task has no PR, when the recorded URL has no
readable number, or when GitHub is not connected — all three mean the requested
action genuinely could not be performed.

### `merge_task_pull_request`

Squash-merges the task's pull request into its base branch and deletes the task
branch. This is how a finished task's code actually lands: task PRs are opened
ready for review (they used to be drafts, which GitHub refuses to merge at all),
and nothing else in the system merges anything. **Granted to `qa-agent` alone**,
backfilled to existing installs by migration 104 — the developer must not merge
its own branch, the architect reviews it, and QA verifies the product
rather than the git history. QA is dispatched into `done` for exactly this
(see orchestration-agents.md).

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task_id` | string | no | Board task UUID or board key. Omit in a task-scoped chat or a board run — the task in the run context is used. |

Response JSON is `domain.TaskPRMergeResult`: `{merged, pr_number, pr_url,
merge_commit_sha, branch, base_branch, branch_deleted, undrafted, release, message}`.
The merge commit is recorded in `board_tasks.merge_commit_sha` and the board renders
it next to the PR link. A clean merge writes **no** comment (it used to write
`message` every time — the same fact for the third time); only a merge that left
something undone does: an undeleted branch, or a merge commit the task could not
record.

`release` (`domain.ReleaseOpening`) is what the merge set in motion for the
task's component — `{mode, release_id?, status?, released?, unconfirmed?, next}`
— read it, do not guess: mode `none` means the merge already was the release;
`batch` means the merge joined (or opened) the component's draft release and
nothing deploys until a human cuts it; `on_merge` means the deploy already
started, call `watch_release`; `dispatch` means call `deploy_release`, then
`watch_release`. `unconfirmed: true` means the delivery profile was
unconfirmed for a task merged some other way (`OpenForMerge`, not this tool) —
nothing to do. See "Release tools" below and `.ai/architecture.md` →
"Releases (migrations 159–161)". Before this touches GitHub, `MergeGate`
refuses the merge itself — nothing merged, each refusal already commented on
the card, do not retry — in order: the component's delivery profile is not
confirmed (`ErrDeliveryUnconfirmed`, its own workflow might still deploy this
merge unwatched); then, on an `on_merge` component, a `deploy_depends_on`
target that has not reached `released` yet (`ErrDeployDependencyPending`);
then, also `on_merge` only, the task's `before_deploy` steps are not confirmed
(`ErrBeforeDeployPending`, the merge IS the deploy for this mode) — a human
must confirm them on the task first. You are woken automatically once
whichever gate refused clears.

The refusal matrix — every one of these is an error result carrying "Nothing was
merged. Do not retry", because merging is irreversible and no retry can change
any of them:

| Refusal | Sentinel | Condition |
|---|---|---|
| not signed off | `ErrMergeTaskNotDone` | the task is not in `done` |
| nothing to merge | `ErrMergeNoPullRequest` | no `pr_url` recorded, or the URL carries no readable number |
| already merged | `ErrMergeAlreadyMerged` | `merge_commit_sha` is set, or GitHub reports the PR merged (then the SHA is recorded so `done` stops asking) |
| closed unmerged | `ErrMergeClosed` | the PR was closed without merging |
| checks not green | `ErrMergeChecksNotGreen` | GitHub's `mergeable_state` is anything but `clean`/`has_hooks` (`blocked`, `unstable`, `dirty`, `behind`, `unknown`), or the task's last pipeline `failed`. `dirty`/`behind` are the CONFLICT case: the remedy text tells the release engineer to move the task to `need_revision`, because rebasing a branch is the developer's work |
| review chain incomplete | `ErrReviewChainIncomplete` / `ErrReviewStageRejected` | a required review stage is missing or was rejected — the review chain is always enforced (no repository opt-out), the same `reviewChainGate` the move into `done` runs, re-asked through `repository.Service.CheckReviewChain` |
| head drifted | `ErrReleaseTargetMoved` / `ErrReleaseTargetUnverified` | the PR head SHA is not `board_tasks.verified_sha` — the same `domain.VerifiedCommitMatches` comparison the release gate makes, asked of the PR head rather than of the workspace |
| delivery profile not confirmed | `ErrDeliveryUnconfirmed` | the component's delivery profile has never been confirmed — its own workflow might still deploy this merge unwatched, so the merge waits rather than guessing; a human confirms it on the Deploy tab and `OpenPending` wakes every task that piled up |
| deploy dependency pending | `ErrDeployDependencyPending` | the component is `on_merge` and this task declares a `deploy_depends_on` target that has not reached `released` yet — named in the refusal; `finish_release` on the blocker wakes this task |
| before-deploy steps pending | `ErrBeforeDeployPending` | the component is `on_merge` and the task's `before_deploy` steps are not confirmed (migration 161) — this one, along with the two above, is NOT in the tool's own "do not retry" sentinel list (`isMergeRefusal`), so it surfaces as a plain error without that suffix; the release engineer is woken again once a human confirms, so retrying manually still cannot help |

A missing or `skipped` pipeline does **not** block: that is a repository with no
CI wired up, where refusing would make the merge unreachable, and GitHub's own
mergeable state is then the check that remains. The merge request always carries
the verified head SHA as GitHub's `sha` precondition, so a push that lands
between the gate and the merge produces a 409 instead of merging unreviewed code.

## Release tools

The release engineer's tool surface from `merge_task_pull_request` onward: read
the release covering a task, move it through deploy/watch/verify, and close it
with a verdict. Every tool takes an optional `task_id` (resolved like the other
task tools) and discovers the release covering that task via `ForTask` — a
release is never addressed by its own id from the outside. Registered on the
same condition as the merge tool (`kit.PullRequests != nil`); when
`kit.Releases` itself is nil, every one of them refuses with "the release
service is not configured on this deployment".

### `get_release`

Reads the release covering this task: status, mode/executor, commit and tag,
deploy result (including a batch release's `local_run` or `store_builds`), the
health/smoke/runtime-error evidence gathered so far (`checks`), verdict and
rollback (if any), and a `next` sentence for the current status. Changes
nothing and never parks — call it any time, including right after a merge and
again whenever the current state is unclear. A `batch` component may return a
`draft` release still collecting merged tasks: nothing to do until a human
cuts it. If nothing has opened a release for this task, the error says why
(never merged, the component's mode never opens one, or its delivery profile
is unconfirmed) instead of a bare not-found.

### `propose_release_cut`

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task_id` | string | no | Board task UUID or board key of any task in the component's draft release. |
| `version` | string | no | The version to ship as; the suggested next version when left out. |
| `notes` | string | no | Release notes; generated from the draft's tasks when left out. |

Prepares the cut of a `batch` component's draft release for a person to
approve, and ships nothing: it stores `cut_proposal` (version, notes) on the
draft. The call is recorded in the chat's action ledger (`release` /
`proposed`), which the chat renders as an approval card; the person reviews
and cuts the release themselves (the same confirm-by-repository-name dialog as
the Deploy tab) or dismisses it. Refused when the release is not a `draft`,
carries no task, or its component no longer batches. Only for a person asking
in a chat to ship the release — never from a card or on the agent's own
initiative.

### `deploy_release`

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task_id` | string | no | Board task UUID or board key. |

Dispatches the deploy for this task's release. Meaningful for a `dispatch`
release (the merge did not deploy — this is what tells the workflow to run at
the release tag) and for a `pending` cut `batch` release, where the executor
decides what happens: `github_actions` tags the cut commit (the repository's
own tag-triggered workflow builds and publishes — an "already exists" tag is a
REAL failure here, unlike `dispatch`, since a batch version is never re-used);
`local` runs the profile's command in a detached worktree of the cut commit
and logs it; `store` starts a store build for every platform with a linked
app. Refused, dispatching nothing, when the release is not `pending` or its
mode is neither `dispatch` nor a cut `batch` (`ErrReleaseWrongStatus` /
`ErrReleaseNoDeploy`) — an `on_merge` release already started on its own; call
`watch_release` for it instead. A `dispatch` release is also refused (and
nothing claimed) the same two ways a merge is: an unreleased `deploy_depends_on`
target, or unconfirmed `before_deploy` steps on any of its tasks — each names
what is pending and comments it. Claims `pending → deploying` BEFORE the tag
is created, the workflow dispatched, the local process started or the store
builds begun, so a second concurrent call does nothing; a side effect that
started NOTHING AT ALL (a transient dispatch error, a local start failure, or
a store release where every platform failed to start) returns the release to
`pending` with the error, so this tool (or the Deploy button) can simply be
retried — only a DEFINITIVE refusal (CI unavailable, or the workflow/dispatch
trigger itself invalid) becomes `failed`, stating nothing was deployed and no
rollback is needed. On success call `watch_release` next; never poll
`get_release` waiting for the deploy to finish.

### `watch_release`

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task_id` | string | no | Board task UUID or board key. |

Watches this task's release through its deploy and soak window. While the
release is `Watched()` (deploying, verifying, rolling back) this call PARKS
the task and ends the run — that is correct and expected, never poll, wait or
sleep. The release sweeper watches it in the background and re-dispatches the
task the moment a verdict is needed (`awaiting_verdict`) or something failed;
you (or the next run) are woken with the answer. Call it right after
`merge_task_pull_request` for an `on_merge` release, and right after
`deploy_release` for a `dispatch` or cut `batch` one. Once it returns a result
instead of parking, read `next` and follow it (the same sentence
`get_release` gives for that status).

The park is surfaced through a `domain.ResourceBlock{Resource: "release_watch"}`
exactly the way the old `get_task_deploy_status` surfaced `deploy_watch` — the
runner parks the card and `Dispatcher.deployWatchWake` accepts
`resumed_resource == "release_watch"` alongside the legacy `"deploy_watch"`.

### `run_smoke_checks`

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task_id` | string | no | Board task UUID or board key. |

Runs this release's frozen smoke checks (GET/HEAD only, read-only) against its
verify target right now and reports each result plus a one-line pass/fail
summary — a way to double-check before `finish_release`, or see what the
automatic soak window already found. It does not change the release's status
and does not replace reading `query_runtime_logs`/`list_runtime_errors`. No
smoke checks configured returns an empty result, not a failure.

### `finish_release`

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task_id` | string | no | Board task UUID or board key. |
| `note` | string | yes | What you checked: the log window, the error groups (or their absence), the smoke results. Becomes the release's verdict. |

Confirms this release as shipped: moves every task it carries to `released`.
This is the ONLY way a task may reach `released` — never move the card there
yourself. Callable only while the release is `awaiting_verdict`, and only
after `query_runtime_logs`/`list_runtime_errors` since `deployed_at` have
actually been read in THIS run wherever the component has a bound runtime
environment. A `failed` release can only be finished by a human overriding it
("ship it anyway") — an agent call is refused (`ErrReleaseWrongStatus`).

### `rollback_release`

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task_id` | string | no | Board task UUID or board key. |
| `reason` | string | yes | `deploy_failed`, `verify_failed`, or `health_incident`. |
| `note` | string | yes | What was actually observed — the failing step, the error, the health check that went red. |

Rolls this release back off production. Claims the release first (before any
side effect), so a concurrent call or a racing `Finish` loses cleanly. For an
`on_merge` release only, a bound production environment whose provider
supports it (Vercel, Cloud Run) is rolled back FIRST, in seconds — its own
`RollbackTo`/equivalent succeeding IS the confirmation, nothing reads back
"which deployment is live" — before the revert lands; `dispatch` skips that
leg (its own redeploy would immediately undo a pinned provider rollback) and
`batch` has no bound-environment notion to roll back. The default branch is
always reverted too (task merge commits, newest-first by git's own commit
graph, in a detached worktree), so the next release cannot ship the bad
change again. Then, per mode: `dispatch` redeploys the previous good release,
tracked by the run started after the rollback (an earlier green run of that
same commit is never mistaken for this one's); `on_merge` lets the revert
push itself redeploy, then (when the provider leg ran) waits for the revert's
own deployment to go READY and promotes it — re-enabling Vercel's automatic
production assignment or Cloud Run's LATEST traffic, off since the provider
call pinned it; `batch` only reverts the default branch — nothing is
redeployed, because a published desktop or store build cannot be unpublished
by a revert; `rollback.manual_steps` then leads with unpublishing or halting
the artifact itself. Call it only on EVIDENCE, never a hunch, and never for a
noisy but PRE-EXISTING error. If the component's `auto_rollback` is off,
nothing executes: the proposal is written on the task for a human to confirm
and the result carries `{proposed: true}` — stop there, it is a successful
call, not a refusal (`ErrRollbackNeedsHuman`). On an actual rollback, perform
or explicitly report EVERY entry in `rollback.manual_steps`, then call
`watch_release` to follow the rollback deploy. Refused (nothing reverted,
nothing redeployed) when the release is not `failed`, `awaiting_verdict`, or
`released` within 24h and still the component's newest released release, OR
when a newer release of the component is already open or has since shipped
(`ErrReleaseWrongStatus`, naming which). With `auto_rollback` off the proposal
is stored on the release (`rollback_proposal`, which the console shows until a
rollback runs, a newer release ships or a human dismisses it) and then
notifies a human (`rollback_suggested`, with an `approve_rollback` action); a
proposal that could not be stored is an error, told to no one. An executed
agent rollback notifies `release_rolled_back`, also when a step after the
revert failed (its body says what did not finish).

### `get_deploy_impact`

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task_id` | string | no | Board task UUID or board key. |

Reads the deploy impact of the release covering this task — the same
`domain.DeployImpact` `GET /v1/releases/{id}/impact` answers (see
`.ai/api-spec.md` → "Releases"): each bound golden signal's mean over the hour
before the deploy, the hour after it and that hour a day earlier, `delta`,
`delta_pct`, `higher_is_better` and a verdict, the worst of them as the
overall `verdict`, `pending` while the hour after is not over. The result is
`{impact, auto_rollback, next}`: `auto_rollback` is the release's frozen
profile flag, deciding whether a `rollback_release` the impact calls for
executes or only proposes; `next` (`tool_results.board_deploy_impact_next`)
says which per verdict. Changes nothing, never parks. Release engineer only;
the `released` column reads it when an incident lands in a release's
attribution window.

See `.ai/architecture.md` → "Releases (migrations 159–161)" for the full state
machine, the provider-rollback mechanism and the Vercel promote trap, and the
before/after-deploy runbook.

### `get_deploy_logs`

Reads the log behind a deploy. **Granted to `release-engineer` alone.** This is
a CI/Actions job's output — a bound environment's own live logs and grouped
errors come from `query_runtime_logs`/`list_runtime_errors` instead (above).

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task_id` | string | no | Board task UUID or board key. |
| `source` | string | no | `actions_job` (default) or `logs_url`. |
| `job_id` | integer | no | Actions job id, from `get_release`'s `release.deploy.failed_job`. Omit to default to this task's RELEASE's failing job (`Releases.ForTask(...).Deploy.FailedJob`), falling back to the legacy per-task deploy watch only when the task has no release. |
| `env` | string | no | Which environment's `logs_url` to read (default `prod`). `source: logs_url` only. |

The result is a **summary**, not a dump: the error-looking lines are lifted out
first (deduped, capped at 40) and the tail follows them, within ~6,000
characters. A blind tail loses the stack trace whenever the job prints a cleanup
summary after failing; a raw dump costs the run's whole context budget to deliver
the same four lines.

`source: logs_url` reads `repository_deploy_targets.logs_url` — an endpoint the
**application itself** serves. `health_url` only ever answers "it is up"; a
deploy that came up and is logging a failed migration on boot is invisible to it.
The destination is re-validated through `urlguard` on **every** fetch, not only
when it was written, because the field is agent-writable and a name that resolved
to a public address at save time is free to answer `127.0.0.1` later.

`get_deploy_logs` itself reads no cluster and no cloud log API — no `kubectl`,
no `gcloud`; a bound environment's provider logs (Cloud Logging, CloudWatch,
Vercel) are read by `query_runtime_logs` through the `cloud` package. An HTTP endpoint the
application serves is a fact about the application, not about where it is hosted.
An agent running on a **local runner** may additionally use its own shell to
inspect whatever tooling that host happens to provide; that capability comes from
the machine, not from this codebase, and nothing here depends on it.

The release tools resolve the task from the `task_id` argument **or** from the
run context (`registry.ContextWithTaskID`, set for every turn of a task-scoped
chat), and then resolve the repository the same way the other task tools do —
so a `task_id` from another repository is not-found instead of another
repository's PR. `merge_task_pull_request` rides with the workspace tools in
`domain.workspaceToolAllowPatterns` rather than the read-only uplift, and is
deliberately **not** in the uplift's own list — an uplift may widen what a
stale agent row can see or change in its own workspace, never what it can land
on the default branch. `domain.RestrictToolsForStage` (the `strip_writers`
stage behaviour, not the old `RestrictToolsForVerdictColumn`) strips it and the
release-control tools on every stage except the ones whose `allow` param names
them — `done` keeps both, `released` keeps only the release-control tools; see
`.ai/orchestration-agents.md` → "`done` / `released` = the columns where the
release is watched".

## Observability tools (release engineer)

`internal/adapter/tools/observability`, registered once the error definitions,
signal bindings, data sources and alert rules exist (each tool only when what it
reads or writes is wired). Every one resolves its repository from
`repository_id`, else the AI job the chat belongs to (`opsai.Service.SessionJob`,
keyed by the session on the call's context), else the run's own repository; its
component from `component` (an active component's exact path), else the job's,
else — where one is required — the repository's only or root component; its
environment from `environment`, else the job's, else production. Inside a job,
what a propose tool newly stores is appended to the job's `created` (once, while
the job runs), a `repository_id` or `component` other than the job's is refused
(`guard.observability_outside_job`), and only the data sources a component of
the job's repository reads through, or none does yet, are listed and accepted
(`ToolKit.SourceUse`). Outside a job, a run bound to a repository may name only
that one (`guard.observability_outside_run_repository`). A job's turn also runs
under its kind's tool ceiling (`opsai.JobTools`). Granted to
`release-engineer` only, `check_otel_conformance` apart (`roleObservabilityTools`), together with
`codebase_search`, `create_board_task` and `update_board_task` for the
"enable observability" card. API details: `.ai/api-spec.md` → "Error
definitions and AI suggestions".

- **`list_error_groups`** `{component?, environment?, since? (default "7d";
  a duration or RFC3339), limit? (default 50, max 200), repository_id?}` — the
  Errors inbox's fan-out for the repository's (or one component's) components:
  `{environment, since, groups: [{fingerprint, component, message, count,
  first_seen, last_seen, new, provider?, source?, sample? (first 15 lines, 3000
  bytes), sample_truncated?, external_url?, definition}], count, truncated,
  unavailable: [{component, code, message}]}`. Ignored groups are included, with
  their definition.
- **`propose_error_definitions`** `{definitions: [{name, component?, match,
  category, severity?, action, alert_threshold?, rationale?, evidence?}],
  source?: ai|code, repository_id?}` — stores each as `status: suggested`
  (`source` defaults to `code` inside an `error_catalog` job, `ai` otherwise) →
  `{stored: [{id, name, category, action}], duplicates: [{name, existing_id}],
  rejected: [{name, fields}]}`. A proposal equal (component + match) to any
  existing definition, dismissed ones included, is a duplicate; an unknown
  `component` path is rejected with `fields.component`.
- **`list_data_source_metrics`** `{data_source_id?, match?, limit? (default 200,
  max 1000)}` — without an id `{data_sources: [{id, name, kind, status}]}`; with
  one `{data_source, metrics, truncated, matching_recipes: [{recipe_id,
  matched_metric}], recipes: [{id, signals, params, detect_metric?}]}` (every
  recipe of the source's kind), through `datasource.Service.Discover`.
- **`propose_signal_binding`** `{component?, environment?, signal,
  data_source_id, recipe_id?, params?, query?, rationale?, repository_id?}` —
  `signals.Service.Propose`: the checks of `PUT …/signals/:signal`, stored as
  `status: suggested, source: ai`; a target already in the slot (any status)
  comes back as it stands and is not recorded on the job → `{binding: {id,
  component, environment, signal, status, source, rendered_query,
  needs_params}}`.
- **`propose_alert_rule`** `{component?, environment?, name, signal? |
  (data_source_id + query), condition: {op, threshold?, for_seconds?,
  window_seconds?}, severity?, open_incident?, rationale?, repository_id?}` —
  `alerting.Service.CreateAIDraft`: the checks of `POST /v1/alert-rules`, always
  `enabled: false`, `created_by: ai` → `{rule: {…}}`. When the component
  environment already has a rule for that signal (or that query), nothing is
  stored and `{existing_rule: {id, name, signal, enabled, created_by}}` comes
  back.

- **`check_otel_conformance`** `{component, environment?, repository_id?}` —
  `signals.Service.Conformance`: what the connected data sources returned in the
  last hour judged against the OpenTelemetry convention
  (`docs/otel-conventions.md`) → `{component, conformance}`, the body of `GET
  …/observability/conformance`. Read-only; also granted to QA and the five developer
  agents (`roleTelemetryDiagnoseTools`).

## MCP Tools

MCP tools are named `mcp_<server_id>_<original_tool_name>`. Their parameters and descriptions are sourced directly from the MCP server's tool definitions.

Who sees them is per server (`mcp_servers.access`, migration 179): `all` reaches every agent whose policy has an empty `allow_mcp_servers`; `listed` (the default for a server added through the API) reaches only agents whose `allow_mcp_servers` names it. A non-empty `allow_mcp_servers` is exact either way.

Image content in a result (png/jpeg/gif/webp, ≤ 5 MB) is returned in `ToolResult.Images`, like `browser_screenshot`; text stays text.

To see which MCP tools are active: `GET /v1/tools`.

To add a new MCP server, add an entry to `tools.mcp_servers` in `resources/config.yml` and restart the bridge.

### Serving OUR tools to a Claude Code session (`/mcp`)

The other direction: `adapter/mcpserver` hands a CLI session the registry's tools as
`mcp__tasktrooper__<name>`. The session is always a local `claude` child process, so the URL
given to it is always `http://127.0.0.1:<bound port>/mcp`, passed as a `--mcp-config` file
written here, loopback-only, with a token that dies with the process and is bound at mint
to the run's own context.

A repository's checked-in `.mcp.json` is never loaded (`--strict-mcp-config` on every run) and
nothing here reads or records one — a profile naming those servers would promise tools the run
excludes on purpose.

## Prod Ops & Deploy Tools

Registered when the board and Postgres are wired (`internal/adapter/tools/ops`).

| Tool | Purpose |
| --- | --- |
| `list_incidents` | List live production incidents (filter by repository / env / status). `repository_id` optional — omitted lists every repository. |
| `get_incident` | Full incident: raw alert payload, timeline, occurrences, current remedy. |
| `propose_incident_remedy` | Record the diagnosis: kind, summary, executable steps, evidence, confidence. |
| `resolve_incident` | Close an incident after verifying the environment recovered. |
| `list_deploy_templates` | The deploy recipe catalog (GCP Cloud Run/GKE, AWS ECS/Lambda, Vercel, Fly). |
| `load_deploy_template` | Full recipe: workflow YAML, required secrets, smoke check, rollback. |
| `get_deploy_target` | How a repo ships to an env (provider, vars, health URL) + rendered recipe. `repository_id` optional. |
| `update_deploy_target` | Record where an env actually answers after a deploy: `base_url` / `health_url` / `logs_url` / `app_url` only. Creates a minimal hand-rolled target when the env has none; never touches provider, template or vars. `repository_id` optional. |
| `record_local_deploy` | Report a break-glass deploy run from a machine (`scripts/release-local.sh`, `scripts/deploy-local.sh`) so Operations → Changes still shows what is live. Call twice: `status=in_progress` before, `status=completed` + `conclusion` + the returned `run_id` after. Records only — deploys nothing. `repository_id` optional but strict (writer). |

`repository_id` is **optional** on those three, and an omission means something different on each: `list_incidents` lists every repository, while `get_deploy_target` and `update_deploy_target` use the repository of the task this run is working on. A value that is not a UUID (agents pass the repository *name*) resolves to that same run repository on the two readers — but `update_deploy_target` **writes**, so there it is refused rather than guessed at: a guess would record one repository's URL against another's target with nothing in the transcript to show it.

`record_local_deploy` exists because the deploy matrix mirrors GitHub Actions
runs, and a deploy driven from somebody's machine while Actions cannot run
(billing, outage — see each repo's `.ai/local-deploy.md`) leaves that mirror
showing a stale run as if it were current. Its rows are ordinary
`deployment_runs` with `trigger_source=local` and a **negative** `run_id`
(`domain.LocalRunID`), which is what keeps them out of GitHub's id space; the
finish call refuses any positive id, so it cannot rewrite a real Actions run.
The UI renders such a run's SHA as plain text — there is no Actions page to link
to — and tags it `local`.

`logs_url` (migration 105) is the newest of those address fields and the only one
that is *read* rather than polled: `get_deploy_logs` fetches it after a deploy.
It gets the same treatment as `health_url` in every respect that matters —
agent-writable, offline `urlguard` check on write, and re-validated on **every**
fetch. It must point at an endpoint the application itself serves; a cloud
provider's logs are read by `query_runtime_logs`, never through `logs_url`.

## `mobile_*` — this machine's devices

Eleven tools, all driving `mobile.Pool`: a run's first `mobile_*` call walks the registered
devices and takes the first free one; every later call in that run goes to the same phone. Only
when every registered device is taken does a call report busy.

| Tool sees | Cause | Result |
|---|---|---|
| the device is busy | Appium's own 4xx on a second session | `ResourceBlock{mobile_device}`, released by `board.DeviceSweeper` |
| no Appium / no Android SDK | the catalog's `capabilities.*.detail` | a tool error carrying that sentence — no park; nothing frees itself |
| the on-demand hub would not start | `APPIUM_BIN` set, and `appium` exited or never answered `/status` within 45 s | a tool error in `guard.mobile_hub_unavailable`'s words, carrying the reason — no park |

With `APPIUM_BIN` set the hub itself is `adapter/local/appiumhub`'s: every `mobile_*` call goes
through `Session.ensureLocked`, which starts it (or adopts one already answering) and counts as use;
it is stopped after 10 minutes with no call and no lease open. A probe (`DeviceSweeper`, the settings
page) never starts it, and reads a stopped on-demand hub as a free device.

`mobile_release_device` deletes the Appium session and deliberately LEAVES the simulator running —
the next task wants the device this one warmed.

`codebase_search`, `expand_symbol_context` and `get_symbol_skeleton` read the index (Postgres), then
layer an **unindexed-edit overlay** on top: `buildOverlay` shells `git -C <session workspace> diff`
and returns the changed files' bytes as `Snippet`, so uncommitted edits show up without a re-index.
A stale index (migration 116) refuses with `domain.ErrIndexEmbeddingStale` rather than returning
results a different embedding model produced.

### `list_store_reviews` (Product Manager)

`adapter/tools/ops` over `storeops.Service.Reviews`, with the store credentials of Settings → Integrations. `{repository?, limit?}` (name or
id; 50 per store, 100 at most). Answers one entry per store with its own `status` (`ok`, `not_connected`, `no_app_linked`, `forbidden`,
`failed`) and a `coverage` sentence (`guard.store_reviews_coverage`): Play serves only last week's production reviews that have a comment,
the App Store only written reviews. Author names are never decoded; titles, bodies and the whole answer are capped; the text is strangers'
and goes out under `guard.store_reviews_notice`. Play needs the service account's "Reply to reviews" permission.

### `audience_*` / `study_*` (audience research, Product Manager)

Native tools over `application/audience` (`adapter/tools/audience`); the PM's `audience-research` skill holds the flow. Without an
agent runtime each answers with `guard.audience_no_runtime`. **Three tools spend model calls and refuse without
`user_approved: true`**, answering `guard.audience_needs_approval` with the call count: `audience_build` (`ceil(people/8)`),
`study_start` (people + 1), `study_ask_everyone` (one per person).

- **`audience_list`**, **`audience_get {audience_id}`** (brief, people with ids, studies, `build_calls`).
- **`audience_create {name, product, segments?, locations?, current_solutions?, pricing?, topic?, language?, persona_count?, repository?}`**, **`audience_update {audience_id, ...}`**: save a brief; no call runs.
- **`audience_build {audience_id, user_approved}`**: writes the people in the background.
- **`audience_talk {persona_id, message}`**: one 1:1 turn (the thread is kept; the person remembers the studies).
- **`study_plan {audience_id, kind?, title?, goal?, intent?, pages?, variants?, questions?, price_points?, currency?}`** (kinds: `user_interviews`, `landing_page_test`, `message_testing`, `ab_test`; writes the interview script in the background), **`study_script {study_id, sections?, regenerate?, user_approved?}`**, **`study_start {study_id, user_approved}`**, **`study_cancel`**, **`study_rerun {study_id, changes?}`** (plans the same study again after the product changed; nothing is spent), **`study_compare {study_id, with_study_id?}`** (what changed between two finished studies, no model call), **`study_list {audience_id?}`**, **`study_status {study_id}`**, **`study_report {study_id, user_approved?}`** (writes the report of an `interviewed` study when approved).
- **`study_follow_up {study_id, persona_id, question}`**, **`study_ask_everyone {study_id, question, user_approved}`**, **`study_ask_research {study_id, question}`**.
