// The bridge to the TaskTrooper desktop shell.
//
// The desktop app is this app in a window, plus the local machine. In local
// mode the shell starts an embedded Postgres and the Go server on this Mac,
// serves these assets from `app://tasktrooper`, and runs the agent CLIs. In
// account mode it stops all of that, shows the account's web app from the
// account's own origin, and runs the runner instead; `account` switches
// between the two.
//
// What the shell adds is the set of things a browser tab cannot do: supervise
// those child processes, open a native folder picker, and report what this Mac
// can and cannot run (the environment preflight — Claude account, Xcode CLT, …).
//
// Those arrive as `window.__tasktrooperDesktop`, installed by the shell's
// preload. Its presence *is* the "we are running inside the desktop shell"
// contract, and only that shell can install it — there is no postMessage
// handler, no global function and no custom event a page could impersonate.
//
// Every `runner.*` call is validated in the shell's main process and its
// sender origin is verified on every call — this file cannot grant itself
// anything, and a page on another origin cannot reach the bridge at all.
//
// This interface is one half of a contract whose other half is
// `desktop/src/ipc/host.ts`. They are separate declarations because this app
// builds in a browser with no knowledge of that package; keep them in step.

/**
 * The processes the shell supervises. `agent-server` is the Go backend this
 * app talks to, so `connect()`/`disconnect()` on the host below start and stop
 * the backend itself. `runner` is account mode's one child, which supervises
 * that instead of the local set — see `restart()` below. The Appium hub is not
 * one of them: the backend, or in account mode the runner, starts it when a
 * mobile call needs one.
 */
export type DesktopChildId = "embedder" | "agent-server" | "runner";

export type DesktopChildState =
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

export interface DesktopChild {
  id: DesktopChildId;
  state: DesktopChildState;
  /** False for a child this Mac cannot run. Nothing sets it today. */
  enabled: boolean;
  restarts: number;
  detail?: string;
  nextRestartAt?: number;
  exitedAt?: number;
}

/**
 * A REQUIRED preflight item that is not `ok`, which is why Connect was
 * refused. Optional items never produce one of these.
 */
export interface DesktopBlocker {
  /** The preflight item that failed — see `DesktopPreflightId` below. */
  id: string;
  title: string;
  because: string;
  /** What to do about it, in words. Always present. */
  remediation: string;
  /** The command form of the remediation, when there is one. Never run for the user. */
  command: string;
  runnable: boolean;
}

export interface DesktopRunnerSnapshot {
  phase: "idle" | "connecting" | "connected" | "degraded" | "stopping" | "failed";
  /** One line for a person: "starting the database…". Narration, not a log. */
  detail?: string;
  since: number;
  children: DesktopChild[];
  blocker?: DesktopBlocker;
  /** Account mode only — the runner's tunnel to the control plane. */
  tunnel?: DesktopTunnelStatus;
}

/**
 * The runner's reverse tunnel to the control plane, account mode only. The
 * runner opens no port, so this is the only readiness signal a person has.
 * `auth-failed` is terminal — the control plane rejected this computer's
 * token, and retrying changes nothing until it is paired again.
 */
export type DesktopTunnelState = "unknown" | "attached" | "detached" | "reconnecting" | "auth-failed";

export interface DesktopTunnelStatus {
  state: DesktopTunnelState;
  changedAt: number;
  /** One sentence for a person, present for `reconnecting` and `auth-failed`. */
  detail?: string;
  /** Epoch ms the next reconnect attempt is due, while `reconnecting`. */
  retryAt?: number;
  /** How many streams the tunnel served before it detached. */
  streams?: number;
}

/**
 * What `POST /api/runner/pair` returns, and what the runner is configured
 * from. Field names are the control plane's own — a projection, never a
 * translation, so a renamed field fails loudly at the boundary.
 */
export interface RunnerPairingBundle {
  runner_token: string;
  tm_base_url: string;
  tenant_id: string;
  member_uid: string;
  paired_at: string;
  /** The device label this computer was paired under. */
  label: string;
}

/** The stored bundle, minus the token — what a page is allowed to see. */
export type RunnerPairingSummary = Omit<RunnerPairingBundle, "runner_token">;

export interface DesktopLogLine {
  /** Monotonic within a session; used to de-duplicate overlapping batches. */
  seq: number;
  child: DesktopChildId | "supervisor";
  at: number;
  stream: "stdout" | "stderr";
  text: string;
  level?: string;
}

/**
 * Desktop notification switches. `humanNeeded` covers both a blocked question
 * and a blocked human-decision park — both mean "the board is stuck on you".
 */
export interface DesktopNotificationPreferences {
  enabled: boolean;
  analizReview: boolean;
  humanUat: boolean;
  humanNeeded: boolean;
  agentComments: boolean;
  agentChatReplies: boolean;
}

export interface DesktopSettings {
  workspaceDir: string;
  launchAtLogin: boolean;
  autoConnect: boolean;
  notifications: DesktopNotificationPreferences;
}

/**
 * What this page may set directly: two switches, plus the notification
 * preferences (sent as a full object).
 *
 * The workspace folder is deliberately not here — this page can ask for the
 * native picker, which the user then drives, but it cannot name a path.
 */
export interface DesktopPreferences {
  launchAtLogin?: boolean;
  autoConnect?: boolean;
  notifications?: DesktopNotificationPreferences;
}

export interface DesktopWorkspaceCheck {
  path: string;
  ok: boolean;
  error?: string;
  warnings: string[];
  freeBytes?: number;
  exists: boolean;
}

export interface DesktopWorkspaceChoice {
  check: DesktopWorkspaceCheck;
  /** Present when the choice was valid and has been applied. */
  settings?: DesktopSettings;
}

export interface DesktopDiagnostics {
  /** The same checklist `preflight()` returns — diagnostics no longer probes anything of its own. */
  preflight: DesktopPreflightReport;
  workspaceDir: string;
  binDir: string;
  dataFree?: number;
  app: {
    version: string;
    electron: string;
    chrome: string;
    node: string;
    platform: string;
    arch: string;
    packaged: boolean;
    origin: string;
  };
}

/**
 * The environment checklist, by id — mirrors `PREFLIGHT_IDS` in
 * `desktop/src/ipc/types.ts`. `claude-account` is split from `claude` (the
 * binary) on purpose: they are two different questions with two different
 * fixes, and collapsing them into one item is how a user ends up reinstalling
 * something that was never the problem.
 */
export const DESKTOP_PREFLIGHT_IDS = [
  // Account mode only: the bundled runner, standing in for `agent-server`,
  // the executor it starts, and whether this computer can run an agent at
  // all — the member's own API keys, or an agent CLI.
  "runner",
  "executor",
  "api-keys",
  "agent-server",
  "postgres",
  "git",
  "claude",
  "claude-account",
  "chrome",
  "xcode-clt",
  // The mobile half, all optional, mirroring the shell's own list. Optional is
  // a judgement about who is looking: neither side can know whether this member
  // does mobile work, and blocking Connect on a hub somebody may never use
  // would stop a person who only ever writes code.
  "appium",
  "appium-xcuitest",
  "appium-uiautomator2",
  "android-sdk",
  // The other local agent CLIs a task can run on, all optional — mirrors the
  // shell's own list; see that file's comment for why these are
  // binary-presence only.
  "agy",
  "cursor-agent",
  "opencode",
] as const;
export type DesktopPreflightId = (typeof DESKTOP_PREFLIGHT_IDS)[number];

/**
 * Three outcomes, not two: `missing` (never installed / never reachable) and
 * `unusable` (found, but not usable — signed out, wrong plan, model not
 * loaded) take different remediations, so collapsing them into one "failing"
 * state would lose the distinction the remediation text depends on.
 */
export type DesktopPreflightStatus = "ok" | "missing" | "unusable";

export type DesktopPreflightSource =
  | "path"
  | "bundled"
  | "dev-bin"
  | "homebrew"
  | "npm-prefix"
  | "home"
  | "app-bundle"
  | "override"
  | "network";

export interface DesktopPreflightItem {
  id: DesktopPreflightId;
  /** For a person, not a log: "Claude account". */
  label: string;
  /** Required items block Connect; optional ones never do. */
  required: boolean;
  status: DesktopPreflightStatus;
  /** Absolute path, or the address that answered. Present when found. */
  path?: string;
  version?: string;
  source?: DesktopPreflightSource;
  /** What was observed. Present whenever it explains the status. */
  detail?: string;
  /** Present for every item that is not `ok`; absent for one that is. */
  remediation?: string;
  /** The command form of the remediation, when there is one to copy. */
  command?: string;
}

export interface DesktopPreflightReport {
  /** Epoch ms. A snapshot, not a live value — a stale report must read as stale. */
  generatedAt: number;
  items: DesktopPreflightItem[];
  /** True only when every REQUIRED item is `ok`. Connect is refused otherwise. */
  ready: boolean;
}

/** Manual overrides, and only for what detection actually failed to find. */
export interface DesktopOverrides {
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

export interface ChooseDirectoryRequest {
  title?: string;
  defaultPath?: string;
  buttonLabel?: string;
}

/**
 * One step of a board run this computer carries out: the server's session
 * step and its place in the run's file on this computer.
 */
export interface DesktopRunActivityStep {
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
export interface DesktopRunActivityPage {
  steps: DesktopRunActivityStep[];
  last: number;
  live: boolean;
  known: boolean;
}

/**
 * The local half. Everything a browser tab cannot do, and nothing else: no
 * generic "run this", no path this page may name, no secret returned.
 */
export interface DesktopRunnerHost {
  snapshot(): Promise<DesktopRunnerSnapshot>;
  subscribe(cb: (snapshot: DesktopRunnerSnapshot) => void): () => void;

  connect(): Promise<DesktopRunnerSnapshot>;
  disconnect(): Promise<DesktopRunnerSnapshot>;
  restartChild(child: DesktopChildId): Promise<DesktopRunnerSnapshot>;

  /**
   * Account mode only. `pair` takes the bundle `POST /api/runner/pair`
   * returned; the shell refuses one for another origin than the account's,
   * stores it encrypted and starts the runner. `unpair` stops the runner and
   * forgets it. `pairing` is the stored bundle WITHOUT its token, `null` when
   * this computer has never paired.
   */
  pair(bundle: RunnerPairingBundle): Promise<DesktopRunnerSnapshot>;
  unpair(): Promise<DesktopRunnerSnapshot>;
  pairing(): Promise<RunnerPairingSummary | null>;
  /** Restart the runner — account mode's `restartChild`, one child, no id. */
  restart(): Promise<DesktopRunnerSnapshot>;
  /** Bridge 10: the cloud signalled that calls wait; the runner claims them now. */
  wake?(): Promise<void>;
  /** Absent before bridge 11. */
  wakeListening?(): Promise<void>;
  /**
   * Bridge 14, account mode only: the steps of a board run this computer
   * carries out, read from its own disk, at most 500 a call. Takes the run's
   * id, never a path; nothing it answers is sent anywhere.
   */
  runActivity?(req: { runId: string; afterSeq?: number }): Promise<DesktopRunActivityPage>;

  logs(req?: { child?: DesktopChildId | "supervisor"; afterSeq?: number; limit?: number }): Promise<DesktopLogLine[]>;
  subscribeLogs(cb: (lines: DesktopLogLine[]) => void): () => void;
  clearLogs(): Promise<void>;

  settings(): Promise<DesktopSettings>;
  setPreferences(patch: DesktopPreferences): Promise<DesktopSettings>;
  chooseWorkspace(): Promise<DesktopWorkspaceChoice | null>;
  chooseDirectory(options?: ChooseDirectoryRequest): Promise<string | null>;
  reveal(what: "workspace" | "previous-workspace" | "logs"): Promise<void>;

  /**
   * Open an external link — a task's PR — in the real browser instead of the
   * hosted view navigating to it. Resolves false for a link the shell refuses
   * to open (neither `https:` nor `http:` to loopback) rather than throwing,
   * since that is an answer this page can show a person.
   */
  openExternal(url: string): Promise<boolean>;

  diagnostics(force?: boolean): Promise<DesktopDiagnostics>;
  setOverrides(patch: DesktopOverrides): Promise<DesktopDiagnostics>;

  /**
   * Tells the shell which agent-chat session, if any, is on screen — the main
   * process cannot render a screen itself, so it needs this to decide whether
   * a finished turn's notification would just repeat what the user is already
   * looking at. `null` means no chat screen is open.
   */
  reportChatFocus(focus: { agentId: string; sessionId: string } | null): Promise<void>;

  /**
   * The environment preflight checklist — the bundled server binary, the
   * Postgres cache, the Claude binary and its account, and the rest of
   * `DESKTOP_PREFLIGHT_IDS`. `force` re-runs every probe rather than
   * answering from a cache — the "Check again" button after the user fixes
   * something must not report the state from before the fix.
   */
  preflight(force?: boolean): Promise<DesktopPreflightReport>;
}

/** Mirrors `UpdatePhase` in `desktop/src/ipc/types.ts`. */
export type DesktopUpdatePhase = "unsupported" | "idle" | "checking" | "current" | "available" | "ready" | "error";

export interface DesktopUpdateStatus {
  phase: DesktopUpdatePhase;
  /** The version on the feed, once one is known. Never the running version. */
  version?: string;
  /** 0–100 while downloading. */
  percent?: number;
  /** One sentence for a person: what is happening, or what went wrong. */
  detail?: string;
  /** Epoch ms of the last completed check, successful or not. */
  checkedAt?: number;
  feed?: string;
}

/**
 * Auto-update. The same updater the shell's popup and tray drive; the app
 * downloads in the background and `restart()` only applies a staged update.
 */
export interface DesktopUpdatesHost {
  status(): Promise<DesktopUpdateStatus>;
  subscribe(cb: (status: DesktopUpdateStatus) => void): () => void;
  check(): Promise<DesktopUpdateStatus>;
  /** Stops the local processes, installs and relaunches. A no-op unless `ready`. */
  restart(): Promise<void>;
}

/**
 * Which provider the shell's API-key window should ask a token for. Identity
 * and address only: there is no key field, and the shell refuses one. `id` is
 * a built-in type name (`anthropic`, `openai`, `gemini`, `groq`) or a custom
 * endpoint's UUID.
 */
export interface DesktopKeysPrefill {
  id: string;
  type: "anthropic" | "openai" | "gemini" | "groq" | "openai_compatible";
  base_url?: string;
  models?: string[];
  name?: string;
}

/**
 * Which of this computer's own MCP servers the shell's API-key window should
 * open on, and the variables (stdio) or headers (http) it still needs a value
 * for (bridge 6). Names only: the shell refuses a value.
 */
export interface DesktopMcpKeysPrefill {
  mcp: string;
  secretNames?: string[];
}

/**
 * One of this computer's own MCP servers as the shell lists it (bridge 6):
 * a name, its command or address (without the query), and which variables or
 * headers hold a value — never a value.
 */
export interface DesktopMcpServer {
  name: string;
  transport: "stdio" | "http";
  command?: string;
  args?: string[];
  url?: string;
  secretNames: string[];
  hasSecret: boolean;
  disabled?: boolean;
}

export interface DesktopMcpServersState {
  servers: DesktopMcpServer[];
  /** True when the change restarted this computer's runner to take effect. */
  runnerRestarting: boolean;
}

/**
 * A server to add or change. In `env` and `headers` an empty value keeps the
 * stored one and a name left out is dropped; `disabled` left out keeps it on
 * or off. Never put a secret here: open the key window for it.
 */
export interface DesktopMcpServerSetRequest {
  name: string;
  command?: string;
  args?: string[];
  env?: Record<string, string>;
  url?: string;
  headers?: Record<string, string>;
  disabled?: boolean;
}

/**
 * This computer's own MCP servers (bridge 6, account mode only) — the list
 * the key window keeps and the runner serves. `set` rejects with "declined"
 * when the person says no to the shell's native "Add the MCP server …?"
 * dialog, which a change that runs something new waits for, and with "busy"
 * while that dialog is open.
 */
export interface DesktopAccountMcpHost {
  list(): Promise<DesktopMcpServersState>;
  set(request: DesktopMcpServerSetRequest): Promise<DesktopMcpServersState>;
  remove(name: string): Promise<DesktopMcpServersState>;
}

/** Bridge 12: the person's own yes to their company's reflection on this computer. */
export interface DesktopReflectionConsent {
  paired: boolean;
  accepted: boolean;
}

export interface DesktopAccountReflectionHost {
  get(): Promise<DesktopReflectionConsent>;
  /** Rejects with "declined" when the person says no in the shell's dialog. */
  accept(): Promise<DesktopReflectionConsent>;
  withdraw(): Promise<DesktopReflectionConsent>;
}

/**
 * What `account.state()` answers, as far as this page reads it — the shell's
 * own answer is a superset. `temporaryLocal`: signed in, but running locally
 * for now because the account's page could not be reached (bridge 2).
 */
export interface DesktopAccountState {
  mode: "local" | "account";
  origin?: string;
  temporaryLocal?: boolean;
}

/**
 * The usage count (bridge 4). `available` is false in a
 * build that carries no analytics configuration, where there is nothing to
 * switch; `forcedOff` is the environment overriding the stored choice.
 */
export interface DesktopAnalyticsState {
  available: boolean;
  enabled: boolean;
  forcedOff: boolean;
}

export interface DesktopAnalyticsHost {
  get(): Promise<DesktopAnalyticsState>;
  set(on: boolean): Promise<DesktopAnalyticsState>;
  /** Bridge 7: one screen view or product event; main drops it while the count is off. */
  track?(event: { name: string; params?: Record<string, string | number> }): Promise<void>;
  /** Bridge 7: the member's one-way hashed id, or null on sign-out. */
  identify?(userId: string | null): Promise<void>;
}

/**
 * Whether agents may use this computer's simulators and emulators (bridge 13,
 * account mode). `set(true)` is asked of the person in a native dialog and
 * rejects with "declined" when they say no.
 */
export interface DesktopAgentDevicesState {
  allowed: boolean;
  inUse: number;
}

export interface DesktopAgentDevicesHost {
  get(): Promise<DesktopAgentDevicesState>;
  set(on: boolean): Promise<DesktopAgentDevicesState>;
}

/**
 * The developer tools the shell can install for the team's agents, by id —
 * mirrors `TOOLCHAIN_IDS` in `desktop/src/ipc/types.ts`, in the same order.
 * The page only ever sends these ids: every command, URL and package name
 * lives in the shell's own table.
 */
export const DESKTOP_TOOLCHAIN_IDS = [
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
export type ToolchainId = (typeof DESKTOP_TOOLCHAIN_IDS)[number];

/**
 * auto: runs unattended in the background (the OS may still show its own password/UAC prompt).
 * interactive: starts a system installer or a Terminal window the person finishes; the shell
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
  /** Short channel name for a person: "Homebrew", "winget", "npm", "App Store". */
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
  /** Only the ids that apply on this OS (no `xcode` on Windows), in `DESKTOP_TOOLCHAIN_IDS` order. */
  items: ToolchainItem[];
}

/**
 * `waiting`: an interactive step's system installer or Terminal window is
 * open, and the shell is polling for the result. `skipped`: already installed
 * when its turn came, or a dependency failed (`error` says which).
 */
export type ToolchainStepState = "queued" | "running" | "waiting" | "done" | "failed" | "skipped" | "cancelled";

export interface ToolchainJobStep {
  id: ToolchainId;
  label: string;
  state: ToolchainStepState;
  installKind: ToolchainInstallKind;
  startedAt?: number;
  finishedAt?: number;
  /** 0..100 within this step when known (downloads); absent otherwise. */
  percent?: number;
  /** English, one line, what is happening now. */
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
  /** 0..100 over the steps; done, failed, skipped and cancelled count as finished. */
  percent: number;
  /** Something installed only reaches running agents after the backend/runner restarts. */
  restartRecommended?: boolean;
}

export type DesktopRemoteProvider = "cloudflare" | "ngrok";
export type DesktopRemoteMode = "quick" | "named";
export type DesktopRemoteTunnelState = "stopped" | "starting" | "connected" | "reconnecting" | "error" | "binary_missing";
export type DesktopRemoteProblem =
  | "needs_login"
  | "needs_token"
  | "needs_hostname"
  | "tunnel_setup_failed"
  | "auth_failed"
  | "server_unavailable"
  | "enable_failed"
  | "exited";

export interface DesktopRemoteAccessConfig {
  provider: DesktopRemoteProvider;
  mode: DesktopRemoteMode;
  hostname: string;
  autoStart: boolean;
  serverName: string;
}

export interface DesktopRemoteBinaryDetection {
  provider: DesktopRemoteProvider;
  installed: boolean;
  path?: string;
  version?: string;
  installCommand?: string;
  detail?: string;
}

/** The Cloudflare login on this computer (the certificate `cloudflared tunnel login` keeps). */
export interface DesktopRemoteCloudflareAccount {
  loggedIn: boolean;
  /** The domain of the login; absent when Cloudflare would not say (see `domainError`). */
  domain?: string;
  domainError?: string;
  phase: "idle" | "waiting" | "failed";
  loginUrl?: string;
  error?: string;
  suggestedSubdomain: string;
}

export interface DesktopRemoteNgrokAccount {
  verified: boolean;
  phase: "idle" | "checking";
  domains: string[];
  error?: string;
  apiKeyError?: string;
}

export interface DesktopRemoteAccessState {
  tunnel: DesktopRemoteTunnelState;
  wanted: boolean;
  config: DesktopRemoteAccessConfig;
  /** Which secrets are stored; the values never cross the bridge. */
  secrets: { ngrokAuthtoken: boolean; ngrokApiKey: boolean };
  cloudflare: DesktopRemoteCloudflareAccount;
  ngrok: DesktopRemoteNgrokAccount;
  url?: string;
  remotePort?: number;
  problem?: DesktopRemoteProblem;
  error?: string;
  since: number;
  restarts: number;
  detection?: DesktopRemoteBinaryDetection;
  logTail: string[];
  suggestedPort: number;
}

export type DesktopRemoteAccessConfigureRequest = Partial<DesktopRemoteAccessConfig>;

/** Neither field: list the account's domains again with the stored API key. */
export interface DesktopRemoteNgrokConnectRequest {
  authtoken?: string;
  apiKey?: string;
}

/**
 * The tunnel that lets the phone app reach this computer (bridge 8, local mode
 * only). The ngrok credentials go in through `ngrokConnect` and are never
 * answered back; Cloudflare is a browser login (`cloudflareLogin`).
 */
export interface DesktopRemoteAccessHost {
  state(): Promise<DesktopRemoteAccessState>;
  subscribe(cb: (state: DesktopRemoteAccessState) => void): () => void;
  configure(request: DesktopRemoteAccessConfigureRequest): Promise<DesktopRemoteAccessState>;
  start(): Promise<DesktopRemoteAccessState>;
  stop(): Promise<DesktopRemoteAccessState>;
  detect(provider: DesktopRemoteProvider): Promise<DesktopRemoteBinaryDetection>;
  openInstallPage(provider: DesktopRemoteProvider): Promise<void>;
  logs(): Promise<string[]>;
  /** Re-reads the Cloudflare login from disk and looks up its domain. */
  refreshAccount(): Promise<DesktopRemoteAccessState>;
  /** Opens the browser for `cloudflared tunnel login`; the end arrives as a state push. */
  cloudflareLogin(): Promise<DesktopRemoteAccessState>;
  cloudflareLoginCancel(): Promise<DesktopRemoteAccessState>;
  /** Deletes the login. Rejects while the tunnel runs on it. */
  cloudflareLogout(): Promise<DesktopRemoteAccessState>;
  /** Proves the authtoken with a test tunnel before storing it; an API key lists the account's domains. */
  ngrokConnect(request: DesktopRemoteNgrokConnectRequest): Promise<DesktopRemoteAccessState>;
  ngrokDisconnect(): Promise<DesktopRemoteAccessState>;
}

/**
 * Installs the developer tools the team's agents use (bridge 5). One job at a
 * time, run by the shell's main process, so it outlives this page.
 */
export interface DesktopToolchainHost {
  /** Detection for this OS. Joins an in-flight sweep; `force` starts a fresh one. */
  report(force?: boolean): Promise<ToolchainReport>;
  /** What `install(ids)` would run: ids + their missing dependencies, dependencies first, installed ones dropped. */
  plan(ids: ToolchainId[]): Promise<ToolchainId[]>;
  state(): Promise<ToolchainJobState>;
  subscribe(cb: (state: ToolchainJobState) => void): () => void;
  /**
   * Starts a job, or appends to the running one. Resolves with the new state
   * right away — never waits for the installs. In account mode the shell asks
   * first and rejects with "declined" when the person cancels.
   */
  install(ids: ToolchainId[]): Promise<ToolchainJobState>;
  /** Stops the running step and cancels the queued ones. */
  cancel(): Promise<ToolchainJobState>;
  /** Clears a finished job back to `idle`. No-op while running. */
  dismiss(): Promise<ToolchainJobState>;
  /** Opens the item's own `url` (from the shell's table, never from the page) in the real browser. */
  openPage(id: ToolchainId): Promise<void>;
}

export type DesktopVoiceLanguage = "tr" | "en";

/** EMA Lightning reads Turkish, tiny-voca English. */
export type DesktopVoiceEngine = "ema" | "tinyvoca";

export interface DesktopVoiceEngineOption {
  engine: DesktopVoiceEngine;
  /** Its styles, its default first; empty for EMA. */
  styles: string[];
}

/** Which bundled engine and style read a text; either left out is the default. */
export interface DesktopVoiceChoice {
  engine?: DesktopVoiceEngine;
  style?: string;
}

export interface DesktopVoiceCapabilities {
  listen: Record<DesktopVoiceLanguage, boolean>;
  speak: Record<DesktopVoiceLanguage, boolean>;
  /** The bundled engines per language, the one used when none is named first; empty where there is none. */
  speakEngines: Record<DesktopVoiceLanguage, DesktopVoiceEngineOption[]>;
}

export type DesktopVoiceTranscriptEvent =
  | { id: string; type: "ready" }
  | { id: string; type: "partial" | "final"; text: string }
  | { id: string; type: "error"; code: string; message: string };

export interface DesktopVoiceAudioEvent {
  id: string;
  sampleRate: number;
  /** Little-endian float32 mono PCM. */
  pcm?: ArrayBuffer;
  done?: boolean;
  error?: string;
}

/** Bridge 9: talking to an agent — this computer's speech recognizer and voice. */
export interface DesktopVoiceHost {
  capabilities(): Promise<DesktopVoiceCapabilities>;
  listenStart(lang: DesktopVoiceLanguage): Promise<{ id: string }>;
  /** 16 kHz mono s16le PCM, at most 64 KB per call. */
  listenAudio(id: string, pcm: ArrayBuffer): Promise<void>;
  listenStop(id: string): Promise<void>;
  listenCancel(id: string): Promise<void>;
  onTranscript(cb: (event: DesktopVoiceTranscriptEvent) => void): () => void;
  /**
   * `voice.engine` is one of `capabilities().speakEngines[lang]`, left out the
   * first of them; `voice.style` one of that engine's styles, left out its
   * default. A style for EMA is refused.
   */
  speak(lang: DesktopVoiceLanguage, text: string, speed?: number, voice?: DesktopVoiceChoice): Promise<{ id: string }>;
  speakCancel(id: string): Promise<void>;
  onAudio(cb: (event: DesktopVoiceAudioEvent) => void): () => void;
}

/** The hook the desktop preload installs on `window`. Absent in a browser. */
export interface TaskTrooperDesktopHost {
  info?: () => Promise<{ app: string; version: string; platform: string }>;
  /** The local half. Absent in a browser. */
  runner?: DesktopRunnerHost;
  /**
   * Account mode. Absent in a browser and in a shell that predates it — the
   * first-run screen only offers "Hesapla" when `signIn` is here.
   */
  account?: {
    /** While `temporaryLocal`, goes back to the account still signed in to. */
    signIn(origin?: string): Promise<void>;
    /** The one call that forgets the account, `temporaryLocal` or not. */
    signOut(): Promise<void>;
    state(): Promise<DesktopAccountState>;
    /**
     * Bridge 2: bring up the shell's own API-key window. Returns nothing —
     * the keys are typed into that window, never into a page. Bridge 3: the
     * optional `prefill` focuses it on one provider, which it then asks only
     * for a token; an older shell ignores the argument. Bridge 6: a
     * `DesktopMcpKeysPrefill` opens it on one of this computer's MCP servers.
     * Absent in older shells.
     */
    openKeys?(prefill?: DesktopKeysPrefill | DesktopMcpKeysPrefill): Promise<void>;
    /** Bridge 6. Absent in a browser and in older shells. */
    mcp?: DesktopAccountMcpHost;
    /** Bridge 12. Absent in a browser and in older shells. */
    reflection?: DesktopAccountReflectionHost;
  };
  /** Absent in a browser, and in a shell older than the Settings update card. */
  updates?: DesktopUpdatesHost;
  /** Bridge 4. Absent in a browser and in older shells. */
  analytics?: DesktopAnalyticsHost;
  /** Bridge 13. Absent in a browser and in older shells; refused in local mode. */
  agentDevices?: DesktopAgentDevicesHost;
  /** Bridge 5. Absent in a browser and in older shells. */
  toolchain?: DesktopToolchainHost;
  /** Bridge 8. Absent in a browser, in older shells and in account mode. */
  remoteAccess?: DesktopRemoteAccessHost;
  /** Bridge 9. Absent in a browser and in older shells. */
  voice?: DesktopVoiceHost;
  /**
   * Where this app's API calls go: "http://127.0.0.1:<port>", no path suffix.
   *
   * Stated by the shell rather than compiled in, because the port is picked at
   * launch. A value rather than a method: `api.ts` reads it on every request,
   * and an async hop would put an await in front of every call in the app.
   */
  apiBase?: string;
  /** The bearer token for that server, generated on first run. Sync, same reason. */
  apiToken?: string;
  /**
   * Bumped when the bridge gains something a page may need to feature-test.
   * 1: `account`, `mode` and the runner's pairing calls. Absent before that.
   * 2: `account.openKeys()` and `account.state().temporaryLocal`.
   * 3: `account.openKeys(prefill)` focuses the key window on one provider.
   * 4: `analytics.get()` / `analytics.set(on)`.
   * 5: `toolchain` — detect and install the developer tools the agents use.
   * 6: `account.mcp` and `account.openKeys({mcp})` — this computer's own MCP servers.
   * 7: `analytics.track(event)` / `analytics.identify(userId)`.
   * 8: `remoteAccess` — the tunnel for the phone app (local mode only).
   * 9: `voice` — talking to an agent: speech to text and text to speech.
   * 10: `runner.wake()` — the page relays the cloud's wake signal.
   * 11: `runner.wakeListening()` — the page reports it is listening for that signal.
   * 12: `account.reflection` — the person's yes to reflection on this computer.
   * 13: `agentDevices` — agents and this computer's simulators and emulators (account mode only).
   * 14: `runner.runActivity()` — the live steps of a board run this computer carries out (account mode only).
   */
  bridgeVersion?: number;
  /**
   * Which world this page is in, synchronously: "account" when the shell shows
   * the account's web app from its own origin (no `apiBase`, no `apiToken` —
   * that page signs in with its own cookie). Absent in older shells, where it
   * is always local.
   */
  mode?: "local" | "account";
}

declare global {
  interface Window {
    /** Presence of this marker *is* the "we are in the desktop shell" contract. */
    __tasktrooperDesktop?: TaskTrooperDesktopHost;
  }
}

/**
 * The shell's local capabilities, or null in a browser.
 *
 * Read at call time rather than captured once: the preload installs the marker
 * before any of this app's code runs, but treating it as a live lookup keeps
 * the browser case a plain `null` instead of a module-load-order question.
 */
export function desktopRunner(): DesktopRunnerHost | null {
  return window.__tasktrooperDesktop?.runner ?? null;
}

export function desktopUpdates(): DesktopUpdatesHost | null {
  return window.__tasktrooperDesktop?.updates ?? null;
}

export function desktopAnalytics(): DesktopAnalyticsHost | null {
  return window.__tasktrooperDesktop?.analytics ?? null;
}

export function desktopAgentDevices(): DesktopAgentDevicesHost | null {
  return window.__tasktrooperDesktop?.mode === "account" ? (window.__tasktrooperDesktop.agentDevices ?? null) : null;
}

/** Reads a run's steps from this computer; null in a browser, an older shell and local mode. */
export function desktopRunActivity(): NonNullable<DesktopRunnerHost["runActivity"]> | null {
  const host = window.__tasktrooperDesktop;
  const read = host?.mode === "account" ? host.runner?.runActivity : undefined;
  return read ? (req) => read(req) : null;
}

export function desktopAccount(): NonNullable<TaskTrooperDesktopHost["account"]> | null {
  return window.__tasktrooperDesktop?.account ?? null;
}

const accountChangeListeners = new Set<() => void>();

/**
 * Says every mounted reader of `account.state()` that it changed. The bridge
 * has no push for it, so whoever just changed the account (the Settings card's
 * sign-out, the banner's) tells the others here; a banner that read the state
 * once at mount would otherwise stay up after the sign-out that ended it.
 */
export function announceAccountChange(): void {
  for (const listener of [...accountChangeListeners]) listener();
}

/** Subscribes to `announceAccountChange`; returns the unsubscribe. */
export function onAccountChange(listener: () => void): () => void {
  accountChangeListeners.add(listener);
  return () => {
    accountChangeListeners.delete(listener);
  };
}

export function desktopToolchain(): DesktopToolchainHost | null {
  return window.__tasktrooperDesktop?.toolchain ?? null;
}

export function desktopRemoteAccess(): DesktopRemoteAccessHost | null {
  return window.__tasktrooperDesktop?.remoteAccess ?? null;
}

export function desktopVoice(): DesktopVoiceHost | null {
  return window.__tasktrooperDesktop?.voice ?? null;
}
