# Executor

`cmd/executor` is a headless mode of this module. It runs agent turns and
one-shot model calls on the user's computer, with the user's own provider keys
and local tools, and keeps the code index of the checkouts on it. It has no
board and no store of record: the caller on the other end of the HTTP surface
is the source of truth, and what a local run would have written to its stores
reaches that caller as events. The only database it starts is a disposable
index cache (see "Local code index").

The parent that starts it is the runner, or the desktop in development. The
local edition (`cmd/agent-server`) does not use it and is unchanged.

| layer | package |
|---|---|
| process | `cmd/executor` (thin), `platform/executor` (config, providers, local tools, listener) |
| HTTP | `adapter/executorapi` (net/http, NDJSON, bearer, redaction) |
| runs | `application/executor` (validation, per-run registry and loop, events) |
| coordination tools | `port.RemoteToolConnector` → `adapter/mcp.RemoteConnector` |
| CLI tool surfaces | `port.ToolSurfaceServer` → `adapter/mcpsurface.Server` (go-sdk, streamable HTTP on loopback) |
| code index | `port.LocalCodeIndex` → `application/localindex` (the server's indexer and injector over its own store); `platform/executor` wires the embedder (`embedder.go`) and the store (`indexstore.go`) |
| post-run half | `application/executor/checkout.go`: the verification pass is `board.VerifyWorkspace` (the board's own verify step), git is `port.CheckoutGit` → `adapter/vcs/git.Checkout` |
| board runs | `platform/executor/boardruns` (what is held on disk, the calls to the cloud), `application/board` with a `LocalSession`, `adapter/runner` over the loopback, `application/localrun` (the wire) |
| repository scan | `application/executor/scan.go`: `port.RepoScanner` → `application/discovery.Scanner`, the scanner the local edition's project model runs |

## Process contract

1. The parent writes **one JSON line** on stdin and keeps stdin open. EOF on
   stdin (or SIGINT/SIGTERM) means shut down. On shutdown every run is
   cancelled, still sends its `done` frame, and the process trees runs started
   are stopped.
2. The first and only stdout line is `EXECUTOR_LISTENING http://127.0.0.1:<port>`.
   Logs go to stderr.
3. A config the executor refuses exits with status 2 before it listens.

```json
{"listen":"127.0.0.1:0","token":"<≥16 chars>","data_dir":"/…/executor","cloud_url":"https://…",
 "workspace_root":"/…/workspaces","embeddings_base_url":"http://127.0.0.1:…/v1",
 "embeddings_source":"onnx-int8","postgres_cache_dir":"/…/postgres-bin",
 "providers":[{"id":"anthropic","type":"anthropic","base_url":"","api_key":"sk-…","models":["claude-sonnet-4-5"]},
              {"id":"<uuid>","type":"openai_compatible","base_url":"https://openrouter.ai/api/v1","api_key":"…","models":["…"]}],
 "mcp_servers":[{"name":"notes","command":"/usr/local/bin/notes-mcp","args":["--stdio"],"env":{"NOTES_TOKEN":"…"}},
                {"name":"wiki","url":"https://wiki.example/mcp","headers":{"Authorization":"Bearer …"}}]}
```

- `listen` defaults to `127.0.0.1:0` and must be a loopback address.
- `token` is the bearer every route requires.
- `workspace_root` is the root the runner clones into (`repos/<repo>/task-<id>`).
  It is created if it is missing. `data_dir` is optional and is created too.
- `cloud_url` is the control plane this computer is paired with. Board runs are
  taken from its origin and reported to it alone; without it there are none.
- `providers[].type` is one of `anthropic`, `openai`, `groq`, `gemini`,
  `local`, or `openai_compatible` (aliases `endpoint` and `custom`).
  `openai_compatible` needs a `base_url`. Agent CLI types (`claude_code`, …)
  are refused, because the runner starts those itself.
- `models[0]` is the provider's default model. Optional `timeout_seconds` is
  per provider.
- Keys live only in memory. They are never logged and never put on argv, and
  `Config` prints without them.
- `mcp_servers` are the member's own MCP servers on this computer, up to 32.
  `name` is letters, digits and hyphens (at most 32, no underscore, so
  `mcp_<name>_<tool>` reads one way); each entry has a `command` (stdio, with
  optional `args` and `env`) or a `url` (http, with optional `headers`), never
  both. They are connected once at start, in parallel, each within ten
  seconds, before the listening line; one that does not connect is logged by
  name and skipped. Stdio children are `exec`ed directly (never a shell), with
  the secret `env` in their environment and nothing secret on argv. An http
  server may be on this computer or its network. Their tools are registered as
  `mcp_<name>_<tool>` in every run's registry and on every surface, with access
  `listed`: a run gets them only when its `tool_policy.allow_mcp_servers`
  names the server. They are listed in `local_tools`, their calls are
  recorded like the other local tools', and every `env` and `headers` value is
  scrubbed from every response.
- `embeddings_base_url` is the desktop embedder's OpenAI-compatible base. It
  must be on this computer (loopback IP or `localhost`): every chunk of code
  the index embeds is sent to it. Without it the index answers `not_ready`
  until `/exec/embeddings.set` names one; that route also follows the
  embedder to a new port without a restart.
- `embeddings_source` names that engine in the index provenance; empty means
  `onnx-int8` (the desktop's int8 ONNX `nomic-embed-text-v1.5`). Set `tei` (or
  another name) for any other engine, so its vectors never mix with these.
- `postgres_cache_dir` is where the index store's Postgres 17 binaries are
  (the desktop's own `postgres-bin` spares a ~30 MB download). Empty means
  `data_dir/index-pg/postgres-bin`. Without `data_dir` there is no index.

## HTTP API (loopback, `Authorization: Bearer <token>` on every route)

Errors use the runner's shape, `{"v":1,"error":{"code","message",…}}`, with
this status map:

| code | status |
|---|---|
| `bad_request` | 400 |
| `unauthorized` | 401 |
| `unsupported_method` | 404 |
| `conflict` | 409 |
| `rate_limited` | 429 |
| `cancelled` | 499 |
| `internal` | 500 |
| `upstream` | 502 |
| `not_ready` | 503 |
| `timeout` | 504 |

Provider keys, the bearer and the run's MCP token are scrubbed from every
response body and frame.

### `GET /exec/health`

Returns `{"ok":true,"version":"…","protocol":1,"active_runs":0,"local_tools":["browser_click",…]}`.

`local_tools` is what a tool surface (`mcp.open`) on this computer serves of
its own, before any coordination tool: the host and workspace tools minus the
ones a CLI has natively, plus the index-backed three when the executor has a
`data_dir`, plus the member's own MCP servers' `mcp_<name>_<tool>` tools. The runner advertises it in its `preflight.report`, so the cloud
can stop withholding those tools from runs on this computer. It is absent
when the executor serves no surfaces.

### `POST /exec/local.next`, `POST /exec/local.reply/{call_id}`

Only with a `data_dir`. The other direction: the runner asks for a call this
process wants made (`{"max_wait_ms":25000}` → 204, or 200
`{"call_id","method","params"}`) and streams its answer back with
`X-Runner-Status` and the answer's `Content-Type`. A call that was handed out
and not answered for 30 s is handed out again under the same id; `cancel` is an
ordinary call. A reply to a call nobody waits for is `bad_request`.

### `POST /exec/board.offer`, `POST /exec/board.stop`

Board runs carried out here (see "Board runs"). Both answer at once;
`board.stop` of an unknown run is 200. An offer is `bad_request` only when it
can never be taken and `not_ready` when it may be sent again. `GET /exec/health`
says `"board_runs":true` when they are served. The offer's optional
`member_uid` names whose copy of the configuration the run is made from
(`<data_dir>/board-config`); without it none is kept or used.

### `POST /exec/agent.run`

```json
{"id":"<optional: runner call id>","run_id":"r-1","kind":"board|chat",
 "agent":{"name":"backend-developer","system_prompt":"…","provider_id":"anthropic","model":"",
          "tool_policy":{"allow_tools":["read_file","run_terminal","move_board_task"]},"max_turns":0,"effort":""},
 "prompt":"…","messages":[{"role":"user","content":"…"}],
 "workspace":"repos/app/task-<id>",
 "mcp":{"url":"https://app.tasktrooper.ai/api/mcp","token":"<per-run>","server_name":"tasktrooper"},
 "index":{"repo_key":"<stable repository key>","branch":"tt/task-<id>","wait_ms":0},
 "env":{"GOTOOLCHAIN":"go1.22.1+auto","NODE_VERSION":"20.11.1"},
 "timeout_ms":0}
```

- Messages are assembled as `system_prompt`, then `messages`, then `prompt`
  (as a user turn).
- An empty `model` uses the provider's default.
- `max_turns` 0 keeps the configured limits (30 for chat, 80 for board).
- `kind: board` runs `RunTask`. `kind: chat` runs `RunStream` and streams text.
- `workspace` must already exist under `workspace_root`. With no workspace, the
  run gets no file or terminal tools.
- `index` (optional) names the code index the run reads. See "Runs that name
  an index" below.
- `env` (optional) is the repository's toolchain environment. For this run
  only, it is added to the environment of every process the run's tools start
  (`run_terminal` and the background processes it leaves), after the
  toolchain this computer resolves from the checkout's own version files, so
  the run's values win. At most 64 entries; names are `[A-Za-z_][A-Za-z0-9_]*`;
  values up to 4 KiB without NUL. `PATH` is refused (400): a PATH from the
  coordination side names another machine's directories, and this computer
  builds its own from the checkout.
- A run that fails validation, or reuses the `run_id` of a live run (409),
  gets an HTTP error and no stream.

Otherwise the answer is `200 application/x-ndjson`, flushed line by line, in
the runner's `claude.run` envelope:

```
{"v":1,"id":"r-1","event":"started"}
{"v":1,"id":"r-1","event":"event","payload":{"seq":1,"at":"…","kind":"index_progress","phase":"indexing","files_processed":40,"files_total":212}}
{"v":1,"id":"r-1","event":"event","payload":{"seq":2,"at":"…","kind":"step","step":"index_ensure","data":{"repo_key":"…","branch":"tt/task-1","status":"completed","files":212,"chunks":980,"seeded_from":"base","duration_ms":5120}}}
{"v":1,"id":"r-1","event":"event","payload":{"seq":3,"at":"…","kind":"step","step":"index_context","data":{"repo_key":"…","branch":"tt/task-1","injected":true,"tools":3,"duration_ms":180}}}
{"v":1,"id":"r-1","event":"event","payload":{"seq":4,"at":"…","kind":"step","step":"iteration_start","data":{"iteration":1,"message_count":3}}}
{"v":1,"id":"r-1","event":"event","payload":{"seq":4,"at":"…","kind":"tool_call","call_id":"c1","name":"read_file","source":"local","arguments":"{\"path\":\"main.go\"}"}}
{"v":1,"id":"r-1","event":"event","payload":{"seq":5,"at":"…","kind":"tool_result","call_id":"c1","name":"read_file","source":"local","is_error":false,"content":"…","duration_ms":3}}
{"v":1,"id":"r-1","event":"event","payload":{"seq":6,"at":"…","kind":"usage","provider_id":"anthropic","model":"claude-sonnet-4-5","prompt_tokens":812,"completion_tokens":40,"total_tokens":852}}
{"v":1,"id":"r-1","event":"event","payload":{"seq":9,"at":"…","kind":"text","delta":"Done"}}
{"v":1,"id":"r-1","event":"done","ok":true,"result":{"final_text":"…","usage":{"llm_calls":3,"prompt_tokens":…,"completion_tokens":…,"total_tokens":…,"cache_read_tokens":0,"cache_write_tokens":0},"tool_usage":["list_board_tasks","read_file"],"tool_counts":{"read_file":1,"list_board_tasks":1},"duration_ms":4210}}
{"v":1,"id":"r-1","event":"done","ok":false,"error":{"code":"budget_exhausted","message":"…","partial":"…","run":{"usage":{…},"tool_usage":[…],"duration_ms":…}}}
```

- `id` is the request's `id` when given (so a stream the runner forwards
  unchanged matches the cloud's call id), otherwise the `run_id`.
- `seq` is the order on the wire.
- Behind a runner (`desktop/runner`), this stream is part of a **durable
  run**: the runner keeps its own connection to this route open when the
  cloud's stream or tunnel drops, so a dropped tunnel does not cancel the run
  here; only `/exec/cancel`, `timeout_ms` and shutdown do. The runner adds
  its own top-level `seq` to every frame (the payload's `seq` is untouched),
  buffers the frames, and serves them again through its `run.attach`. See
  "Durable runs" in `desktop/runner/CLAUDE.md`.
- Event kinds:
  - `step` is every activity step the loop records, with the same type and
    payload a local run stores.
  - `tool_call` and `tool_result` carry `source` `local` or `remote`. Content
    is capped at 4000 characters, with `truncated` set when cut.
  - `attachment` is one per image a tool result carries (a screenshot), sent
    right after that call's `tool_result`: `{call_id, mime, size, data_base64}`,
    `size` being the decoded bytes. Above 2 MB the data is left out and the
    frame is `{call_id, mime, size, too_large: true}`. The image still reaches
    the model either way; the frame is what lets the caller archive it and
    cite it as evidence.
  - `text` is a streamed delta, or `segment_break: true` (chat only).
  - `usage` is one per model call, including summaries, the wrap-up and a
    chat run's index query rewrite.
  - `index_progress` is the run's own index pass (only for a run that names an
    index and has a workspace): `phase` (`store`, `waiting`, `seeded`,
    `indexing`), `files_processed`/`files_total` while indexing,
    `seeded_from` when seeded. At most one indexing count per 250 ms.
- `done` comes exactly once.
  - `result.tool_usage` lists the tools that **succeeded** at least once. The
    caller's evidence gates read it. `tool_errors` counts failures.
  - On failure, `error.run` carries the same summary.
  - `budget_exhausted` adds the loop's wrap-up as `partial`.
  - `rate_limited` adds `retry_after_ms`.
  - `clarification` and `resource_block` ride on a successful result when the
    loop stopped for one.
- Failure codes: `cancelled`, `timeout`, `upstream` (provider or coordination
  endpoint), `rate_limited`, `budget_exhausted`, `bad_request`, `internal`.
- `/exec/cancel`, the caller disconnecting, a write failure, `timeout_ms` and
  shutdown all cancel the run.

### `POST /exec/llm.complete`

Request: `{"provider_id","model","system","messages":[{role,content}],"max_tokens","response_format"?,"timeout_ms"?}`.

Response: `{"text","usage":{prompt_tokens,…},"stop_reason"}`.

This is a one-shot call with no tools. Use it for titles, commit messages,
summaries, query rewrites, and planner steps (`response_format` takes the
domain JSON / JSON-schema format).

### `POST /exec/cancel`

Request: `{"run_id":"r-1"}`, or `{"id":"<stream id>"}` so a runner can forward
its own cancel body. An index pass, a verification or a scan is cancelled by
`{"id":"<its stream id>"}`.

Response: `{"v":1,"run_id":"r-1","cancelled":true|false}`. A run that already
ended answers `false` and is not an error.

### `POST /exec/index.ensure`

Brings the index of one checkout up to date. A run that names an index does
this itself, so this route is for a caller that wants an index ready ahead of
a run, or a progress bar.

```json
{"id":"<optional stream id>","workspace":"repos/app/task-1","repo_key":"<stable repository key>","branch":"tt/task-1"}
```

- `workspace` is the checkout, relative to `workspace_root`, and must exist.
- `repo_key` is the caller's stable key for the repository (the cloud's
  repository id). Up to 200 characters, no control characters.
- `branch` empty is the repository's base index. A task branch gets an index
  of its own (git-safe name, up to 255 characters).
- `id` defaults to `index:<repo_key>@<branch>`. A second pass under the same
  id while one runs is 409; a pass of the same index under another id (a run's
  own pass, say) waits for the first, then finds little left to do.

The answer is the `agent.run` envelope: `started`, `index_progress` events,
then one `done` whose `result` is the index state:

```
{"v":1,"id":"index:app@tt/task-1","event":"started"}
{"v":1,"id":"index:app@tt/task-1","event":"event","payload":{"seq":1,"at":"…","kind":"index_progress","phase":"store"}}
{"v":1,"id":"index:app@tt/task-1","event":"event","payload":{"seq":2,"at":"…","kind":"index_progress","phase":"seeded","seeded_from":"base"}}
{"v":1,"id":"index:app@tt/task-1","event":"event","payload":{"seq":3,"at":"…","kind":"index_progress","phase":"indexing","files_processed":1,"files_total":1}}
{"v":1,"id":"index:app@tt/task-1","event":"done","ok":true,"result":{"repo_key":"app","branch":"tt/task-1","status":"completed","files":212,"chunks":980,"symbols":450,"commit_sha":"…","embedding_model":"nomic-embed-text-v1.5@onnx-int8","embedding_dims":768,"seeded_from":"base","duration_ms":5120}}
```

- Only files whose bytes changed since the last pass are embedded again; an
  unchanged checkout embeds nothing.
- `seeded_from` is `base` when a new branch index started from the
  repository's base index, or `branch:<name>` when there was no usable base and
  it started from the most recently indexed branch of the same repository.
- Failure codes: `bad_request`, `not_ready` (no embedder or no `data_dir`),
  `upstream` (the embedder failed), `cancelled`, `internal`.

### `POST /exec/index.search`

Request: `{"repo_key","branch"?,"query","k"?}`. `k` defaults to 5 and is
capped at 50.

Response (hybrid search: vector similarity fused with trigram text matches):

```json
{"index":{"repo_key":"app","branch":"tt/task-1","status":"completed","files":212,"chunks":980,"symbols":450,"embedding_model":"nomic-embed-text-v1.5@onnx-int8","embedding_dims":768},
 "results":[{"path":"auth/refresh.go","symbol":"RefreshToken","kind":"function","language":"go","signature":"func RefreshToken(…) (…)","start_line":12,"end_line":40,"score":0.031,"snippet":"func RefreshToken(…"}]}
```

- A branch searches its own index once it is complete, the base index until
  then; `index.branch` says which one answered.
- `not_ready` (503): no finished index for the repository, or one built with
  another embedding model or engine (run `index.ensure` again), or no embedder.
- `score` is the fused rank score, comparable within one answer only.

### `POST /exec/index.start`

Starts one checkout's pass and answers as soon as it has started. The request
is `index.ensure`'s (`workspace`, `repo_key`, `branch`), validated the same
way; an `id` in it is ignored.

```json
{"v":1,"id":"index:<repo_key>@<branch>","started":true}
```

- The pass is this process's, not the call's: it runs under the executor's
  life, so the caller holds nothing open for its length and going away does
  not end it. Only `index.cancel`, `/exec/cancel` under its `id`, and shutdown
  stop it. It is what a person's Reindex starts, far away, through the runner.
- A pass already running under that `id` is not started again: the answer is
  `started: false` with the same `id`, not an error.
- A computer that cannot index at all (no embedder, no `data_dir`) answers
  `not_ready` before anything starts. Anything the pass meets later (the
  embedder failing, say) is `index.status`'s `error`.

### `POST /exec/index.status`

Request: `{"repo_key","branch"?}`. Reads one index without a pass; it needs
the store (`data_dir`), not the embedder.

```json
{"v":1,"repo_key":"…","branch":"","status":"running","files":212,"chunks":980,"symbols":450,
 "commit_sha":"…","embedding_model":"nomic-embed-text-v1.5@onnx-int8","embedding_dims":768,
 "found":true,"running":true,"phase":"indexing","files_processed":40,"files_total":212,
 "indexed_at":"…","embedding_stale":false,"error":""}
```

- `found` is false when this computer never built that index; the counts are
  then zero.
- `running` is a pass over it in progress, whoever started it: `index.start`,
  `index.ensure`, or a run's own pass. `status` is then `running`, and
  `phase` and the file counts are the pass's last report (`waiting` for
  another pass, `seeded`, `indexing`).
- A row a pass left `running` when the executor stopped reads `failed`, with
  an `error` saying the next pass continues where it stopped.
- `error` is why the last pass ended without finishing, including one that
  failed before it reached the index (the embedder refused, say); a pass that
  succeeds clears it.
- `embedding_stale` is a completed index built with another embedding model
  or engine than this computer's now: searches refuse it until the next pass
  re-embeds it whole.

### `POST /exec/index.cancel`

Request: `{"repo_key","branch"?}`. Stops the pass `index.start` or
`index.ensure` runs over that index under its default id. Answer:
`{"v":1,"id":"index:<repo_key>@<branch>","cancelled":true|false}`; no pass is
`false`, not an error. A run's own pass is not stopped this way: the run is
waiting on it. The files a stopped pass finished keep their rows and hashes.

### `POST /exec/embeddings.set`

Moves the index to the embedding engine's new address. The desktop restarts
its embedder on another port now and then; the executor runs on, and so do its
runs.

Request: `{"embeddings_base_url":"http://127.0.0.1:<port>/v1","embeddings_source":""}`.
Response: `{"v":1,"embeddings_base_url":"…","embeddings_source":"onnx-int8"}`.

- The same loopback rule as the config applies (400 otherwise). An empty URL
  leaves no engine: index calls answer `not_ready` until the next set.
- The model is asked again at the new address. Same model and engine, same
  provenance: nothing is re-embedded. Another `embeddings_source` makes every
  index stale, and each is re-embedded whole on its next pass.
- A call in flight finishes against the old address; the indexer retries a
  refused connection, which reaches the new one.

### `POST /exec/ghrunner.{prepare,start,status,stop}`

This computer's GitHub Actions runners, for a cloud that holds the GitHub
connection but must not run a repository's code itself (the company edition).
The cloud decides what should run and mints each runner's one-job config
(`generate-jitconfig`); the executor installs the runner, starts it with that
config, reports how it is doing and stops it. Nothing here calls GitHub. It
needs `data_dir` (runners unpack under `data_dir/github-runner`); without it
every call answers 503 `not_ready`. Each call is one document; a runner lives
under its own life, so a cloud that restarts finds it going.

- `prepare` `{"repo":"owner/name"}` unpacks the pinned runner for the repository in
  the background and answers at once with the status; its state is `preparing`,
  then `ready` (or `failed` with `error`).
- `start` `{"repo","jit_config"}` runs a runner with the base64 config in
  `ACTIONS_RUNNER_INPUT_JITCONFIG` (never argv, and the child gets the `childenv`
  allowlist, not this process's environment). 503 `not_ready` before `prepare`
  finished, 409 `conflict` while one is already going for the repository. The
  config is never echoed, not even in an error.
- `status` `{}` answers `{"supported","labels","version","repos":[{"repo","state",
  "job","last_job","last_result","last_finished_at","took_job","output","error"}]}`.
  `state` is `preparing`, `ready`, `starting`, `idle` (listening), `busy`,
  `exited` or `failed`. A runner is one-shot: after it takes a job it removes itself and
  the state is `exited` with `took_job`; the cloud starts the next with a new config.
- `stop` `{"repo","remove"?}` ends the runner, a job in progress included, and with
  `remove` deletes its install.

The runner (`desktop/runner`) forwards the four as `/ghrunner.*` documents. The
local edition does not use them: `ghrunner.Manager` runs the same `ghrunner.Local`
launcher in process.

## The post-run half: verify, git, commit and push

A board run's agent turn is half of it. The other half — build and test the
checkout, feed a failure back into a fix round, commit, push, open the pull
request — needs the checkout, so for a run on this computer the caller drives
it here, after `agent.run`, through these routes. The caller keeps the
decisions (which checks, how many fix rounds, the commit message, the branch,
the pull request); the build, the tests and this computer's git credentials
stay on this computer. Every `workspace` is relative to `workspace_root` and
must exist.

### `POST /exec/verify`

One verification pass, exactly the board's own (`board.VerifyWorkspace`):

```json
{"id":"<optional stream id>","workspace":"repos/app/task-1",
 "commands":[{"dir":"api","argv":["go","test","./..."]}],
 "verify_command":"make check",
 "quality":{"coverage":{"enabled":true,"threshold":80},"mutation":{"enabled":false}},
 "env":{"GOTOOLCHAIN":"go1.24.3"},
 "timeout_ms":0}
```

- The checks are picked as a board run picks them: `commands` (the project
  model's required checks, each run in `dir` under the checkout) when there
  are any, else `verify_command` (the repository's own, split on spaces),
  else what the checkout's build files declare (`go.mod` → build and vet,
  `package.json`'s `build` script, `Cargo.toml`, …). Sending neither is "auto".
  An npm install runs first where a `package-lock.json` has no
  `node_modules`; when it fails, the pass reports nothing rather than a
  failure.
- Each stage runs with the toolchain this computer resolves from the
  checkout's own version files, then `env` (the same rules as `agent.run`'s:
  no `PATH`).
- `quality` runs the coverage and mutation gates the repository enforces once
  the build passes, and reports the ones it has but does not enforce in
  `result.advisory` (the caller may measure those after the hand-off).
  Without it nothing beyond the build runs.
- `id` defaults to `verify:<workspace>`. One pass per checkout at a time: a
  second one, or a second one under the same id, is 409.
- `timeout_ms` bounds the whole pass; each stage also has its own (5 minutes,
  15 for an install).

The answer is the `agent.run` envelope: `started`, `verify_stage` events
(`phase` `started` then `finished`, with `outcome` `passed` | `failed` |
`unverified`, `exit_code`, `duration_ms`), `verify_output` events (the stage's
stdout and stderr as they come, in chunks of at most 16 KiB, at most 256 KiB
per stage, then one `truncated: true`), and one `done`:

```
{"v":1,"id":"c-7","event":"started"}
{"v":1,"id":"c-7","event":"event","payload":{"seq":1,"at":"…","kind":"verify_stage","phase":"started","name":"check:api:go","dir":"api","command":["go","test","./..."]}}
{"v":1,"id":"c-7","event":"event","payload":{"seq":2,"at":"…","kind":"verify_output","stage":"check:api:go","data":"--- FAIL: TestRefresh…"}}
{"v":1,"id":"c-7","event":"event","payload":{"seq":3,"at":"…","kind":"verify_stage","phase":"finished","name":"check:api:go","dir":"api","command":["go","test","./..."],"outcome":"failed","exit_code":1,"duration_ms":5120}}
{"v":1,"id":"c-7","event":"done","ok":true,"result":{"passed":false,"report":"$ go test ./...\n--- FAIL: TestRefresh…","stages":[…],"advisory":{"coverage":false,"mutation":false},"duration_ms":5190}}
```

- A failing build is a verdict, not a failed call: `ok` is true and
  `result.passed` false. `result.report` is what the board hands a fix round
  (each failing command and the tail of its output); on a pass it carries the
  notes (`[unverified] …` for a tool that is not installed here, coverage
  figures).
- Failure codes: `bad_request`, `conflict`, `cancelled`, `timeout`.

### `POST /exec/git.status`, `git.diff`, `git.log`

One document each way. Request `{"workspace", "timeout_ms"?}` plus:

| route | request | answer |
|---|---|---|
| `git.status` | — | `{"branch","head","upstream","ahead","behind","clean","files":[{"path","orig_path"?,"index","worktree"}]}` (`branch` empty when detached, `index`/`worktree` the porcelain letters, `?` untracked) |
| `git.diff` | `base`?, `name_only`?, `max_bytes`? | `{"base","files":[…],"stat","patch","truncated"}` |
| `git.log` | `base`?, `limit`? | `{"commits":[{"sha","subject","author","date"}]}` |

- `git.diff` with no `base` is the task's whole change: the working tree
  against its merge-base with the remote's default branch (`origin/HEAD`,
  else `origin/main`, `origin/master`), the diff a hand-off is judged on.
  `"base":"HEAD"` is the uncommitted changes alone. `files` is `--name-only`;
  `patch` is capped at `max_bytes` (256 KiB, at most 4 MiB). No base to
  compare with answers an empty `base` and no files.
- `git.log` is the newest `limit` commits (20, at most 200) of HEAD, or of
  `base..HEAD`.
- A `base` is a revision name that cannot begin with a dash; anything else is
  `bad_request`, and so is a workspace that is not a git checkout.

### `POST /exec/commit_push`

```json
{"workspace":"repos/app/task-1","message":"feat(auth): refresh tokens (tt-12)","branch":"feature/tt-12","github_token":"<optional>"}
```

Commits everything the working tree holds (`git add -A`) onto `branch` and
pushes it to origin (`git push -u origin HEAD`).

- **The branch is cut here when it does not exist**, from what is checked out
  with the working tree carried along: a task's first run starts on the
  default branch when the task branch is not on origin yet. A checkout on
  another branch while `branch` exists here too is `conflict` and nothing is
  touched — switching would leave that work behind. `branch` may not be the
  remote's default branch (`conflict`), and must be a branch name that cannot
  begin with a dash.
- **Credentials are this computer's own.** `github_token`, when sent, reaches
  git only as `GIT_CONFIG_COUNT`/`GIT_CONFIG_KEY_0`/`GIT_CONFIG_VALUE_0`
  (`http.https://github.com/.extraheader`) in the push's environment — never
  argv, never the checkout's config — and the commit is authored as that
  token's GitHub user; it is scrubbed out of the answer. Without one, git uses
  whatever this computer's own login is.
- Nothing to commit is not an error: the branch is still pushed.

Answer: `{"branch","branch_created","head_before","head","committed","subject","files":[…]}`
— `files` is the task's changed files after the commit, `subject` the head
commit's.

Failure codes: `bad_request`, `conflict`, `upstream` (the push failed; with
`"reason":"workflow_scope"` when GitHub refused it because the token may not
change `.github/workflows` — nothing but a better token helps), `timeout`
(10 minutes by default), `cancelled`.

## The repository scan

The project model (components, the checks that verify them, links, deploy
signals, git facts) is built from a scan of a checkout. For a checkout on
this computer the caller asks for the scan here and keeps the model itself:
the code is read on this computer, and only the scan's result leaves it.

### `POST /exec/scan`

```json
{"id":"<optional stream id>","workspace":"repos/app/default","timeout_ms":0}
```

- `workspace` is the checkout, relative to `workspace_root`, under the same
  rules as the post-run routes': it must exist, and a path that leaves the
  root is `bad_request`.
- It runs the scanner the local edition's project model runs
  (`application/discovery`), over the working tree as it is: nothing is
  fetched, checked out or written.
- `id` defaults to `scan:<workspace>`. One scan per checkout at a time: a
  second one, or a second one under the same id, is 409.
- `timeout_ms` bounds the scan; 0 is ten minutes.

The answer is the `agent.run` envelope: `started`, a `scan_stage` event each
time the scanner reports a stage (`stage`, `done`, `summary` — a
`domain.ScanEvent`, with `at` in the header), and one `done` whose `result`
is the `domain.ScanResult`:

```
{"v":1,"id":"c-9","event":"started"}
{"v":1,"id":"c-9","event":"event","payload":{"seq":1,"at":"…","kind":"scan_stage","stage":"inventory","done":false}}
{"v":1,"id":"c-9","event":"event","payload":{"seq":2,"at":"…","kind":"scan_stage","stage":"inventory","done":true,"summary":"212 files listed via git"}}
{"v":1,"id":"c-9","event":"event","payload":{"seq":3,"at":"…","kind":"scan_stage","stage":"shape","done":false}}
…
{"v":1,"id":"c-9","event":"done","ok":true,"result":{"shape":"single","file_count":212,"languages":[…],"components":[…],"checks":[…],"links":[…],"deploy_signals":[…],"git":{"default_branch":"main","head_sha":"…","remote_slug":"…"},"warnings":[…]}}
```

- The stages are the scanner's own (`inventory`, `shape`, `components`,
  `stack`, `checks`, `links`, `deploy`); `match` is the caller's, after it
  has the result.
- Failure codes: `bad_request`, `conflict`, `not_ready` (an executor built
  without a scanner), `cancelled`, `timeout`, `internal` (the checkout could
  not be read).

### `POST /exec/mcp.open`

A tool surface for one agent CLI run (Claude Code, OpenCode, Cursor) that the
runner starts on this computer: a streamable-HTTP MCP server on loopback,
behind a bearer of its own, serving this computer's tools rooted at the run's
workspace and the coordination endpoint's tools proxied over one MCP session
with the run's own cloud bearer. The runner writes the CLI's MCP config with
this surface's URL and token in place of the cloud's.

```json
{"run_id":"cli-91","workspace":"repos/app/task-1",
 "tool_policy":{"allow_tools":["codebase_search","browser_*","list_board_tasks"]},
 "cloud_mcp":{"url":"https://app.tasktrooper.ai/api/mcp","token":"<per-run>","server_name":"tasktrooper"},
 "index":{"repo_key":"<stable repository key>","branch":"tt/task-1","wait_ms":0},
 "env":{"GOTOOLCHAIN":"go1.22.1+auto"},
 "timeout_ms":3600000}
```

```json
{"v":1,"run_id":"cli-91","url":"http://127.0.0.1:52817/mcp","token":"<fresh 64 hex>",
 "server_name":"tasktrooper","tools":["browser_click","codebase_search","list_board_tasks"]}
```

- Only `run_id` is required. A second open of a live `run_id` is 409.
- **The tools.** The coordination endpoint's first (minus the withheld list in
  "Tools of a run"), this computer's on top — **local wins a name clash** —
  and the index-backed three last. The tools a CLI has natively (`read_file`,
  `write_file`, `edit_file`, `edit_lines`, `delete_file`, `move_file`,
  `grep_code`, `get_repo_tree`, `run_terminal`) are not served, from either
  side, as the server's own `/mcp` does not serve them to a CLI. Workspace
  tools come only with a `workspace`. Descriptions are the catalog's, as for
  a run.
- **`tool_policy`** decides what `tools/list` offers and what `tools/call`
  runs (`registry.DefinitionsForPolicy` / `ExecuteWithPolicy`), the same
  rule a run's loop applies. The coordination endpoint still applies its own
  token's policy to what it serves.
- **`index`** (optional) starts the checkout's pass in the background and
  attaches the index; `wait_ms` above 0 waits for the pass up to that long
  (at most thirty minutes), otherwise the surface searches the base index
  until the branch's own is complete. Without an index, or with one that
  cannot be read, the surface opens without the index-backed tools.
- **`env`** is the run's toolchain environment for the processes the
  surface's tools start, under `agent.run`'s rules.
- **Calls** run under the run's context — workspace, environment, process
  scope `mcp:<run_id>`, index — and end early when their own request does.
- **It lasts** until `mcp.close`, `timeout_ms`, or executor shutdown, whatever
  happens to the request that opened it. Closing it closes the listener and
  the coordination session and kills the process trees its tools left.
- **Tokens.** The answer carries the surface's own bearer and never the
  cloud's; neither is logged. A refusal is scrubbed of the cloud token.
- Failure codes: `bad_request`, `conflict`, `not_ready` (no surface server),
  `upstream` (the coordination endpoint could not be reached), `cancelled`
  (shutdown), `internal`.

### `POST /exec/mcp.close`

Request: `{"run_id":"cli-91"}`. Response: `{"v":1,"run_id":"cli-91","closed":true|false}`.
A surface that already closed (its timeout, say) answers `false` and is not an
error.

### `POST /exec/mcp.calls`

Request: `{"run_id":"cli-91","after":0}`. Response:

```json
{"v":1,"run_id":"cli-91","calls":[{"n":1,"name":"browser_click","is_error":false,"duration_ms":412}],"next":1}
```

What a CLI called on this run's surface, recorded by the executor for each tool
**it serves itself** (this computer's tools and the member's `mcp_*` tools; the
coordination endpoint's are the cloud's to count). `n` counts from 1 per
surface; `after` is the last `n` the caller has, and `next` the cursor to ask
with next time, so a call is reported once. The log is bounded (4096 calls):
`dropped` says how many were forgotten before `after`. A surface that is not
open answers `"closed":true` with no calls, not an error. The runner emits each
call into the CLI run's stream as
`{"event":"event","payload":{"kind":"tool_call","source":"local","name":…,"is_error":…,"duration_ms":…}}`.

## Runs that name an index

With `index` on `agent.run`:

1. **Pass.** If the run has a workspace, its checkout is indexed first
   (incrementally, exactly as `index.ensure` does), with `index_progress`
   events and then an `index_ensure` step. The run waits for the pass up to
   `index.wait_ms` (default three minutes, at most thirty). A pass that takes
   longer goes on in the background, and the step says `still_indexing`; it
   also outlives the run, so the next run finds the index ready. Only shutdown
   stops it.
2. **Context.** The index context the server's own runs get (relevant chunks,
   repository tree, symbol skeleton) is injected before the first turn: after
   the history for a board run, before the turn being answered for a chat. A
   chat rewrites its query with the run's own provider and model (metered like
   any other call); a board run does not rewrite, and nothing else is called.
   An `index_context` step reports it.
3. **Tools.** `codebase_search`, `expand_symbol_context` and
   `get_symbol_skeleton` (by symbol as well as by file) are served from this
   computer's index, scoped to the run's repository and branch: the branch's
   own index once complete, the base index until then.

None of this can fail the run. No embedder, a failed pass, or no finished
index make the run go on without context or index tools, and the
`index_ensure` / `index_context` step carries the `error`.

## Local code index

| piece | how |
|---|---|
| store | the executor's own embedded Postgres 17, started on first use under `data_dir/index-pg` (cluster in `postgres/`, scratch in `runtime/`), on a free loopback port. It never touches the local edition's `DATA_DIR/postgres`, and a cluster left running by a crash is restarted on the next start (its password went with the process that set it). The normal migrations run, and `postgres.IndexStore` is the store: chunks, symbols, edges, file hashes, pgvector when available. Each `repo_key` gets a placeholder `repositories` row keyed by a stable UUID derived from the key. It is a cache: deleting `index-pg` costs one full pass per repository. |
| indexer | the server's `indexer.Service` (tree-sitter chunks of at most 150 lines, each embedded from at most 4,000 characters; incremental by content hash, with a git-diff shortcut). |
| embedder | `embeddings_base_url`, pinned to the one model its `/v1/models` lists (asked again until it answers). Every index is stamped `model@source`, e.g. `nomic-embed-text-v1.5@onnx-int8`; a search against an index stamped otherwise is `not_ready`, and the next pass re-embeds it whole. |
| branches | a task branch's first pass copies the base index's rows (and their provenance), then embeds only the files that differ. With no usable base, the most recently indexed branch of the same repository is copied instead. A base index built with another model or engine is dropped rather than copied. Each repository keeps its 8 most recently indexed branch indexes. |
| search | the server's hybrid search (`SearchChunksHybrid`) and injector (`indexer.Injector`). |

Code and vectors never leave the computer: the embedder must be on loopback,
and nothing in the index is sent anywhere but to a run's own model as context
or tool output.

A lighter store is possible: a single file per repository (chunks, hashes and
vectors in Go, brute-force cosine) would drop the second Postgres. It is not
built: the Postgres path reuses the server's store, indexer, hybrid search and
their tests unchanged.

## Tools of a run

The run's registry is built in this order:

1. The coordination endpoint's tools from `mcp.url`/`mcp.token` (`adapter/mcp`
   streamable HTTP client), under the names the endpoint serves them by.
2. This computer's tools on top. On a name clash **local wins**.

The tools are:

- **Local, with a workspace:** `read_file`, `write_file`, `edit_file`,
  `edit_lines`, `delete_file`, `move_file`, `grep_code`, `get_repo_tree`,
  `get_symbol_skeleton` (by file), `run_terminal` (confined to
  `workspace_root`, working dir injected from the run), `download_file`.
- **Local, always:** `fetch_url`, `http_request`, `web_search`, `browser_*`.
- **Local, when the run names an index:** `codebase_search`,
  `expand_symbol_context`, and `get_symbol_skeleton` by symbol (it replaces
  the by-file one).
- **Withheld from the remote side:** `download_file`, `start_task_preview`,
  `commit_task_changes`, `deploy_release`, `codebase_search`,
  `expand_symbol_context`, `get_symbol_skeleton`, `browser_*` and
  `mcp_filesystem_*`. Served from the cloud, these would act on the server's
  disk, processes or index. The index-backed three are withheld even when the
  run names no index: such a run goes without them rather than search an index
  of another copy of the code.

The agent's `tool_policy` decides the remaining tools as usual. `ask_user` and
other clarifications come from the endpoint, which records them itself.

## How the loop's dependencies are met without a store

| loop dependency | executor |
|---|---|
| `port.LLMClient` | in-memory `llm.MultiProviderClient` keyed by provider id, wrapped per run to meter usage into `usage` events and totals |
| `port.ToolRegistry` | per-run `registry.New()` + `WorkspaceRegistry`, wrapped to emit `tool_call`/`tool_result` |
| history budget, model limits, summariser, run token cap | from the embedded `config.yml`. Limits resolve the provider id to its wire type |
| activity (`activity.FromContext`) | an `ActivityStore` whose `AppendStep` emits a `step` event and keeps nothing |
| screenshot archiver | none: images still go to the model, but get no attachment ids |
| auditing / action-recording registries | none: the coordination endpoint audits the board tools it executes |
| tool-usage tracker | `registry.ContextWithToolUsage`, read into `done.tool_usage` |
| background processes | `proctree` scope per run, killed when the run ends |

## Board runs

In account mode the cloud may offer a board run to this computer. The executor
then carries it out with the board's own runner (`board.Runner.RunLocal`) and
calls the cloud only to claim the run, to write to the board and to settle it.

- **The way in** is `board.offer`, passed on by the runner after it has checked
  that the run reports to the control plane it is paired with. The offer carries
  a token for that one run. What the run may do is stored in the cloud when it is
  claimed: this process sends no policy, actor, task or agent id, and nothing is
  enforced on its word.
- **The way out to the computer** is the local channel. `adapter/runner.Loopback`
  queues calls, the runner fetches them with `local.next` and streams the answers
  back with `local.reply`, so git, verify and the CLIs are the runner's own.
- **What is kept.** One file per held run under `data_dir/board-runs`, mode 0600:
  the offer with its token, the step the run has reached, its CLI session. It
  goes when the run is settled. A restart claims the held runs again and goes on
  in the same session. Nothing is started on this computer without a claim.
- **Its steps stay here.** The Runner gets a file-backed `port.ActivityStore`
  (`boardruns/activity.go`), so what the CLIs and the loop record as session
  steps is appended to `board-runs/<run_id>.activity.jsonl`, 0600, one JSON
  line a step: the server's `SessionStep` fields plus `seq`, counted from 1 and
  carried on after a restart. A session's end is a line `{seq, ended, at}`. The
  file is made when the run is carried out, before its first step, and goes
  with the held file; a start removes those no held run has. It is for this
  computer's own app (`desktop/src/main/runner/run-activity.ts`) and nothing
  of it is sent to the cloud: the run's `session_run_id` there stays empty.
  Bounded and scrubbed: text over 16 KB in a step is cut, a step over 256 KB
  keeps only `{"truncated":true}`, at 4 MB one `activity_truncated` step is
  written and the rest dropped, and every line passes
  `executorapi.NewRedactor` over the provider keys, the member's MCP secrets,
  the executor's token, the run's own token and its clone credential. A step
  that cannot be written is dropped at debug level; the run never waits for
  one or fails with one.
- **The prompt is made here.** A claim carries what is read for that run alone
  (`board.LocalFresh`) and the parts of its configuration this computer does not
  have: agent, skills, rules, repository, workflow, settings, tool definitions
  (`board.LocalConfig`). `board.AssembleLocal` selects and renders; it reads
  nothing. The copy is `<data_dir>/board-config` (`boardruns/copies.go`): parts
  named by their SHA-256, 0600, one directory per server, company and member.
  Nothing in it is used but by a hash the claim's answer leads to, so what was
  changed or cut short on disk is asked for again. It goes after 30 days without
  use, when this computer signs out or is turned away
  (`desktop/src/main/runner/board-config.ts`), and when the cloud says the member
  has left. The tool policy is always the claim's own; a run goes on under the
  configuration it began with only when the cloud names the same one.
- **GitHub is read here** (`boardruns/github.go`). The run's own pull request
  (`get_task_pull_request`) is read with the credential the run's checkout is
  cloned and pushed with. It stays in this process: no agent process has it in
  its environment, its arguments or a file, and the person's own login is not
  used. Reads are conditional (an unchanged answer costs nothing of the rate
  limit), kept 30 s, and 3 min after 20 of them in one run. One look takes 15 s
  at most, and a GitHub that did not answer is left alone for 3 min. What cannot
  be read here goes to the cloud: another task, another host, no credential, a
  refusal, a part that failed, a record older than 3 min, no pull request, one
  that is not open. `get_pipeline_status` is the cloud's record; its last answer
  about the run's own task stands while the checks on GitHub are unchanged, 5 min
  at most, and "no pipeline" is never kept. Nothing read before a write ended is
  kept after it. An open pull request of the run's branch is not ensured again.
  None of it decides anything: a merge, a done stamp, a verdict and the pull
  request on the record are the cloud's, which asks GitHub itself.
- **Device tools** (`boardruns/devices.go`, `drive.go`): a claim may name the
  `mobile_*` tools the run has and the apps they may open. They drive a simulator
  or emulator already running on this computer, through the runner's
  `mobile.drive`, and only with the person's leave (desktop/CLAUDE.md). A device
  somebody has a session on is not taken, only the run's own app is looked at, and
  nothing on it is ever emptied or removed: while an app another company's run
  opened is on it, it is refused. A screenshot leaves the
  computer only when the run attaches it.
- **Only with a `data_dir`**, and only for a runner that polls `local.next`.
  `board_runs` in `GET /exec/health` says so.

### Local edition

`cmd/agent-server` starts none of this. `board.Runner.local` is nil there and is
the only switch: every remote branch in `application/board` asks it first, and
`domain.ExecutorRouted` is always false. `TestLocalRunNeverTouchesRemoteCheckouts`
holds that.

### Kept equal, and what differs on purpose

The packages sit where the hosted server has them, so a change there can be
copied file by file. Left out here, because only a server that serves many
people needs it:

| here | left out |
|---|---|
| `application/localrun` | offers, claims, the grant, the HTTP service and its store; only the wire types, the configuration parts and the reads stay |
| `application/board` | run queue, slots, run offers, stage gates, roster, the pull request calls of the server, its resume sweep, and what reads a configuration from the database (`GatherLocal`); `SetMemberResolution` takes only the people reader |
| `adapter/vcs/github` | tracing on the HTTP client, the pull request of a branch; `WithClient` and the conditional client are the same |
| `application/board` (`taskpr.go`) | the repository record names the GitHub repository only where there is no git; with one, the local edition resolves it as it always did |
| `platform/executor/boardruns` (GitHub reads) | the tests that need the server: a run's calls counted, and a computer that says otherwise for each decision |
| `platform/executor/boardruns` (device tools) | the tests that need the server: calls of a mobile run, attachments and their count |
| `application/board` (`local_run.go`) | `LocalWriteAttach` is only the wire here: storing the picture, its limits and its name are the server's |
| `adapter/runner` | call signing, settings, capabilities per tenant (one member here) |
| `adapter/executorremote` | one-shot model calls, the shared slots |
| `adapter/cli/*/remote*.go` | nothing; `remote_shared_slots.go` is there with no store behind it |
| `platform/executor/boardruns` | a tenant on the context |
| `port`, `domain` | the fields and interfaces only the server's half uses; `domain/edition_executor.go` is a stub |
