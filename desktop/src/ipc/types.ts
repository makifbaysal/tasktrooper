/**
 * The vocabulary the three Electron processes share: supervisor states, the
 * child process, the environment preflight, workspace validation.
 *
 * Electron-bound by subject matter even though it imports nothing, which is why
 * it lives here and not in `src/shared/`: nothing in `src/shared/` may know
 * that a supervisor or a preload bridge exists.
 */

// --- children ---------------------------------------------------------------

/**
 * The processes the supervisor runs, in START order.
 *
 * The embedder goes first because the backend is handed its resolved loopback
 * URL as `EMBEDDINGS_BASE_URL`, and that value has to exist before the backend
 * is spawned. The backend is the product: no window is shown until it answers
 * `/health`.
 *
 * There is no Appium child. The backend starts its own hub when a mobile tool
 * needs one and stops it when idle (`APPIUM_BIN`); a hub this app ran beside
 * it was a ~100 MB process on every machine that merely had Appium installed.
 */
export const CHILD_IDS = ["embedder", "agent-server"] as const;
/**
 * `"runner"` is account mode's one supervised child (`main/runner/`). It is
 * not in `CHILD_IDS`: that array drives the local `Supervisor`'s fixed child
 * map and `restartChild`, neither of which account mode uses —
 * `RunnerSupervisor` has its own channels (`runnerPair`, `runnerRestart`, …).
 * It is a member of `ChildId` so `ChildStatus` and `LogLine` can name it.
 */
export type ChildId = (typeof CHILD_IDS)[number] | "runner";

/**
 * The children whose health IS this app's health.
 *
 * One, and that is the point of the list existing: the embedder is a
 * capability, not a dependency. A Mac whose embedder is still downloading its
 * model runs every task that does not need embeddings yet; reporting the whole
 * supervisor as `degraded` for it would put a warning in front of somebody it
 * does not apply to.
 */
export const GATING_CHILD_IDS: readonly ChildId[] = ["agent-server"];

/**
 * One child's lifecycle.
 *
 * `starting` and `waiting-health` are separate because they fail differently
 * and the user has to be told which: a process that never spawned is a missing
 * binary, and a process that spawned but never became ready is a database or a
 * migration.
 *
 * `crashed` is a terminal observation; `restarting` is the supervisor's
 * response to it while the backoff timer runs. Keeping them apart is what lets
 * the status page say "exited 5s ago, retrying in 8s" instead of flickering.
 */
export type ChildState =
  | "idle"
  | "starting"
  | "waiting-health"
  | "healthy"
  | "crashed"
  | "restarting"
  | "stopping"
  | "stopped"
  | "failed"
  | "skipped";

export interface ChildStatus {
  id: ChildId;
  state: ChildState;
  /** Absent unless the process is currently alive. */
  pid?: number;
  /** Why it is in this state, in words meant for the user. */
  detail?: string;
  lastExitCode?: number | null;
  lastExitSignal?: string | null;
  startedAt?: number;
  exitedAt?: number;
  /** How many times the supervisor has restarted it since the last start. */
  restarts: number;
  /** Epoch ms the next restart attempt is scheduled for, while `restarting`. */
  nextRestartAt?: number;
  /**
   * False for a child this machine cannot run, or does not need to; stated on
   * Status rather than treated as a failure, with `detail` saying why. Nothing
   * sets it false since Appium stopped being a child of this app.
   */
  enabled: boolean;
}

// --- supervisor -------------------------------------------------------------

/**
 * `degraded` is the state a start script cannot represent: the process is
 * alive, but it is mid-restart or not answering, which is not "running" and is
 * emphatically not "stopped".
 */
export type SupervisorState =
  | "idle"
  | "preflight"
  | "starting"
  | "running"
  | "degraded"
  | "stopping"
  | "stopped"
  | "failed";

export interface SupervisorSnapshot {
  state: SupervisorState;
  /** Which child the current `starting`/`stopping` step is waiting on. */
  step?: ChildId;
  /** One line for a person: "starting the backend…". Narration, not a log. */
  detail?: string;
  since: number;
  children: ChildStatus[];
  /** `http://127.0.0.1:<port>` once the backend has answered. */
  apiBase?: string;
  /**
   * A blocker the user must clear. Only ever set for a REQUIRED preflight item;
   * everything optional degrades silently.
   */
  blocker?: Blocker;
  /** Account mode only — the runner's tunnel to the control plane. */
  tunnel?: TunnelStatus;
  /** Account mode only: how many simulators and emulators agents have open now. */
  devicesInUse?: number;
}

/**
 * The runner's reverse tunnel to the control plane, account mode only.
 *
 * The runner opens no port, so this is the only readiness signal it has: its
 * state arrives as a JSON log line (`main/runner/runner-log.ts` parses it).
 * `auth-failed` is terminal — the control plane rejected this computer's
 * token, and retrying changes nothing until it is paired again.
 */
export type TunnelState = "unknown" | "attached" | "detached" | "reconnecting" | "auth-failed";

export interface TunnelStatus {
  state: TunnelState;
  changedAt: number;
  /** One sentence for a person, present for `reconnecting` and `auth-failed`. */
  detail?: string;
  /** Epoch ms the next reconnect attempt is due, while `reconnecting`. */
  retryAt?: number;
  /** How many streams the tunnel served before it detached. */
  streams?: number;
}

export interface Blocker {
  /** The preflight item that failed, so the UI can scroll to it. */
  id: PreflightId;
  title: string;
  because: string;
  /** What to do about it, in words. Always present. */
  remediation: string;
  /** A command to copy, when the remediation is one. */
  command: string;
  runnable: boolean;
}

export interface LogLine {
  /** Monotonic within a session; the renderer uses it to de-duplicate. */
  seq: number;
  child: ChildId | "supervisor";
  at: number;
  stream: "stdout" | "stderr";
  text: string;
  /** Present when the line arrived as JSON and parsed (the backend only). */
  level?: string;
}

// --- what the user actually sets --------------------------------------------

/**
 * Where the product runs for this computer.
 *
 * `local`: the backend, its Postgres and the embedder run here and the window
 * shows `app://tasktrooper`. `account`: the window shows the account's web app
 * from `accountOrigin`, the local backend is stopped, and the runner (with the
 * executor) is what runs here. Chosen at runtime by `main/account/mode.ts`.
 */
export type AccountMode = "local" | "account";

/** What `account.state()` answers, and what is pushed when it changes. */
export interface AccountState {
  mode: AccountMode;
  /** The account origin: the one in use, or the one signing in would open. */
  origin: string;
  /** True while a sign-in or sign-out is under way. */
  switching: boolean;
  /** Whether this computer holds a runner pairing. */
  paired: boolean;
  /** Why the last switch failed, when it did. */
  error?: string;
  /**
   * Signed in, but running locally for now: the account's page could not be
   * reached and the member chose to carry on without it. The pairing, the
   * account's session and the persisted mode are untouched — `mode` reads
   * "local" until the member goes back or the app is launched again, which
   * tries the account first.
   */
  temporaryLocal: boolean;
}

/**
 * The entire user-facing configuration.
 *
 * Everything else this app needs — the `claude` binary, `git`, a port, a
 * database — is detected, allocated or started. A settings form for any of it
 * would be a form asking the user to tell the computer something the computer
 * can find out, and getting any of it wrong produces a failure several layers
 * from its cause.
 */
export interface UserSettings {
  /** Where Claude Code sessions clone and work. Absolute, and visible. */
  workspaceDir: string;
  launchAtLogin: boolean;
  /** Start the local backend as soon as the app launches. */
  autoConnect: boolean;
  /** Desktop notifications for board events the stakeholder must act on. */
  notifications: NotificationPreferences;
  /**
   * Local or account. Changed only by signing in or out, never by a settings
   * patch from a page.
   */
  mode: AccountMode;
  /** The account origin last signed in to; absent means the default. */
  accountOrigin?: string;
  /** The anonymous usage count. Absent means the build's default. */
  analytics?: boolean;
  /** The person's yes to agents using this computer's simulators and emulators (account mode). Absent means no. */
  agentDevices?: boolean;
}

/**
 * What the Settings switch needs to know. `available` is false in a build that
 * carries no analytics configuration (a dev build, a fork), where there is
 * nothing to switch; `forcedOff` is the environment overriding the choice.
 */
export interface AnalyticsState {
  available: boolean;
  enabled: boolean;
  forcedOff: boolean;
}

/** Whether agents may use this computer's simulators and emulators, and how many they have open. */
export interface AgentDevicesState {
  allowed: boolean;
  inUse: number;
}

/**
 * One step of a board run this computer carries out, as the executor wrote it:
 * the server's session step and its place in the run's file.
 */
export interface RunActivityStep {
  seq: number;
  id: string;
  run_id: string;
  step_type: string;
  payload: Record<string, unknown> | null;
  created_at: string;
}

/**
 * What this computer holds of one run's steps after `afterSeq`. `known` is
 * false for a run this computer does not carry out; `last` is what to ask
 * after next; `live` is false once the run's session has ended here and
 * everything it wrote has been handed over.
 */
export interface RunActivityPage {
  steps: RunActivityStep[];
  last: number;
  live: boolean;
  known: boolean;
}

/**
 * One toggle per trigger group. `humanNeeded` covers both a blocked question
 * and a blocked human-decision park — both mean the same thing to the
 * stakeholder ("the board is stuck on you"), so they share one switch.
 */
export interface NotificationPreferences {
  enabled: boolean;
  analizReview: boolean;
  humanUat: boolean;
  humanNeeded: boolean;
  agentComments: boolean;
  /** A chat turn finished replying while nobody was looking at that session. */
  agentChatReplies: boolean;
}

/**
 * Manual overrides, which exist only in the diagnostics view and only for what
 * detection actually failed to find. An override for something that was
 * detected is a way to break a working install.
 */
export interface Overrides {
  claudeBin?: string;
  gitBin?: string;
  chromeBin?: string;
  /**
   * Appium, for the one case detection genuinely cannot cover: a hub installed
   * somewhere none of the search prefixes reach. There is deliberately no
   * override for `adb`, `emulator` or `xcrun` — those live in fixed places the
   * SDK and Xcode put them, and an override for a tool that was found is a way
   * to break a working install.
   */
  appiumBin?: string;
}

// --- the preflight ----------------------------------------------------------

/**
 * The environment checklist, by id, in the order a person should fix things in.
 *
 * `claude-account` is separate from `claude` on purpose and it is the item this
 * whole list exists for. A free Claude account can install the CLI, pass every
 * "is it there" check, and then fail on the first request of a real run —
 * minutes later, inside a log the user is not reading, with a message about a
 * model rather than about a plan. Splitting "the binary is here" from "this
 * account may use it" is what lets the second one be said before the run.
 */
export const PREFLIGHT_IDS = [
  // Account mode only: the bundled runner, which stands in for `agent-server`
  // there (no local backend is started), the executor it starts, and whether
  // this computer can run an agent at all — the member's own API keys or an
  // agent CLI (`detect.ts#agentAccessItem`).
  "runner",
  "executor",
  "api-keys",
  "agent-server",
  // Never blocking: an absent Postgres is one the backend downloads on its
  // first start. It is listed so that download is a thing the user was told
  // about rather than a minute of silence.
  "postgres",
  "git",
  "claude",
  "claude-account",
  "chrome",
  "xcode-clt",
  // The mobile half, all optional. It is here for the reason the whole list is
  // here: a capability that fails at the moment somebody needs it, with no
  // earlier signal, is the failure this app exists to prevent. A QA task that
  // runs on a Mac with no Appium fails minutes in, inside a session, with a
  // connection error about a port — and the answer ("npm install -g appium")
  // could have been said before anyone pressed anything.
  "appium",
  "appium-xcuitest",
  "appium-uiautomator2",
  "android-sdk",
  // The other local agent CLIs a task can run on, all optional — which one a
  // task uses is chosen per AGENT, not per Mac. See detect.ts's probeSimpleCLI
  // for why these are binary-presence only, with no claude-account-style auth
  // split.
  "agy",
  "cursor-agent",
  "opencode",
] as const;
export type PreflightId = (typeof PREFLIGHT_IDS)[number];

/**
 * Three outcomes, not two.
 *
 * `missing` and `unusable` are different questions with different answers: a
 * `claude` that is not installed is `npm install -g`, and a `claude` that is
 * installed but signed into an account without Claude Code is a plan change.
 * Collapsing them into "not ok" is how a user ends up reinstalling a binary
 * that was never the problem.
 */
export type PreflightStatus = "ok" | "missing" | "unusable";

/** How something was found, so a surprising result can be explained. */
export type PreflightSource =
  | "path"
  | "bundled"
  | "dev-bin"
  | "homebrew"
  | "npm-prefix"
  | "home"
  | "app-bundle"
  | "override"
  | "network";

export interface PreflightItem {
  id: PreflightId;
  /** For a person, not a log: "Claude account". */
  label: string;
  /** Required items block the start. Optional ones never do. */
  required: boolean;
  status: PreflightStatus;
  /** Absolute path, or the address that answered. Present when found. */
  path?: string;
  version?: string;
  source?: PreflightSource;
  /** What was observed. Present whenever it explains the status. */
  detail?: string;
  /**
   * Exactly what to do about it, in a sentence. Present for every item that is
   * not `ok`, and absent for every item that is — a remediation on a passing
   * check is advice nobody asked for.
   */
  remediation?: string;
  /** The command form of the remediation, when there is one to copy. */
  command?: string;
}

export interface PreflightReport {
  /** Epoch ms. The report is a snapshot; a stale one must be visibly stale. */
  generatedAt: number;
  items: PreflightItem[];
  /** True when every REQUIRED item is `ok`. Starting is refused when it is not. */
  ready: boolean;
}

export interface Diagnostics {
  preflight: PreflightReport;
  workspaceDir: string;
  /** Absolute paths the supervisor resolved, for the read-only view. */
  binDir: string;
  /** Where the backend keeps the database, the RAG files and its workspaces. */
  dataDir: string;
  dataFree?: number;
  app: AppInfo;
}

// --- pairing (account mode) -------------------------------------------------

/**
 * What `POST /api/runner/pair` returns, and what the runner is configured
 * from (`main/runner/env.ts#runnerConfig`). Field names are the control
 * plane's own — a projection, never a translation, so a renamed field fails
 * loudly at the boundary instead of silently reading as empty.
 */
export interface RunnerPairingBundle {
  runner_token: string;
  tm_base_url: string;
  tenant_id: string;
  member_uid: string;
  paired_at: string;
  /** The device label this computer was paired under — a hostname, usually. */
  label: string;
}

/** The stored bundle, minus the token — what a page is allowed to see. */
export type RunnerPairingSummary = Omit<RunnerPairingBundle, "runner_token">;

// --- provider keys (account mode) ---------------------------------------------

/**
 * The provider types the key screen offers. A built-in provider's id IS its
 * type (`anthropic`, `openai`, …), so an agent in the cloud can name it
 * without knowing this computer; a custom OpenAI-compatible endpoint's id is
 * a UUID, since a member may have several.
 */
export const BUILT_IN_PROVIDER_TYPES = ["anthropic", "openai", "gemini", "groq", "local"] as const;
export const CUSTOM_PROVIDER_TYPE = "openai_compatible";
export type ProviderKeyType = (typeof BUILT_IN_PROVIDER_TYPES)[number] | typeof CUSTOM_PROVIDER_TYPE;

/** One provider as the key screen shows it: whether a key is set, never the key. */
export interface ProviderKeySummary {
  id: string;
  type: string;
  base_url?: string;
  models?: string[];
  hasKey: boolean;
}

/** Every answer of the key screen's three channels. */
export interface ProviderKeysState {
  providers: ProviderKeySummary[];
  /** True when the change restarted the runner (and the executor) to take effect. */
  runnerRestarting: boolean;
}

/**
 * One of the member's own MCP servers as the key screen shows it: where it
 * runs and the names of the variables or headers that hold a value, never a
 * value. `args` are shown, so a secret belongs in `env`, not there.
 */
export interface McpServerSummary {
  name: string;
  transport: "stdio" | "http";
  command?: string;
  args?: string[];
  /** The address without its query or fragment. */
  url?: string;
  /** Env variable names (stdio) or header names (http) that hold a value. */
  secretNames: string[];
  hasSecret: boolean;
  /** Switched off: stored here, not handed to the runner. */
  disabled?: boolean;
}

/** Every answer of the key screen's MCP server channels. */
export interface McpServersState {
  servers: McpServerSummary[];
  /** True when the change restarted the runner (and the executor) to take effect. */
  runnerRestarting: boolean;
}

// --- workspace --------------------------------------------------------------

/**
 * The result of checking a candidate workspace directory. Warnings do not
 * block — a folder in Dropbox works, right up until a git checkout inside it
 * corrupts — so they are said plainly and the choice is left with the user.
 */
export interface WorkspaceCheck {
  path: string;
  ok: boolean;
  /** Set when the path cannot be used at all. */
  error?: string;
  warnings: string[];
  freeBytes?: number;
  exists: boolean;
}

// --- shell ------------------------------------------------------------------

export interface AppInfo {
  version: string;
  electron: string;
  chrome: string;
  node: string;
  platform: string;
  arch: string;
  packaged: boolean;
  /** Where the UI's API calls go. Empty until the backend has answered. */
  origin: string;
}

// --- toolchain setup --------------------------------------------------------

/**
 * The developer tools this app can install for its agents, in display order.
 * The page names tools by these ids and nothing else: every command, URL and
 * package name is main's (`main/toolchain/registry.ts`). The SPA's own list
 * must match exactly.
 */
export const TOOLCHAIN_IDS = [
  "homebrew",
  "git",
  "claude-code",
  "node",
  "python",
  "uv",
  "chrome",
  "xcode",
  "xcode-clt",
  "cocoapods",
  "jdk",
  "android-sdk",
  "appium",
  "appium-xcuitest",
  "appium-uiautomator2",
  "flutter",
  "docker",
  "go",
  "dotnet",
  "rust",
  "osv-scanner",
  "duckdb",
  "godot",
  "unity-hub",
  "figcraft",
  "vectorcraft",
  "photocraft",
] as const;
export type ToolchainId = (typeof TOOLCHAIN_IDS)[number];

/**
 * auto: runs unattended in the background (the OS may still show its own password/UAC prompt).
 * interactive: starts a system installer or a Terminal window the person finishes; the app
 *   polls detection until the tool appears (or a 30-minute timeout).
 * manual: nothing to run here; `url` is where the person installs it from.
 */
export type ToolchainInstallKind = "auto" | "interactive" | "manual";

export interface ToolchainItem {
  id: ToolchainId;
  /** Product name, never translated: "Node.js", "Android SDK". */
  label: string;
  status: "installed" | "missing" | "unusable";
  version?: string;
  path?: string;
  /** English, what was observed when it explains the status. */
  detail?: string;
  /** How it is installed ON THIS OS. */
  installKind: ToolchainInstallKind;
  /** Short channel name for a person: "Homebrew", "winget", "npm", "Android sdkmanager", "App Store", "apt (pkexec)". */
  method?: string;
  /** Display-only form of what will run ("brew install node"). Never sent back. */
  command?: string;
  /** Present for `manual` (and as docs for the others). */
  url?: string;
  /** Other ids that must be installed first ON THIS OS. */
  dependsOn: ToolchainId[];
}

export interface ToolchainReport {
  generatedAt: number;
  platform: "darwin" | "win32" | "linux";
  /** Only the ids that apply on this OS (no `xcode` on Windows). Order = TOOLCHAIN_IDS order. */
  items: ToolchainItem[];
}

export type ToolchainStepState =
  | "queued"
  | "running"
  | "waiting" // interactive: the system installer/Terminal is open, polling for the result
  | "done"
  | "failed"
  | "skipped" // already installed when its turn came, or a dependency failed (error says which)
  | "cancelled";

export interface ToolchainJobStep {
  id: ToolchainId;
  label: string;
  state: ToolchainStepState;
  installKind: ToolchainInstallKind;
  startedAt?: number;
  finishedAt?: number;
  /** 0..100 within this step when known (downloads); absent otherwise. */
  percent?: number;
  /** English, one line, what is happening now ("Downloading command line tools…"). */
  detail?: string;
  /** English, one line, why it failed / was skipped. */
  error?: string;
  /** Last ≤ 40 output lines, each ≤ 300 chars. */
  log?: string[];
}

export interface ToolchainJobState {
  /** idle: nothing has run (or the last result was dismissed). done: finished, see each step. */
  phase: "idle" | "running" | "done";
  jobId?: string;
  startedAt?: number;
  finishedAt?: number;
  /** Install order (dependencies first). */
  steps: ToolchainJobStep[];
  /** 0..100: (finished steps + running step's percent/100) / steps.length. finished = done|failed|skipped|cancelled. */
  percent: number;
  /** Something installed only reaches running agents after the backend/runner restarts. */
  restartRecommended?: boolean;
}

// --- updates ----------------------------------------------------------------

/**
 * Where this copy of the app is in the update cycle.
 *
 * `unsupported` is not an error and must not be drawn as one. It is the honest
 * state of a development run and of a `npm run package` build, neither of which
 * carries an update feed; a build that cannot update itself should say nothing
 * at all rather than showing a permanently sad status.
 *
 * `ready` is the only phase that asks the user for anything, and what it asks
 * for is a restart they choose. Applying an update relaunches the app — see
 * `main/services/updater.ts` — and a Claude Code session may be mid-run, so
 * nothing here may happen on its own.
 */
export type UpdatePhase =
  | "unsupported"
  | "idle"
  | "checking"
  | "current"
  | "available"
  | "ready"
  | "error";

export interface UpdateStatus {
  phase: UpdatePhase;
  /** The version on the feed, once one is known. Never the running version. */
  version?: string;
  /** 0–100 while downloading. */
  percent?: number;
  /** One sentence for a person: what is happening, or what went wrong. */
  detail?: string;
  /** Epoch ms of the last completed check, successful or not. */
  checkedAt?: number;
  /** The feed this build reads. Not a secret; the first thing to check. */
  feed?: string;
}

/**
 * Whether the bundled web app — which is the entire visible product — actually
 * loaded.
 *
 * The one screen the shell still owns is the honest failure: a backend that
 * could not start, a build with no web assets in it. An Electron window showing
 * a blank white rectangle in that case is the worst possible answer, so the
 * main process reports the load's outcome and the chrome renders it.
 */
export interface CloudStatus {
  state: "loading" | "ready" | "failed";
  /** The URL that was being loaded. Shown, because "which server?" is the first question. */
  url: string;
  /** Chromium's error code, when it failed. Negative, e.g. -105 for DNS. */
  code?: number;
  /** Chromium's own description, or one sentence from the supervisor. */
  description?: string;
}

// --- remote access (the tunnel for the mobile app) ---------------------------

export const REMOTE_PROVIDERS = ["cloudflare", "ngrok"] as const;
export type RemoteProvider = (typeof REMOTE_PROVIDERS)[number];

/**
 * quick: the provider assigns the address (a random `trycloudflare.com` name; the
 * ngrok account's own assigned domain). named: the person's own hostname.
 */
export const REMOTE_MODES = ["quick", "named"] as const;
export type RemoteMode = (typeof REMOTE_MODES)[number];

export type RemoteTunnelState =
  | "stopped"
  | "starting"
  | "connected"
  | "reconnecting"
  | "error"
  | "binary_missing";

/** Why the tunnel is in `error` when it is something the person fixes in the form. */
export type RemoteTunnelProblem =
  | "needs_login"
  | "needs_token"
  | "needs_hostname"
  | "tunnel_setup_failed"
  | "auth_failed"
  | "server_unavailable"
  | "enable_failed"
  | "exited";

/** The non-secret half of the configuration. The secrets are `RemoteSecretsView`. */
export interface RemoteAccessConfig {
  provider: RemoteProvider;
  mode: RemoteMode;
  /**
   * named mode: the public hostname (cloudflare: `<subdomain>.<the domain of the zone the person
   * logged in with>`, routed to the tunnel by this app; ngrok: a domain of the person's ngrok
   * account). Empty in quick mode.
   */
  hostname: string;
  /** Start the tunnel when the app launches. */
  autoStart: boolean;
  /** The computer's name shown on the phone at pairing. Empty: the server picks one. */
  serverName: string;
}

/** Which secrets are stored. Never the values. */
export interface RemoteSecretsView {
  ngrokAuthtoken: boolean;
  ngrokApiKey: boolean;
}

/**
 * The person's Cloudflare login on this computer: the origin certificate
 * `cloudflared tunnel login` leaves in `~/.cloudflared/cert.pem`, bound to the
 * one zone (domain) they picked in the browser.
 */
export interface RemoteCloudflareAccount {
  loggedIn: boolean;
  /** The domain (zone) of the login, when Cloudflare told us. */
  domain?: string;
  /** Why the domain is unknown although the person is logged in (they then type the whole hostname). */
  domainError?: string;
  /** waiting: `cloudflared tunnel login` is running and the browser is open. */
  phase: "idle" | "waiting" | "failed";
  /** The sign-in link cloudflared printed, shown in case the browser did not open by itself. */
  loginUrl?: string;
  /** English, one line, secrets redacted. */
  error?: string;
  /** A subdomain that is likely free and recognisably ours: `tasktrooper-<short>`. */
  suggestedSubdomain: string;
}

/** The person's ngrok account as far as this app can see it. */
export interface RemoteNgrokAccount {
  /** The authtoken was accepted by ngrok when it was saved. */
  verified: boolean;
  /** checking: a short-lived test tunnel is running to prove the authtoken. */
  phase: "idle" | "checking";
  /** Domains of the account (needs the optional ngrok API key). */
  domains: string[];
  error?: string;
  apiKeyError?: string;
}

export interface RemoteBinaryDetection {
  provider: RemoteProvider;
  installed: boolean;
  path?: string;
  version?: string;
  /** What the person runs to install it on this OS, display only; never executed by this app. */
  installCommand?: string;
  /** English one-liner when it is missing or unusable. */
  detail?: string;
}

export interface RemoteAccessState {
  tunnel: RemoteTunnelState;
  /** The tunnel is wanted: the person pressed Start (or auto-start did) and has not stopped it. */
  wanted: boolean;
  config: RemoteAccessConfig;
  secrets: RemoteSecretsView;
  cloudflare: RemoteCloudflareAccount;
  ngrok: RemoteNgrokAccount;
  /** The public https base URL once the provider reported one. */
  url?: string;
  /** The loopback port of the server's remote listener the tunnel points at. */
  remotePort?: number;
  problem?: RemoteTunnelProblem;
  /** English, one line, secrets redacted. */
  error?: string;
  /** Epoch ms of the last state change. */
  since: number;
  restarts: number;
  detection?: RemoteBinaryDetection;
  /** The last lines of the tunnel process's output, redacted. */
  logTail: string[];
  /** The port the server's remote listener asks for first (it stays the same between launches). */
  suggestedPort: number;
}

// --- voice ------------------------------------------------------------------

/** The languages a person can talk to an agent in. Anything else has no voice. */
export type VoiceLanguage = "tr" | "en";

/**
 * The bundled voice engines: EMA Lightning reads Turkish, tiny-voca English.
 */
export const VOICE_ENGINES = ["ema", "tinyvoca"] as const;
export type VoiceEngine = (typeof VOICE_ENGINES)[number];

export interface VoiceEngineOption {
  engine: VoiceEngine;
  /**
   * Its styles (speakers), its default first; empty for EMA, which has one.
   * tiny-voca's are `F2` (female) and `M2` (male).
   */
  styles: string[];
}

/** Which bundled engine and style read a text; either left out is the default. */
export interface VoiceChoice {
  engine?: VoiceEngine;
  style?: string;
}

export interface VoiceCapabilities {
  /** This computer can turn speech in this language into text (macOS's recognizer). */
  listen: Record<VoiceLanguage, boolean>;
  /** A bundled engine reads this language; false means the page falls back to the OS voice. */
  speak: Record<VoiceLanguage, boolean>;
  /**
   * The bundled engines that read each language, the one a `speak` without
   * an engine uses first (EMA for Turkish and tiny-voca for English, when this
   * copy has them); empty where there is none.
   */
  speakEngines: Record<VoiceLanguage, VoiceEngineOption[]>;
}

/** Speech recognition for one utterance, pushed as it happens. */
export type VoiceTranscriptEvent =
  | { id: string; type: "ready" }
  | { id: string; type: "partial" | "final"; text: string }
  | { id: string; type: "error"; code: string; message: string };

/** A piece of spoken audio: little-endian float32 mono PCM, or the end of that speech. */
export interface VoiceAudioEvent {
  id: string;
  sampleRate: number;
  pcm?: ArrayBuffer;
  done?: boolean;
  /** English, for the person; set only with `done`. */
  error?: string;
}

/** Whether the person of this computer's pairing accepted reflection on it. */
export interface ReflectionConsentState {
  paired: boolean;
  accepted: boolean;
}
