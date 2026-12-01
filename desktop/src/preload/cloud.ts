import { contextBridge, ipcRenderer, type IpcRendererEvent } from "electron";
import {
  CLOUD_BRIDGE_KEY,
  CLOUD_CHANNELS,
  CLOUD_EVENTS,
  type AnalyticsTrackRequest,
  type ChooseDirectoryRequest,
  type KeysWindowPrefill,
  type McpServerSetRequest,
  type RemoteAccessConfigureRequest,
} from "../ipc/channels.js";
import type {
  DesktopAccountHost,
  DesktopAgentDevicesHost,
  DesktopAnalyticsHost,
  DesktopHost,
  DesktopRemoteAccessHost,
  DesktopRunnerHost,
  DesktopToolchainHost,
  DesktopUpdatesHost,
  DesktopVoiceHost,
  HostLogsRequest,
  HostRunActivityRequest,
  HostOverrides,
  HostPreferences,
  HostRunnerSnapshot,
  HostSettings,
  HostWorkspaceChoice,
} from "../ipc/host.js";
import type {
  AccountState,
  AgentDevicesState,
  AnalyticsState,
  ChildId,
  Diagnostics,
  LogLine,
  RunActivityPage,
  McpServersState,
  PreflightReport,
  ReflectionConsentState,
  RemoteAccessState,
  RemoteBinaryDetection,
  RunnerPairingBundle,
  RunnerPairingSummary,
  ToolchainId,
  ToolchainJobState,
  ToolchainReport,
  UpdateStatus,
  VoiceAudioEvent,
  VoiceCapabilities,
  VoiceTranscriptEvent,
} from "../ipc/types.js";

/**
 * The preload for the view that renders the web app — which is the entire
 * visible product.
 *
 *  - Every function here is a named action on a named channel. There is no
 *    generic `invoke(channel, args)`, because one would hand the page the whole
 *    ipcMain surface.
 *  - Every payload is validated in the main process before anything acts on it.
 *  - Every call's sender is verified in the main process against this exact
 *    view's top frame and origin, on every call.
 *  - Nothing here takes a command, and the only path the page can influence is
 *    the workspace folder — which it can ask to open a native picker for, and
 *    cannot name.
 *
 * The same preload serves both modes' pages. In local mode the one secret
 * that travels shell → page is `apiToken`, the bearer for a loopback server
 * this same process started. In account mode the page is the account's web
 * app, which signs in on its own origin with its own cookie: the main process
 * answers `apiBase` and `apiToken` with nothing, and the pairing bundle the
 * page hands over goes in only — `runner.pairing()` returns it without the
 * token.
 */

/**
 * One call, with Electron's wrapper taken off the failure.
 *
 * `ipcRenderer.invoke` rejects with "Error invoking remote method
 * 'cloud:runner:connect': Error: <the real message>". Every message the main
 * process throws here was written for a person to read, and the page renders it
 * directly — so the prefix has to come off on this side.
 */
async function call<T>(channel: string, payload?: unknown): Promise<T> {
  try {
    return (await ipcRenderer.invoke(channel, payload)) as T;
  } catch (err) {
    const raw = err instanceof Error ? err.message : String(err);
    const match = /Error invoking remote method '[^']+': (?:Error: )?(.*)/s.exec(raw);
    throw new Error((match?.[1] ?? raw).trim());
  }
}

function subscribe<T>(channel: string, cb: (payload: T) => void): () => void {
  // The page's callback is a function proxied across the context bridge.
  // Calling it is fine; storing it beyond the listener's life is not, so the
  // unsubscribe below is the only thing that outlives this closure.
  const listener = (_event: IpcRendererEvent, payload: T): void => {
    try {
      cb(payload);
    } catch {
      // A throwing page callback must not take down our listener list; the page
      // will see its own error in its own console.
    }
  };
  ipcRenderer.on(channel, listener);
  return () => {
    ipcRenderer.removeListener(channel, listener);
  };
}

/**
 * `subscribeLogs`, plus telling the main process when anybody is listening:
 * it pushes log batches only then (see `CLOUD_CHANNELS.runnerLogsStream`).
 * The page's side of the bridge is unchanged — it subscribes and unsubscribes
 * exactly as before.
 */
let logSubscribers = 0;

function subscribeLogs(cb: (lines: LogLine[]) => void): () => void {
  const off = subscribe<LogLine[]>(CLOUD_EVENTS.runnerLogs, cb);
  logSubscribers += 1;
  if (logSubscribers === 1) void call<void>(CLOUD_CHANNELS.runnerLogsStream, { on: true }).catch(() => undefined);
  let subscribed = true;
  return () => {
    if (!subscribed) return;
    subscribed = false;
    off();
    logSubscribers -= 1;
    if (logSubscribers === 0) void call<void>(CLOUD_CHANNELS.runnerLogsStream, { on: false }).catch(() => undefined);
  };
}

const runner: DesktopRunnerHost = {
  snapshot: () => call<HostRunnerSnapshot>(CLOUD_CHANNELS.runnerSnapshot),
  subscribe: (cb) => subscribe<HostRunnerSnapshot>(CLOUD_EVENTS.runnerState, cb),

  connect: () => call<HostRunnerSnapshot>(CLOUD_CHANNELS.runnerConnect),
  disconnect: () => call<HostRunnerSnapshot>(CLOUD_CHANNELS.runnerDisconnect),
  restartChild: (child: ChildId) =>
    call<HostRunnerSnapshot>(CLOUD_CHANNELS.runnerRestartChild, { child }),

  pair: (bundle: RunnerPairingBundle) => call<HostRunnerSnapshot>(CLOUD_CHANNELS.runnerPair, { bundle }),
  unpair: () => call<HostRunnerSnapshot>(CLOUD_CHANNELS.runnerUnpair),
  pairing: () => call<RunnerPairingSummary | null>(CLOUD_CHANNELS.runnerPairingInfo),
  restart: () => call<HostRunnerSnapshot>(CLOUD_CHANNELS.runnerRestart),
  wake: () => call<void>(CLOUD_CHANNELS.runnerWake),
  wakeListening: () => call<void>(CLOUD_CHANNELS.runnerListening),
  runActivity: (req: HostRunActivityRequest) => call<RunActivityPage>(CLOUD_CHANNELS.runnerRunActivity, req),

  logs: (req?: HostLogsRequest) => call<LogLine[]>(CLOUD_CHANNELS.runnerLogs, req ?? {}),
  subscribeLogs,
  clearLogs: () => call<void>(CLOUD_CHANNELS.runnerClearLogs),

  settings: () => call<HostSettings>(CLOUD_CHANNELS.settingsGet),
  setPreferences: (patch: HostPreferences) =>
    call<HostSettings>(CLOUD_CHANNELS.settingsSetPreferences, patch),
  chooseWorkspace: () => call<HostWorkspaceChoice | null>(CLOUD_CHANNELS.chooseWorkspace),
  chooseDirectory: (options?: ChooseDirectoryRequest) =>
    call<string | null>(CLOUD_CHANNELS.chooseDirectory, options),
  reveal: (what) => call<void>(CLOUD_CHANNELS.reveal, { what }),
  openExternal: (url) => call<boolean>(CLOUD_CHANNELS.openExternal, { url }),
  reportChatFocus: (focus) =>
    call<void>(CLOUD_CHANNELS.chatReportFocus, {
      agentId: focus?.agentId ?? null,
      sessionId: focus?.sessionId ?? null,
    }),

  preflight: (force?: boolean) => call<PreflightReport>(CLOUD_CHANNELS.preflight, { force }),

  diagnostics: (force?: boolean) => call<Diagnostics>(CLOUD_CHANNELS.diagnostics, { force }),
  setOverrides: (patch: HostOverrides) => call<Diagnostics>(CLOUD_CHANNELS.overridesSet, patch),
};

const account: DesktopAccountHost = {
  signIn: async (origin?: string) => {
    await call<AccountState>(CLOUD_CHANNELS.accountSignIn, origin === undefined ? {} : { origin });
  },
  signOut: async () => {
    await call<AccountState>(CLOUD_CHANNELS.accountSignOut);
  },
  state: () => call<AccountState>(CLOUD_CHANNELS.accountState),
  openKeys: async (prefill?: KeysWindowPrefill) => {
    await call<void>(CLOUD_CHANNELS.accountOpenKeys, prefill);
  },
  mcp: {
    list: () => call<McpServersState>(CLOUD_CHANNELS.accountMcpList),
    set: (request: McpServerSetRequest) => call<McpServersState>(CLOUD_CHANNELS.accountMcpSet, request),
    remove: (name: string) => call<McpServersState>(CLOUD_CHANNELS.accountMcpRemove, { name }),
  },
  reflection: {
    get: () => call<ReflectionConsentState>(CLOUD_CHANNELS.accountReflectionGet),
    accept: () => call<ReflectionConsentState>(CLOUD_CHANNELS.accountReflectionAccept),
    withdraw: () => call<ReflectionConsentState>(CLOUD_CHANNELS.accountReflectionWithdraw),
  },
};

const updates: DesktopUpdatesHost = {
  status: () => call<UpdateStatus>(CLOUD_CHANNELS.updateGet),
  subscribe: (cb) => subscribe<UpdateStatus>(CLOUD_EVENTS.updateStatus, cb),
  check: () => call<UpdateStatus>(CLOUD_CHANNELS.updateCheck),
  restart: () => call<void>(CLOUD_CHANNELS.updateRestart),
};

const agentDevices: DesktopAgentDevicesHost = {
  get: () => call<AgentDevicesState>(CLOUD_CHANNELS.agentDevicesGet),
  set: (on: boolean) => call<AgentDevicesState>(CLOUD_CHANNELS.agentDevicesSet, { on }),
};

const analytics: DesktopAnalyticsHost = {
  get: () => call<AnalyticsState>(CLOUD_CHANNELS.analyticsGet),
  set: (on: boolean) => call<AnalyticsState>(CLOUD_CHANNELS.analyticsSet, { on }),
  track: (event: AnalyticsTrackRequest) => call<void>(CLOUD_CHANNELS.analyticsTrack, event),
  identify: (userId: string | null) => call<void>(CLOUD_CHANNELS.analyticsIdentify, { userId }),
};

const toolchain: DesktopToolchainHost = {
  report: (force?: boolean) => call<ToolchainReport>(CLOUD_CHANNELS.toolchainReport, { force }),
  plan: (ids: ToolchainId[]) => call<ToolchainId[]>(CLOUD_CHANNELS.toolchainPlan, { ids }),
  state: () => call<ToolchainJobState>(CLOUD_CHANNELS.toolchainState),
  subscribe: (cb) => subscribe<ToolchainJobState>(CLOUD_EVENTS.toolchainState, cb),
  install: (ids: ToolchainId[]) => call<ToolchainJobState>(CLOUD_CHANNELS.toolchainInstall, { ids }),
  cancel: () => call<ToolchainJobState>(CLOUD_CHANNELS.toolchainCancel),
  dismiss: () => call<ToolchainJobState>(CLOUD_CHANNELS.toolchainDismiss),
  openPage: (id: ToolchainId) => call<void>(CLOUD_CHANNELS.toolchainOpenPage, { id }),
};

const remoteAccess: DesktopRemoteAccessHost = {
  state: () => call<RemoteAccessState>(CLOUD_CHANNELS.remoteAccessState),
  subscribe: (cb) => subscribe<RemoteAccessState>(CLOUD_EVENTS.remoteAccessState, cb),
  configure: (request: RemoteAccessConfigureRequest) => call<RemoteAccessState>(CLOUD_CHANNELS.remoteAccessConfigure, request),
  start: () => call<RemoteAccessState>(CLOUD_CHANNELS.remoteAccessStart),
  stop: () => call<RemoteAccessState>(CLOUD_CHANNELS.remoteAccessStop),
  detect: (provider) => call<RemoteBinaryDetection>(CLOUD_CHANNELS.remoteAccessDetect, { provider }),
  openInstallPage: (provider) => call<void>(CLOUD_CHANNELS.remoteAccessOpenInstallPage, { provider }),
  logs: () => call<string[]>(CLOUD_CHANNELS.remoteAccessLogs),
  refreshAccount: () => call<RemoteAccessState>(CLOUD_CHANNELS.remoteAccessRefreshAccount),
  cloudflareLogin: () => call<RemoteAccessState>(CLOUD_CHANNELS.remoteAccessCloudflareLogin),
  cloudflareLoginCancel: () => call<RemoteAccessState>(CLOUD_CHANNELS.remoteAccessCloudflareLoginCancel),
  cloudflareLogout: () => call<RemoteAccessState>(CLOUD_CHANNELS.remoteAccessCloudflareLogout),
  ngrokConnect: (request) => call<RemoteAccessState>(CLOUD_CHANNELS.remoteAccessNgrokConnect, request),
  ngrokDisconnect: () => call<RemoteAccessState>(CLOUD_CHANNELS.remoteAccessNgrokDisconnect),
};

const voice: DesktopVoiceHost = {
  capabilities: () => call<VoiceCapabilities>(CLOUD_CHANNELS.voiceCapabilities),
  listenStart: (lang) => call<{ id: string }>(CLOUD_CHANNELS.voiceListenStart, { lang }),
  listenAudio: (id, pcm) => call<void>(CLOUD_CHANNELS.voiceListenAudio, { id, pcm }),
  listenStop: (id) => call<void>(CLOUD_CHANNELS.voiceListenStop, { id }),
  listenCancel: (id) => call<void>(CLOUD_CHANNELS.voiceListenCancel, { id }),
  onTranscript: (cb) => subscribe<VoiceTranscriptEvent>(CLOUD_EVENTS.voiceTranscript, cb),
  speak: (lang, text, speed, voice) => call<{ id: string }>(CLOUD_CHANNELS.voiceSpeak, { lang, text, speed, voice }),
  speakCancel: (id) => call<void>(CLOUD_CHANNELS.voiceSpeakCancel, { id }),
  onAudio: (cb) => subscribe<VoiceAudioEvent>(CLOUD_EVENTS.voiceAudio, cb),
};

/**
 * The synchronous reads, made once while the preload runs.
 *
 * They have to be values before the page's first line executes: `api.ts` reads
 * the base and the token on every request, so a promise here would mean an
 * await in front of every call in the app. `sendSync` blocks this renderer for
 * one main-process property read, at a moment when there is no document to
 * block.
 *
 * An untrusted sender is answered with an empty string rather than an error, so
 * the page falls back to browser behaviour instead of failing to start over a
 * channel it should not have reached.
 */
function syncString(channel: string): string | undefined {
  const value: unknown = ipcRenderer.sendSync(channel);
  return typeof value === "string" && value !== "" ? value : undefined;
}

const apiBase = syncString(CLOUD_CHANNELS.apiBase);
const apiToken = syncString(CLOUD_CHANNELS.apiToken);
const mode = syncString(CLOUD_CHANNELS.accountMode) === "account" ? "account" : "local";

const host: DesktopHost = {
  ...(apiBase !== undefined ? { apiBase } : {}),
  ...(apiToken !== undefined ? { apiToken } : {}),
  bridgeVersion: 14,
  mode,
  info: () => call<{ app: string; version: string; platform: string }>(CLOUD_CHANNELS.hostInfo),
  account,
  runner,
  updates,
  analytics,
  agentDevices,
  toolchain,
  remoteAccess,
  voice,
};

contextBridge.exposeInMainWorld(
  CLOUD_BRIDGE_KEY,
  Object.freeze({
    ...host,
    account: Object.freeze(account),
    runner: Object.freeze(runner),
    updates: Object.freeze(updates),
    analytics: Object.freeze(analytics),
    agentDevices: Object.freeze(agentDevices),
    toolchain: Object.freeze(toolchain),
    remoteAccess: Object.freeze(remoteAccess),
    voice: Object.freeze(voice),
  }),
);
