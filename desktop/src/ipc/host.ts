/**
 * The contract between this shell and the web app it serves.
 *
 * The desktop app is the web app in a window, plus a supervisor. Every screen
 * the user sees is the web app's; the only thing this shell adds is the set of
 * things a browser tab cannot do — run the backend, open a native folder
 * picker, and say what this Mac can and cannot run. Those arrive as
 * `window.__tasktrooperDesktop`, installed by `preload/cloud.ts` and answered
 * by the main process.
 *
 * This file is one half of a contract whose other half is
 * `ui/src/lib/desktop-bridge.ts`. The two are separate declarations because the
 * SPA builds in a browser with no knowledge of this package; they are kept
 * structurally identical instead — a change here that is not made there shows
 * up as a page that calls a method the shell does not have.
 *
 * Nothing on this bridge is a credential for a person. In local mode
 * `apiToken` is the bearer for a loopback server this same process started; it
 * is the one value that travels shell → page, and it grants access to nothing
 * that is not already on this machine. In account mode the page is the
 * account's web app on its own origin and signs in there with its own cookie:
 * it gets no `apiBase` and no `apiToken`, and the pairing it hands this side
 * goes in, never back out (`runner.pairing()` omits the token).
 */

import type {
  AccountMode,
  AccountState,
  AgentDevicesState,
  AnalyticsState,
  Blocker,
  ChildId,
  ChildState,
  Diagnostics,
  LogLine,
  McpServersState,
  NotificationPreferences,
  PreflightReport,
  ReflectionConsentState,
  RemoteAccessState,
  RemoteBinaryDetection,
  RemoteProvider,
  RunActivityPage,
  RunnerPairingBundle,
  RunnerPairingSummary,
  ToolchainId,
  ToolchainItem,
  ToolchainJobState,
  ToolchainJobStep,
  ToolchainReport,
  TunnelStatus,
  UpdateStatus,
  VoiceAudioEvent,
  VoiceCapabilities,
  VoiceChoice,
  VoiceEngine,
  VoiceEngineOption,
  VoiceLanguage,
  VoiceTranscriptEvent,
  WorkspaceCheck,
} from "./types.js";
import type {
  AnalyticsTrackRequest,
  ChooseDirectoryRequest,
  KeysWindowPrefill,
  McpServerSetRequest,
  RemoteAccessConfigureRequest,
  RemoteAccessNgrokConnectRequest,
} from "./channels.js";

/**
 * One child process, as the page renders it.
 *
 * No pid: the page shows what is running and whether it is healthy, which is
 * all a person acts on.
 */
export interface HostChild {
  id: ChildId;
  state: ChildState;
  /** False for a child this Mac cannot run. Nothing sets it today. */
  enabled: boolean;
  restarts: number;
  detail?: string;
  nextRestartAt?: number;
  exitedAt?: number;
}

/**
 * The supervisor, reduced to what the page renders.
 *
 * `phase` is coarse on purpose: it is the same vocabulary a browser-only copy
 * of the page would use, and it keeps the web app from having to know the child
 * list to say what is going on.
 */
export interface HostRunnerSnapshot {
  phase: "idle" | "connecting" | "connected" | "degraded" | "stopping" | "failed";
  /** One line for a person: "starting the backend…". Narration, not a log. */
  detail?: string;
  since: number;
  children: HostChild[];
  /** `http://127.0.0.1:<port>` while the backend is up. */
  apiBase?: string;
  /**
   * A REQUIRED preflight item that is not `ok`, which is why the backend was
   * not started. Optional items never produce one. `blocker.id` names the item,
   * so the setup screen can point at the row rather than repeating the
   * sentence.
   */
  blocker?: Blocker;
  /** Account mode only — the runner's tunnel to the control plane. */
  tunnel?: TunnelStatus;
}

/** The whole user-facing configuration. Four fields, and one of them is a path. */
export interface HostSettings {
  workspaceDir: string;
  launchAtLogin: boolean;
  autoConnect: boolean;
  notifications: NotificationPreferences;
}

/**
 * What the page may set directly: two switches, plus the notification
 * preferences (always sent as a full object — see `validate.ts`).
 *
 * The workspace folder is deliberately NOT here. A page can ask for the native
 * picker — which the user then drives — but it cannot name a path, because
 * naming a path is naming where this app creates directories and where a Claude
 * Code session is pointed.
 */
export interface HostPreferences {
  launchAtLogin?: boolean;
  autoConnect?: boolean;
  notifications?: NotificationPreferences;
}

/** The result of the native folder picker: null when the user cancelled. */
export interface HostWorkspaceChoice {
  check: WorkspaceCheck;
  /** Present when the choice was valid and has been applied. */
  settings?: HostSettings;
}

/** Manual overrides, for what detection actually failed to find. */
export interface HostOverrides {
  claudeBin?: string;
  gitBin?: string;
  chromeBin?: string;
  appiumBin?: string;
}

export interface HostLogsRequest {
  child?: ChildId | "supervisor";
  afterSeq?: number;
  limit?: number;
}

export interface HostRunActivityRequest {
  /** The board run's id, as the task's run list names it. */
  runId: string;
  /** The `last` of the previous answer; absent reads from the start. */
  afterSeq?: number;
}

/**
 * The local half: everything a browser tab cannot do, and nothing else.
 *
 * There is no generic "run this" and no filesystem read or write. Each entry is
 * a named action whose arguments come from a fixed set (a child id, a boolean)
 * or from a native dialog the user drove.
 */
export interface DesktopRunnerHost {
  snapshot(): Promise<HostRunnerSnapshot>;
  /** Push, not poll — the main process is the only thing that knows. */
  subscribe(cb: (snapshot: HostRunnerSnapshot) => void): () => void;

  /** Start the backend: preflight, workspace, embedder, agent-server, /health. */
  connect(): Promise<HostRunnerSnapshot>;
  disconnect(): Promise<HostRunnerSnapshot>;
  restartChild(child: ChildId): Promise<HostRunnerSnapshot>;

  /**
   * Account mode only. `pair` takes the bundle `POST /api/runner/pair`
   * returned, refuses one for another origin than the account's, stores it
   * encrypted and starts the runner; `unpair` stops the runner and forgets it.
   * `pairing` is the stored bundle WITHOUT its token, `null` when unpaired.
   */
  pair(bundle: RunnerPairingBundle): Promise<HostRunnerSnapshot>;
  unpair(): Promise<HostRunnerSnapshot>;
  pairing(): Promise<RunnerPairingSummary | null>;
  /** Restart the runner — account mode's `restartChild`, one child, no id. */
  restart(): Promise<HostRunnerSnapshot>;
  /**
   * The cloud signalled that calls wait for this computer: the runner claims
   * them now. Account mode only; a runner that is not running ignores it.
   */
  wake(): Promise<void>;
  /**
   * The page is listening for that signal. Repeated every few minutes while
   * it is: the runner then says hello rarely enough to let the cloud sleep.
   */
  wakeListening(): Promise<void>;
  /**
   * The steps of a board run this computer carries out, for its own person
   * to watch: read from this computer's disk, at most 500 a call, and sent
   * nowhere. Account mode only; `known: false` for anybody else's run.
   */
  runActivity(req: HostRunActivityRequest): Promise<RunActivityPage>;

  logs(req?: HostLogsRequest): Promise<LogLine[]>;
  subscribeLogs(cb: (lines: LogLine[]) => void): () => void;
  clearLogs(): Promise<void>;

  settings(): Promise<HostSettings>;
  setPreferences(patch: HostPreferences): Promise<HostSettings>;
  chooseWorkspace(): Promise<HostWorkspaceChoice | null>;
  chooseDirectory(options?: ChooseDirectoryRequest): Promise<string | null>;
  reveal(what: "workspace" | "previous-workspace" | "logs"): Promise<void>;

  /**
   * Open an external link (a task's PR, say) in the user's real browser
   * instead of asking the hosted view to navigate there — which is what used
   * to leave the app stuck on its own loading screen with no way back.
   * Resolves false, rather than rejecting, for a link that is neither an
   * `https:` URL nor `http:` to loopback (a local preview): that is an answer
   * the page can show, not an exception.
   */
  openExternal(url: string): Promise<boolean>;

  /**
   * Tells the shell which agent-chat session, if any, is on screen — the main
   * process cannot render a screen itself, so it needs this to decide whether
   * a finished turn's notification would just repeat what the user is already
   * looking at. `null` means no chat screen is open.
   */
  reportChatFocus(focus: { agentId: string; sessionId: string } | null): Promise<void>;

  /**
   * The environment checklist, and the whole of the setup screen's data.
   *
   * `force` re-runs every probe. It is what the "Check again" button calls
   * after the user has gone away and installed something, and it must not be
   * answered from a cache — a report from before the fix says the fix did not
   * work.
   */
  preflight(force?: boolean): Promise<PreflightReport>;

  diagnostics(force?: boolean): Promise<Diagnostics>;
  setOverrides(patch: HostOverrides): Promise<Diagnostics>;
}

/**
 * Auto-update, for Settings. The same service the chrome's popup and the tray
 * read; this is a second window onto it, not a second updater.
 */
export interface DesktopUpdatesHost {
  status(): Promise<UpdateStatus>;
  subscribe(cb: (status: UpdateStatus) => void): () => void;
  /** One request to the feed. Resolves with the status, never rejects on a failed check. */
  check(): Promise<UpdateStatus>;
  /**
   * Drain the local processes, install the staged update and relaunch. A
   * no-op unless the status is `ready`.
   */
  restart(): Promise<void>;
}

/**
 * The usage count. `set(false)` stops sending at once and deletes the
 * install's random id and the stored member id.
 */
/**
 * Talking to an agent (bridgeVersion 9). The page owns the microphone and the
 * speaker; this side turns 16 kHz s16le PCM into text and text into float32
 * PCM. Each utterance and each spoken text has its own id; events carry it.
 */
export interface DesktopVoiceHost {
  capabilities(): Promise<VoiceCapabilities>;
  listenStart(lang: VoiceLanguage): Promise<{ id: string }>;
  /** About a tenth of a second of 16 kHz mono s16le PCM. */
  listenAudio(id: string, pcm: ArrayBuffer): Promise<void>;
  /** End of speech: the final text follows as an event. */
  listenStop(id: string): Promise<void>;
  listenCancel(id: string): Promise<void>;
  onTranscript(cb: (event: VoiceTranscriptEvent) => void): () => void;
  /**
   * `voice.engine` is one of `capabilities().speakEngines[lang]`, left out
   * the first of them; `voice.style` one of that engine's styles, left out
   * its default. A style for EMA is refused.
   */
  speak(lang: VoiceLanguage, text: string, speed?: number, voice?: VoiceChoice): Promise<{ id: string }>;
  speakCancel(id: string): Promise<void>;
  onAudio(cb: (event: VoiceAudioEvent) => void): () => void;
}

export interface DesktopAnalyticsHost {
  get(): Promise<AnalyticsState>;
  set(on: boolean): Promise<AnalyticsState>;
  /** One screen view or product event; ids, enums and counts only. Dropped while the count is off. */
  track(event: AnalyticsTrackRequest): Promise<void>;
  /** The signed-in member's one-way hashed id, or null on sign-out. Sent only in account mode. */
  identify(userId: string | null): Promise<void>;
}

/** Account mode only; `set(true)` asks the person in a native dialog and rejects with "declined". */
export interface DesktopAgentDevicesHost {
  get(): Promise<AgentDevicesState>;
  set(on: boolean): Promise<AgentDevicesState>;
}

/**
 * Toolchain setup: what this computer has of the developer tools agents use,
 * and installing the missing ones in the background.
 *
 * Ids in, never a command: what runs for an id on this OS is main's table.
 * `install` from the account's remote page is confirmed by the person in a
 * native dialog first and rejects with "declined" when they say no.
 */
export interface DesktopToolchainHost {
  /** Detection for this OS. Joins an in-flight sweep; `force` starts a fresh one. */
  report(force?: boolean): Promise<ToolchainReport>;
  /** What `install(ids)` would run: ids + their missing dependencies, dependencies first, installed ones dropped. */
  plan(ids: ToolchainId[]): Promise<ToolchainId[]>;
  state(): Promise<ToolchainJobState>;
  subscribe(cb: (state: ToolchainJobState) => void): () => void;
  /** Starts a job, or appends to the running one (deduped). Resolves with the new state right away — never waits for the installs. */
  install(ids: ToolchainId[]): Promise<ToolchainJobState>;
  /** Stops the running step (kills its process tree) and cancels the queued ones. */
  cancel(): Promise<ToolchainJobState>;
  /** Clears a finished job back to `idle` (the header chip goes away). No-op while running. */
  dismiss(): Promise<ToolchainJobState>;
  /** Opens the item's own `url` (from main's table, never from the page) in the real browser. */
  openPage(id: ToolchainId): Promise<void>;
}

/**
 * Remote access (local mode only): the Cloudflare or ngrok tunnel that makes the
 * phone app able to reach this computer.
 *
 * `configure` takes the form, secrets included, and answers the state WITHOUT
 * them (`secrets.<name>: boolean`). `start` enables the server's remote listener
 * and runs the tunnel; `stop` stops both. The page then calls the server's own
 * `/v1/remote-access/*` API (pairing codes, devices, audit) with `apiBase` and
 * `apiToken`, using `state().url` as the public address.
 */
export interface DesktopRemoteAccessHost {
  state(): Promise<RemoteAccessState>;
  subscribe(cb: (state: RemoteAccessState) => void): () => void;
  configure(request: RemoteAccessConfigureRequest): Promise<RemoteAccessState>;
  start(): Promise<RemoteAccessState>;
  stop(): Promise<RemoteAccessState>;
  /** Is the provider's program on this computer? `force` is implied: each call probes. */
  detect(provider: RemoteProvider): Promise<RemoteBinaryDetection>;
  /** Opens the provider's download page (from main's table) in the real browser. */
  openInstallPage(provider: RemoteProvider): Promise<void>;
  /** The tunnel process's recent output, secrets redacted. */
  logs(): Promise<string[]>;
  /** Re-reads the Cloudflare login from disk (cheap) and looks up its domain once. */
  refreshAccount(): Promise<RemoteAccessState>;
  /**
   * `cloudflared tunnel login`: opens the browser, waits for the person to pick
   * a domain, and keeps the certificate. Answers at once with `cloudflare.phase:
   * "waiting"`; the end arrives as a state push.
   */
  cloudflareLogin(): Promise<RemoteAccessState>;
  cloudflareLoginCancel(): Promise<RemoteAccessState>;
  /** Deletes the certificate (and forgets the tunnel this app made). Refused while the tunnel runs. */
  cloudflareLogout(): Promise<RemoteAccessState>;
  /** Proves the authtoken with a test tunnel, then stores it; lists domains when an API key is given. */
  ngrokConnect(request: RemoteAccessNgrokConnectRequest): Promise<RemoteAccessState>;
  ngrokDisconnect(): Promise<RemoteAccessState>;
}

/**
 * Local or account, switched at runtime.
 *
 * `signIn` stops the local backend and loads the account's sign-in page in
 * this window; the web app there pairs the runner with `runner.pair`.
 * `signOut` stops the runner and the executor, forgets the pairing, clears the
 * account's session and starts the local backend again. Local data is left
 * as it was. Both resolve once the switch is done — or never, for the page
 * that asked, when the switch replaced that page. `state()` carries more than
 * the page's half declares (`switching`, `paired`, `error`); it is a
 * superset, so the two stay assignable.
 *
 * While the member runs locally for now (`state().temporaryLocal`), `signIn`
 * goes back to the account they are still signed in to, and `signOut` is the
 * one call that forgets it.
 *
 * `openKeys` brings up the API-key window, which is this app's own — the keys
 * are typed there, never into the page that asked. It answers nothing and its
 * optional `prefill` names a provider (id, type, address, models, name) or an
 * MCP server and the variables it still needs (`{mcp, secretNames}`), but
 * never carries a key or a value, so the account's page can offer the button
 * without ever holding one.
 *
 * `mcp` (bridge 6) is this computer's own MCP servers, the list the key
 * window keeps and the runner serves: `list()` answers names, commands and
 * addresses (without their query) and which variables or headers hold a value,
 * never a value. `set()` changes one with the key window's rules (an empty
 * value keeps the stored one, a name left out is dropped, `disabled` switches
 * it off); one that would run something new rejects with "declined" unless
 * the person agrees in a native dialog, and with "busy" while that dialog is
 * open. Account mode only.
 */
export interface DesktopAccountMcpHost {
  list(): Promise<McpServersState>;
  set(request: McpServerSetRequest): Promise<McpServersState>;
  remove(name: string): Promise<McpServersState>;
}

/**
 * Reflection on this computer (bridge 12). `accept()` rejects with "declined"
 * unless the person agrees in a native dialog, and with "busy" while that is
 * open; the runner refuses a reflection until they have. Account mode only.
 */
export interface DesktopAccountReflectionHost {
  get(): Promise<ReflectionConsentState>;
  accept(): Promise<ReflectionConsentState>;
  withdraw(): Promise<ReflectionConsentState>;
}

export interface DesktopAccountHost {
  signIn(origin?: string): Promise<void>;
  signOut(): Promise<void>;
  state(): Promise<AccountState>;
  openKeys(prefill?: KeysWindowPrefill): Promise<void>;
  mcp: DesktopAccountMcpHost;
  reflection: DesktopAccountReflectionHost;
}

/**
 * What the web app finds on `window.__tasktrooperDesktop`.
 *
 * The presence of this object IS the "we are running in the desktop shell"
 * contract, and only our own preload can install it.
 */
export interface DesktopHost {
  info(): Promise<{ app: string; version: string; platform: string }>;
  /**
   * Where the page's API calls go: `http://127.0.0.1:<port>`, no path suffix.
   *
   * A value rather than a call, and it has to be: `api.ts` reads it on every
   * request path, so a promise would put an await in front of every call in the
   * app. The window is not created until the backend has answered, so this is
   * never absent in a working shell.
   */
  apiBase?: string;
  /**
   * The bearer the local backend was started with. Read synchronously for the
   * same reason `apiBase` is.
   */
  apiToken?: string;
  /**
   * Bumped when the bridge gains something a page may need to feature-test.
   * 1: `account`, `mode` and the runner's pairing calls.
   * 2: `account.openKeys()` and `account.state().temporaryLocal`.
   * 3: `account.openKeys(prefill)` focuses the key window on one provider.
   * 4: `analytics.get()` / `analytics.set(on)`.
   * 5: `toolchain` — detecting and installing the developer tools agents use.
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
  bridgeVersion: 14;
  /** Which world this page is in, read synchronously before the first render. */
  mode: AccountMode;
  account: DesktopAccountHost;
  runner: DesktopRunnerHost;
  updates: DesktopUpdatesHost;
  analytics: DesktopAnalyticsHost;
  agentDevices: DesktopAgentDevicesHost;
  toolchain: DesktopToolchainHost;
  remoteAccess: DesktopRemoteAccessHost;
  voice: DesktopVoiceHost;
}

export type {
  AccountMode,
  AccountState,
  ChooseDirectoryRequest,
  McpServersState,
  McpServerSetRequest,
  RemoteAccessConfigureRequest,
  RemoteAccessNgrokConnectRequest,
  RemoteAccessState,
  RemoteBinaryDetection,
  RemoteProvider,
  RunnerPairingBundle,
  RunnerPairingSummary,
  ToolchainId,
  ToolchainItem,
  ToolchainJobState,
  ToolchainJobStep,
  ToolchainReport,
  UpdateStatus,
  VoiceAudioEvent,
  VoiceCapabilities,
  VoiceChoice,
  VoiceEngine,
  VoiceEngineOption,
  VoiceLanguage,
  VoiceTranscriptEvent,
};
