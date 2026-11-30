# TaskTrooper Desktop

The macOS app. It starts the backend, the database and the embedding engine on
this machine, serves the web UI from inside the bundle, and runs the agent CLI sessions
(Claude Code, Cursor, Antigravity or OpenCode) here. One user, one machine, no cloud.

That is **local mode**, the default. **Account mode** is optional: Settings →
Account → "Connect an account" stops the local processes and opens the account's
web app (`https://app.tasktrooper.ai`) in this window. The board, tasks and
chat then live in the account; the work still runs on this computer, through
the runner (`runner/`) and the executor it starts, with your own API keys.
"Sign out" in the account's web app comes back to local mode; local data is
never touched by either switch.

## What runs when you open it

| # | Process | Started by | Gates the window? |
|---|---|---|---|
| 1 | `embedder` | app init, always | no |
| 2 | `agent-server` (from `../server`) | the supervisor | **yes** — the UI appears when `/health` answers 200 |

The backend brings up its own Postgres, and — when Appium is installed — its own
Appium hub on `127.0.0.1:4723`, only when a mobile task needs one; it stops the
hub after 10 idle minutes. A hub already running there is used as it is. The
first launch downloads ~30 MB of Postgres binaries into
`~/Library/Application Support/TaskTrooper/postgres-bin`; the window narrates
that rather than spinning silently.

The window itself is a title bar plus a `WebContentsView` that loads
`app://tasktrooper` — the SPA in `ui/`, served out of the bundle by
`src/main/services/app-scheme.ts`. It is created only after the backend answers,
because the page reads its API base synchronously from the preload.

## Account mode

| # | Process | Started by |
|---|---|---|
| 1 | `runner` (`runner/`, Go) | the runner supervisor, once the account's web app has paired this computer |
| 2 | `executor` (`../server/cmd/executor`) | the runner, with your provider keys on its stdin |

The local backend, its Postgres and the embedder do not run. The account's web
app is loaded from its origin in a session of its own (cleared on sign-out);
the pairing token (`pairing.bin`) and provider keys (`providers.bin`) are
encrypted with the OS key store and only ever reach the runner on its stdin.
`TASKTROOPER_ACCOUNT_ORIGIN=http://127.0.0.1:<port>` points a development
build at a control plane on this machine.

## Layout

| Path | What |
|---|---|
| `src/main/` | supervisor, config, detection, updater, window, tray |
| `src/preload/` | the two bridges: the chrome's, and the SPA's |
| `src/ipc/` | channels, payload types, runtime validators |
| `src/renderer/` | the title bar, the starting screen and the failure screen |
| `src/shared/` | small UI pieces the renderer uses. No Electron, no Node |
| `embedder/` | the bundled ONNX embedding server (its own esbuild bundle) |
| `ui/` | the SPA. Built by `npm run build:ui`, staged as `Resources/web` |
| `runner/` | the account-mode runner (Go, its own module) |
| `bin/` | `agent-server` and `executor` built from `../server`, `runner` from `runner/`. Not in git |
| `scripts/` | the build scripts |

## Commands

| Command | What it does |
|---|---|
| `npm ci` | install |
| `npm run dev` | builds the backend, the embedder and (if missing) `ui/dist`, then runs Electron with the chrome on Vite |
| `npm run build` | typecheck, then bundle the chrome and the main process |
| `npm run build:server` | `go build` in `../server` into `bin/agent-server` |
| `npm run build:server:universal` | arm64 + amd64, joined with `lipo` |
| `npm run build:ui` | `npm --prefix ui run build` |
| `npm run build:embedder` | the embedder bundle into `dist/embedder` |
| `npm run build:runner` | `go build` in `runner/` into `bin/runner` (`:universal` for packaging) |
| `npm run build:executor` | `go build` of `../server/cmd/executor` into `bin/executor` (`:universal` for packaging) |
| `npm run typecheck` / `lint` / `test` | three tsconfigs, eslint 9, vitest |
| `npm run package` | all of the above plus `electron-builder --mac` |

Iterating on the SPA: `npm --prefix ui run build -- --watch` in a second
terminal, then Reload in the title bar. The window does not load a Vite dev
server — the bridge's powers are attached to the `app://tasktrooper` origin, and
`http://localhost:5173` is a different one.

## Secrets and data

Generated on first run, encrypted with `safeStorage`, stored in
`userData/local.bin`:

| Field | Used as |
|---|---|
| `api_token` | the backend's `SERVER_API_KEY`, and the bearer the UI sends. Every launch uses a new one; the stored one is what an older build reads |
| `mcp_secrets_key` | the backend's `MCP_SECRETS_KEY`. Must stay stable, or stored provider credentials stop decrypting |

Everything else lives in `userData`: `settings.json` (workspace folder, launch at
login, auto-start), `data/` (the database, RAG files, session workspaces),
`postgres-bin/` (the downloaded Postgres).

There is no sign-in, no account and no env file. `apiToken` is a bearer for a
loopback server this same process started.

## What the backend is started with

Environment, never a config file. `PORT=0` — the backend picks a free port and
prints `LISTENING http://127.0.0.1:<port>`, which is how this process learns the
API base.

| Var | Value |
|---|---|
| `PORT` | `0` |
| `DATA_DIR` | `userData/data` |
| `EMBEDDED_POSTGRES_CACHE_DIR` | `userData/postgres-bin` |
| `SECRETS_ON_STDIN` | `1` |
| `SHUTDOWN_ON_STDIN_CLOSE` | `1` |
| `CLAUDE_CODE_BIN` | the `claude` detection found |
| `EMBEDDINGS_BASE_URL` | the embedder's loopback URL, when it bound one |
| `CHROME_BIN` | only when found |
| `MOBILE_APPIUM_HUB_URL`, `APPIUM_BIN` | `http://127.0.0.1:4723` and the `appium` detection found, only when found |

The two secrets are not in it. They are the first line on the backend's stdin
(`agentServerStdin`), because a process's environment and argv are readable by
every other process of the same user, agent commands included. A server binary
older than this contract exits with "SERVER_API_KEY is required": rebuild it
(`npm run build:server`). The shell never falls back to the environment.

`DATABASE_URL` is deliberately never set: an empty DSN is what selects the
embedded Postgres.

## Preflight

`src/main/services/detect.ts` probes the machine at launch and before every
start. Required items refuse the start and the refusal names the item.

| Item | Required | Note |
|---|---|---|
| `agent-server` | yes | bundled; missing means a broken build |
| `postgres` | no | always `ok`; says the download is coming |
| `git` | yes | every task clones and commits |
| `claude`, `claude-account`, `cursor-agent`, `agy`, `opencode` | no | agent runtimes; any one of them, or an API provider, is enough. `claude-account` is separate because a free plan passes every "is it there" check and fails inside the first run |
| `chrome`, `xcode-clt`, `appium*`, `android-sdk` | no | capabilities; never block |

## Packaging and signing

`npm run package` produces a universal, hardened-runtime `.app`, ad-hoc signable
with `-c.mac.identity=-`. Signing material comes from the environment
(`CSC_LINK` / `CSC_KEY_PASSWORD`, and `APPLE_API_KEY` / `APPLE_API_KEY_ID` /
`APPLE_API_ISSUER` for notarization); with none of it set, electron-builder says
so and carries on. Never set `mac.identity: null` — that skips signing entirely
and produces "TaskTrooper is damaged and can't be opened".

`bin/agent-server` is listed under `mac.binaries` because the `.app`'s signature
does not cover it and notarization rejects an unsigned Mach-O.

## Updates

`publish: null`, so electron-builder cannot infer a feed from the git remote. A
build updates itself only if it was packaged with a `publish` configuration
passed on the command line — which is what `.github/workflows/release.yml`
does. `services/updater.ts` reads the bundled `app-update.yml` and accepts two
shapes: `provider: generic` with a trustworthy URL, and `provider: github` for
`makifbaysal/tasktrooper` and no other repository. A dev run and a plain
`npm run package` build report `unsupported`, which is the honest state.

The GitHub provider reads the releases feed unauthenticated, so it answers 404
for every install while this repository is private. That is expected rather than
broken: it is logged only under `TASKTROOPER_UPDATE_DEBUG` and never drawn as a
failed check.
