/**
 * Runtime validation for every IPC payload.
 *
 * TypeScript types stop at the process boundary. `ipcMain.handle` receives
 * whatever the other side sent, and "the other side" is a renderer running a
 * bundle this process did not compile. So each handler runs its argument
 * through one of these before it means anything, and a failure is a thrown
 * Error the caller sees as a rejected promise — not a coerced default that
 * quietly does the wrong thing.
 *
 * Hand-written rather than a schema library: there are a handful of shapes,
 * they are all flat, and the checks that matter (a path that must be absolute,
 * an id that must be in a fixed set) are the ones a generic validator would
 * have needed custom refinements for anyway.
 */

import { isReservedMcpName } from "./mcp-names.js";
import {
  BUILT_IN_PROVIDER_TYPES,
  CHILD_IDS,
  CUSTOM_PROVIDER_TYPE,
  REMOTE_MODES,
  REMOTE_PROVIDERS,
  TOOLCHAIN_IDS,
  VOICE_ENGINES,
  type ChildId,
  type RemoteMode,
  type RemoteProvider,
  type ToolchainId,
  type ProviderKeyType,
  type NotificationPreferences,
  type RunnerPairingBundle,
  type UserSettings,
  type VoiceEngine,
  type VoiceLanguage,
} from "./types.js";
import type {
  AccountSignInRequest,
  AnalyticsIdentifyRequest,
  AnalyticsTrackRequest,
  ChatFocusRequest,
  ChooseDirectoryRequest,
  DiagnosticsRequest,
  KeyRemoveRequest,
  KeysPrefill,
  KeysWindowPrefill,
  KeySetRequest,
  McpServerRemoveRequest,
  McpServerSetRequest,
  LogsStreamRequest,
  OpenExternalRequest,
  PairRequest,
  PreflightRequest,
  RemoteAccessConfigureRequest,
  RemoteAccessNgrokConnectRequest,
  RemoteAccessProviderRequest,
  RestartChildRequest,
  RevealRequest,
  ToolchainIdRequest,
  ToolchainIdsRequest,
  ToolchainReportRequest,
} from "./channels.js";
import type { HostLogsRequest, HostOverrides, HostPreferences } from "./host.js";

export class ValidationError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "ValidationError";
  }
}

function fail(what: string): never {
  throw new ValidationError(what);
}

function asRecord(value: unknown, what: string): Record<string, unknown> {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    fail(`${what}: expected an object`);
  }
  return value as Record<string, unknown>;
}

function asString(value: unknown, what: string, { max = 4096 } = {}): string {
  if (typeof value !== "string") fail(`${what}: expected a string`);
  if (value.length > max) fail(`${what}: longer than ${max} characters`);
  return value;
}

function asInt(value: unknown, what: string, min: number, max: number): number {
  if (typeof value !== "number" || !Number.isFinite(value)) fail(`${what}: expected a finite number`);
  if (!Number.isInteger(value)) fail(`${what}: expected an integer`);
  if (value < min || value > max) fail(`${what}: out of range ${min}..${max}`);
  return value;
}

function asBoolean(value: unknown, what: string): boolean {
  if (typeof value !== "boolean") fail(`${what}: expected a boolean`);
  return value;
}

/**
 * No control characters, no newlines. Every one of these values ends up in a
 * child process's environment, an argv, a JSON config on a pipe, or a log
 * line; a newline in any of those is how one field becomes two.
 */
// eslint-disable-next-line no-control-regex -- matching control characters is the entire point.
const CONTROL_CHARS = /[\u0000-\u001f\u007f]/;

function asClean(value: unknown, what: string, opts?: { max?: number }): string {
  const s = asString(value, what, opts);
  if (CONTROL_CHARS.test(s)) fail(`${what}: contains control characters`);
  return s;
}

function asCleanNonEmpty(value: unknown, what: string, opts?: { max?: number }): string {
  const s = asClean(value, what, opts).trim();
  if (s === "") fail(`${what}: must not be empty`);
  return s;
}

const ABSOLUTE_PATH = /^(\/|[a-zA-Z]:[/\\]|\\\\)/;

function asAbsolutePath(value: unknown, what: string): string {
  const p = asCleanNonEmpty(value, what, { max: 1024 });
  if (!ABSOLUTE_PATH.test(p)) fail(`${what}: must be an absolute path`);
  return p;
}

/**
 * Reveal takes a NAME, not a path. The page cannot ask Finder to open an
 * arbitrary directory: it names one of three the main process already knows,
 * and the main process supplies the path.
 */
export function validateReveal(raw: unknown): RevealRequest {
  const o = asRecord(raw, "reveal");
  const what = asString(o.what, "reveal.what", { max: 32 });
  if (what !== "workspace" && what !== "previous-workspace" && what !== "logs") {
    fail("reveal.what: expected workspace, previous-workspace or logs");
  }
  return { what };
}

/**
 * A PR link, or any other external URL a task card wants opened. Only the
 * shape is checked here — non-empty, no control characters; whether it is
 * actually a link the OS should open is `openExternally`'s call in
 * `main/window.ts`, the one place that decision is made.
 */
export function validateOpenExternal(raw: unknown): OpenExternalRequest {
  const o = asRecord(raw, "openExternal");
  return { url: asCleanNonEmpty(o.url, "openExternal.url") };
}

/**
 * Both fields null (no chat open) or both non-empty ids — never one of each,
 * since a session id with no agent id (or the reverse) is not a screen this
 * app can render.
 */
export function validateChatFocus(raw: unknown): ChatFocusRequest {
  const o = asRecord(raw, "chatFocus");
  const agentId = o.agentId === null ? null : asCleanNonEmpty(o.agentId, "chatFocus.agentId", { max: 256 });
  const sessionId = o.sessionId === null ? null : asCleanNonEmpty(o.sessionId, "chatFocus.sessionId", { max: 256 });
  if ((agentId === null) !== (sessionId === null)) {
    fail("chatFocus: agentId and sessionId must both be null or both set");
  }
  return { agentId, sessionId };
}

export function validateDiagnosticsRequest(raw: unknown): DiagnosticsRequest {
  if (raw === undefined || raw === null) return {};
  const o = asRecord(raw, "diagnostics");
  return o.force === undefined ? {} : { force: asBoolean(o.force, "diagnostics.force") };
}

/**
 * The preflight request: one optional boolean, and nothing else will ever
 * belong here.
 *
 * It is worth saying why this validator exists at all for a payload this
 * small. `force` makes the main process re-run every probe, which spawns
 * `claude auth status` — real work, driven by a remote origin. A truthy
 * string would have been coerced by JavaScript into "always force", so a page
 * could turn a cheap read into a probe sweep on every render without ever
 * saying `true`. The narrow check is what keeps "force" a decision rather
 * than an accident.
 */
export function validatePreflightRequest(raw: unknown): PreflightRequest {
  if (raw === undefined || raw === null) return {};
  const o = asRecord(raw, "preflight");
  return o.force === undefined ? {} : { force: asBoolean(o.force, "preflight.force") };
}

export function validateToolchainReportRequest(raw: unknown): ToolchainReportRequest {
  if (raw === undefined || raw === null) return {};
  const o = asRecord(raw, "toolchain.report");
  return o.force === undefined ? {} : { force: asBoolean(o.force, "toolchain.report.force") };
}

function asToolchainId(value: unknown, what: string): ToolchainId {
  const id = asString(value, what, { max: 64 });
  if (!(TOOLCHAIN_IDS as readonly string[]).includes(id)) fail(`${what}: not a tool this app installs`);
  return id as ToolchainId;
}

/**
 * Ids only, from the fixed list — the page never names a command, a package or
 * a URL. More entries than there are tools is a malformed request rather than
 * a long one; repeats are allowed and folded.
 */
export function validateToolchainIds(raw: unknown): ToolchainIdsRequest {
  const o = asRecord(raw, "toolchain");
  if (!Array.isArray(o.ids)) fail("toolchain.ids: expected a list");
  if (o.ids.length > TOOLCHAIN_IDS.length) fail(`toolchain.ids: at most ${TOOLCHAIN_IDS.length}`);
  const ids: ToolchainId[] = [];
  o.ids.forEach((value: unknown, i) => {
    const id = asToolchainId(value, `toolchain.ids[${i}]`);
    if (!ids.includes(id)) ids.push(id);
  });
  return { ids };
}

export function validateToolchainId(raw: unknown): ToolchainIdRequest {
  const o = asRecord(raw, "toolchain");
  return { id: asToolchainId(o.id, "toolchain.id") };
}

export function validateLogsStream(raw: unknown): LogsStreamRequest {
  const o = asRecord(raw, "logsStream");
  return { on: asBoolean(o.on, "logsStream.on") };
}

export function validateRestartChild(raw: unknown): RestartChildRequest {
  const o = asRecord(raw, "restartChild");
  const child = asString(o.child, "restartChild.child", { max: 64 });
  if (!(CHILD_IDS as readonly string[]).includes(child)) fail(`restartChild.child: unknown child ${child}`);
  return { child: child as ChildId };
}

export function validateLogsRequest(raw: unknown): HostLogsRequest {
  if (raw === undefined || raw === null) return {};
  const o = asRecord(raw, "logs");
  const out: HostLogsRequest = {};
  if (o.child !== undefined) {
    const child = asString(o.child, "logs.child", { max: 64 });
    if (child !== "supervisor" && child !== "runner" && !(CHILD_IDS as readonly string[]).includes(child)) {
      fail(`logs.child: unknown child ${child}`);
    }
    out.child = child as ChildId | "supervisor";
  }
  if (o.afterSeq !== undefined) out.afterSeq = asInt(o.afterSeq, "logs.afterSeq", 0, Number.MAX_SAFE_INTEGER);
  if (o.limit !== undefined) out.limit = asInt(o.limit, "logs.limit", 1, 10_000);
  return out;
}

/**
 * The six notification switches, always given together — the settings page
 * always sends the full object (spread of the current value plus the one
 * field the user just toggled), so there is no partial-merge case to handle
 * here or in `SettingsStore`.
 */
function asNotifications(value: unknown, what: string): NotificationPreferences {
  const o = asRecord(value, what);
  return {
    enabled: asBoolean(o.enabled, `${what}.enabled`),
    analizReview: asBoolean(o.analizReview, `${what}.analizReview`),
    humanUat: asBoolean(o.humanUat, `${what}.humanUat`),
    humanNeeded: asBoolean(o.humanNeeded, `${what}.humanNeeded`),
    agentComments: asBoolean(o.agentComments, `${what}.agentComments`),
    agentChatReplies: asBoolean(o.agentChatReplies, `${what}.agentChatReplies`),
  };
}

/**
 * The whole user-facing settings surface: four fields.
 *
 * Not reachable from the bridge — the page gets `validatePreferences` below,
 * which is narrower. This one guards the settings file itself, which a person
 * can hand-edit and which is therefore untrusted input in exactly the way an
 * IPC payload is.
 */
export function validateSettingsPatch(raw: unknown): Partial<UserSettings> {
  const o = asRecord(raw, "settings");
  const out: Partial<UserSettings> = {};
  if (o.workspaceDir !== undefined) out.workspaceDir = asAbsolutePath(o.workspaceDir, "settings.workspaceDir");
  if (o.launchAtLogin !== undefined) out.launchAtLogin = asBoolean(o.launchAtLogin, "settings.launchAtLogin");
  if (o.autoConnect !== undefined) out.autoConnect = asBoolean(o.autoConnect, "settings.autoConnect");
  if (o.notifications !== undefined) out.notifications = asNotifications(o.notifications, "settings.notifications");
  if (o.mode !== undefined) {
    if (o.mode !== "local" && o.mode !== "account") fail("settings.mode: expected local or account");
    out.mode = o.mode;
  }
  if (o.accountOrigin !== undefined) out.accountOrigin = asOriginShaped(o.accountOrigin, "settings.accountOrigin");
  if (o.analytics !== undefined) out.analytics = asBoolean(o.analytics, "settings.analytics");
  if (o.agentDevices !== undefined) out.agentDevices = asBoolean(o.agentDevices, "settings.agentDevices");
  return out;
}

/**
 * The shape of an account origin, and only the shape: `http(s)://host[:port]`
 * with nothing after it. Which schemes and hosts are acceptable on this build
 * is `main/account/origin.ts`'s decision, made where it is used.
 */
function asOriginShaped(value: unknown, what: string): string {
  const raw = asCleanNonEmpty(value, what, { max: 512 });
  let url: URL;
  try {
    url = new URL(raw);
  } catch {
    fail(`${what}: not a URL`);
  }
  if (url.protocol !== "https:" && url.protocol !== "http:") fail(`${what}: expected http or https`);
  if (url.username !== "" || url.password !== "") fail(`${what}: must not carry credentials`);
  if ((url.pathname !== "/" && url.pathname !== "") || url.search !== "" || url.hash !== "") {
    fail(`${what}: expected an origin, with no path, query or fragment`);
  }
  return `${url.protocol}//${url.host}`;
}

/**
 * `account.signIn(origin?)`. The origin is optional — absent means the one
 * this app would use anyway — and only its shape is checked here.
 */
export function validateSignIn(raw: unknown): AccountSignInRequest {
  if (raw === undefined || raw === null) return {};
  const o = asRecord(raw, "signIn");
  return o.origin === undefined ? {} : { origin: asOriginShaped(o.origin, "signIn.origin") };
}

const RUN_ID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** `runner.runActivity`. The id names a file main builds the path of, so it is a UUID and nothing else. */
export function validateRunActivity(raw: unknown): { runId: string; afterSeq: number } {
  const o = asRecord(raw, "runActivity");
  const runId = asString(o.runId, "runActivity.runId", { max: 36 });
  if (!RUN_ID.test(runId)) fail("runActivity.runId: expected a run id");
  const afterSeq = o.afterSeq === undefined ? 0 : asInt(o.afterSeq, "runActivity.afterSeq", 0, Number.MAX_SAFE_INTEGER);
  return { runId: runId.toLowerCase(), afterSeq };
}

export function validateAgentDevicesSet(raw: unknown): { on: boolean } {
  const o = asRecord(raw, "agentDevices");
  return { on: asBoolean(o.on, "agentDevices.on") };
}

export function validateAnalyticsSet(raw: unknown): { on: boolean } {
  const o = asRecord(raw, "analytics");
  return { on: asBoolean(o.on, "analytics.on") };
}

// GA's own name rules (40 chars, letter first), applied to event and param names.
const ANALYTICS_NAME = /^[a-z][a-z0-9_]{0,39}$/;
// A param value is an id, an enum or a templated route — never free text. No
// whitespace and no "@" keeps a title, a sentence or an email address out.
const ANALYTICS_VALUE = /^[A-Za-z0-9_.:/-]{0,100}$/;
const ANALYTICS_MAX_PARAMS = 10;
const ANALYTICS_HASHED_USER = /^[0-9a-f]{64}$/;
// Main's own events, and the names GA reserves for itself.
const ANALYTICS_RESERVED_EVENTS = new Set([
  "app_open",
  "app_active",
  "app_remove",
  "app_update",
  "error",
  "first_open",
  "first_visit",
  "session_start",
  "user_engagement",
]);
const ANALYTICS_RESERVED_PARAMS = new Set([
  "session_id",
  "engagement_time_msec",
  "app_platform",
  "app_version",
  "platform",
  "arch",
  "mode",
]);
const ANALYTICS_RESERVED_PREFIX = /^(firebase_|ga_|google_)/;

/**
 * `analytics.track({ name, params })`. Anything that is not an id, an enum, a
 * count or a templated route is refused: this is the gate that keeps a page's
 * text out of what the desktop sends.
 */
export function validateAnalyticsTrack(raw: unknown): Required<AnalyticsTrackRequest> {
  const o = asRecord(raw, "analytics.track");
  const name = asString(o.name, "analytics.track.name", { max: 40 });
  if (!ANALYTICS_NAME.test(name) || ANALYTICS_RESERVED_PREFIX.test(name) || ANALYTICS_RESERVED_EVENTS.has(name)) {
    fail("analytics.track.name: not an allowed event name");
  }
  const params: Record<string, string | number> = {};
  if (o.params !== undefined) {
    const entries = Object.entries(asRecord(o.params, "analytics.track.params"));
    if (entries.length > ANALYTICS_MAX_PARAMS) fail(`analytics.track.params: at most ${ANALYTICS_MAX_PARAMS}`);
    for (const [key, value] of entries) {
      if (!ANALYTICS_NAME.test(key) || ANALYTICS_RESERVED_PREFIX.test(key) || ANALYTICS_RESERVED_PARAMS.has(key)) {
        fail(`analytics.track.params.${key}: not an allowed param name`);
      }
      if (typeof value === "number" && Number.isFinite(value)) params[key] = value;
      else if (typeof value === "string" && ANALYTICS_VALUE.test(value)) params[key] = value;
      else fail(`analytics.track.params.${key}: expected an id, an enum or a number`);
    }
  }
  return { name, params };
}

export function validateAnalyticsIdentify(raw: unknown): AnalyticsIdentifyRequest {
  const o = asRecord(raw, "analytics.identify");
  if (o.userId === null) return { userId: null };
  const userId = asString(o.userId, "analytics.identify.userId", { max: 64 });
  if (!ANALYTICS_HASHED_USER.test(userId)) fail("analytics.identify.userId: expected a 64-character hex hash");
  return { userId };
}

/**
 * The shape of a pairing bundle crossing IPC: every field a clean, non-empty
 * string. Shallow on purpose; `main/config/pairing.ts#asPairingBundle`
 * re-validates (`tm_base_url` https or loopback) before anything is written,
 * and the main process checks the bundle's origin against the account's.
 */
export function validatePairRequest(raw: unknown): PairRequest {
  const o = asRecord(raw, "pair");
  const b = asRecord(o.bundle, "pair.bundle");
  const bundle: RunnerPairingBundle = {
    runner_token: asCleanNonEmpty(b.runner_token, "pair.bundle.runner_token", { max: 4096 }),
    tm_base_url: asCleanNonEmpty(b.tm_base_url, "pair.bundle.tm_base_url", { max: 512 }),
    tenant_id: asCleanNonEmpty(b.tenant_id, "pair.bundle.tenant_id", { max: 256 }),
    member_uid: asCleanNonEmpty(b.member_uid, "pair.bundle.member_uid", { max: 256 }),
    paired_at: asCleanNonEmpty(b.paired_at, "pair.bundle.paired_at", { max: 64 }),
    label: asCleanNonEmpty(b.label, "pair.bundle.label", { max: 256 }),
  };
  return { bundle };
}

/**
 * The switches the page may set.
 *
 * The workspace folder is deliberately absent: it is a path this app creates
 * directories under and hands to a Claude Code session, so it changes only
 * through the native picker, which the user drives. A page that could name it
 * could point a session at any directory the user can write to.
 */
export function validatePreferences(raw: unknown): HostPreferences {
  const o = asRecord(raw, "preferences");
  const out: HostPreferences = {};
  if (o.launchAtLogin !== undefined) out.launchAtLogin = asBoolean(o.launchAtLogin, "preferences.launchAtLogin");
  if (o.autoConnect !== undefined) out.autoConnect = asBoolean(o.autoConnect, "preferences.autoConnect");
  if (o.notifications !== undefined) out.notifications = asNotifications(o.notifications, "preferences.notifications");
  return out;
}

/**
 * Overrides exist only for what detection failed to find, and each is a path
 * to an executable this app will spawn — so each is an absolute path, and an
 * explicit empty string clears the override rather than setting "".
 *
 * A path arriving from the hosted page is the one place it names a filesystem
 * location, so this is only half the check: the main process also refuses one
 * that is not an existing executable file before storing it.
 */
export function validateOverrides(raw: unknown): HostOverrides {
  const o = asRecord(raw, "overrides");
  const out: HostOverrides = {};
  const pathOrClear = (key: keyof HostOverrides, what: string): void => {
    if (o[key] === undefined) return;
    const value = asClean(o[key], what, { max: 1024 }).trim();
    out[key] = value === "" ? "" : asAbsolutePath(value, what);
  };
  pathOrClear("claudeBin", "overrides.claudeBin");
  pathOrClear("gitBin", "overrides.gitBin");
  pathOrClear("chromeBin", "overrides.chromeBin");
  pathOrClear("appiumBin", "overrides.appiumBin");
  return out;
}

export function validateChooseDirectory(raw: unknown): ChooseDirectoryRequest {
  if (raw === undefined || raw === null) return {};
  const o = asRecord(raw, "chooseDirectory");
  const out: ChooseDirectoryRequest = {};
  if (o.title !== undefined) out.title = asClean(o.title, "chooseDirectory.title", { max: 256 }).trim();
  if (o.defaultPath !== undefined) {
    const p = asClean(o.defaultPath, "chooseDirectory.defaultPath", { max: 1024 }).trim();
    if (p !== "") out.defaultPath = p;
  }
  if (o.buttonLabel !== undefined) {
    out.buttonLabel = asClean(o.buttonLabel, "chooseDirectory.buttonLabel", { max: 64 }).trim();
  }
  return out;
}

/**
 * A provider id: the identifier rule the runner holds `providers` to — a
 * built-in type's name, or a custom endpoint's UUID.
 */
const PROVIDER_ID = /^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/;

function asProviderId(value: unknown, what: string): string {
  const id = asCleanNonEmpty(value, what, { max: 64 });
  if (!PROVIDER_ID.test(id)) fail(`${what}: letters, digits, '.', '_' and '-' only`);
  return id;
}

/**
 * The API-key window's `set`. Shape only — which id a type takes, whether a
 * key may be left out and where it may travel are `main/keys/keys.ts`'s.
 *
 * No message here quotes a value it refuses: the key is one of them, and a
 * refusal is read back by the page and may reach a log.
 */
export function validateKeySet(raw: unknown): KeySetRequest {
  const o = asRecord(raw, "keys.set");
  const type = asString(o.type, "keys.set.type", { max: 64 });
  if (!(BUILT_IN_PROVIDER_TYPES as readonly string[]).includes(type) && type !== CUSTOM_PROVIDER_TYPE) {
    fail("keys.set.type: not a provider type this app offers");
  }
  const out: KeySetRequest = { type: type as ProviderKeyType };
  if (o.id !== undefined) out.id = asProviderId(o.id, "keys.set.id");
  if (o.base_url !== undefined) {
    const base = asClean(o.base_url, "keys.set.base_url", { max: 512 }).trim();
    if (base !== "") out.base_url = base;
  }
  if (o.models !== undefined) {
    if (!Array.isArray(o.models)) fail("keys.set.models: expected a list");
    if (o.models.length > 32) fail("keys.set.models: at most 32");
    out.models = o.models.map((m, i) => asCleanNonEmpty(m, `keys.set.models[${i}]`, { max: 256 }));
  }
  if (o.api_key !== undefined) {
    if (typeof o.api_key !== "string") fail("keys.set.api_key: expected a string");
    if (o.api_key.length > 4096) fail("keys.set.api_key: longer than 4096 characters");
    if (CONTROL_CHARS.test(o.api_key)) fail("keys.set.api_key: contains control characters");
    const key = o.api_key.trim();
    if (key !== "") out.api_key = key;
  }
  return out;
}

const PREFILL_UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const PREFILL_LOOPBACK = new Set(["127.0.0.1", "localhost", "[::1]"]);

function isPrefillAddress(raw: string): boolean {
  try {
    const url = new URL(raw);
    if (url.username !== "" || url.password !== "") return false;
    return url.protocol === "https:" || (url.protocol === "http:" && PREFILL_LOOPBACK.has(url.hostname));
  } catch {
    return false;
  }
}

/**
 * What the account's page may ask the key window to focus on. A key is not
 * accepted at all: a field this does not name is dropped, and `api_key` is
 * refused outright so a page that tries to send one learns it cannot.
 */
export function validateKeysPrefill(raw: unknown): KeysPrefill {
  const o = asRecord(raw, "keys.prefill");
  if ("api_key" in o) fail("keys.prefill: takes no key");
  const type = asString(o.type, "keys.prefill.type", { max: 64 });
  const builtIn = (BUILT_IN_PROVIDER_TYPES as readonly string[]).includes(type);
  if (!builtIn && type !== CUSTOM_PROVIDER_TYPE) fail("keys.prefill.type: not a provider type this app offers");
  const id = asString(o.id, "keys.prefill.id", { max: 64 });
  if (builtIn ? id !== type : !PREFILL_UUID.test(id)) {
    fail("keys.prefill.id: a built-in type's id is its type, a custom endpoint's a UUID");
  }
  const out: KeysPrefill = { id, type: type as ProviderKeyType };
  if (o.base_url !== undefined) {
    const base = asClean(o.base_url, "keys.prefill.base_url", { max: 512 }).trim();
    if (base !== "") {
      if (!isPrefillAddress(base)) fail("keys.prefill.base_url: must be https, or http to this computer");
      out.base_url = base;
    }
  }
  if (type === CUSTOM_PROVIDER_TYPE && out.base_url === undefined) {
    fail("keys.prefill.base_url: a custom endpoint needs its address");
  }
  if (o.models !== undefined) {
    if (!Array.isArray(o.models)) fail("keys.prefill.models: expected a list");
    if (o.models.length > 32) fail("keys.prefill.models: at most 32");
    out.models = o.models.map((m, i) => asCleanNonEmpty(m, `keys.prefill.models[${i}]`, { max: 256 }));
  }
  if (o.name !== undefined) {
    const name = asClean(o.name, "keys.prefill.name", { max: 120 }).trim();
    if (name !== "") out.name = name;
  }
  return out;
}

/**
 * Either focus the account's page may hand the key window. `{mcp}` names one
 * of this computer's MCP servers and the variables or headers it still needs;
 * a value is refused outright, like a key in the provider form.
 */
export function validateKeysWindowPrefill(raw: unknown): KeysWindowPrefill {
  const o = asRecord(raw, "keys.prefill");
  if (!("mcp" in o)) return validateKeysPrefill(o);
  if ("env" in o || "headers" in o || "value" in o) fail("keys.prefill: takes no value");
  const out: KeysWindowPrefill = { mcp: asMcpName(o.mcp, "keys.prefill.mcp") };
  if (o.secretNames !== undefined) {
    if (!Array.isArray(o.secretNames)) fail("keys.prefill.secretNames: expected a list");
    if (o.secretNames.length > 64) fail("keys.prefill.secretNames: at most 64");
    out.secretNames = o.secretNames.map((n, i) => {
      const name = asCleanNonEmpty(n, `keys.prefill.secretNames[${i}]`, { max: 128 });
      if (!MCP_ENV_NAME.test(name) && !MCP_HEADER_NAME.test(name)) fail(`keys.prefill.secretNames[${i}]: not a variable or header name`);
      return name;
    });
  }
  return out;
}

export function validateKeyRemove(raw: unknown): KeyRemoveRequest {
  const o = asRecord(raw, "keys.remove");
  return { id: asProviderId(o.id, "keys.remove.id") };
}

const MCP_NAME = /^[A-Za-z0-9][A-Za-z0-9-]{0,31}$/;
const MCP_ENV_NAME = /^[A-Za-z_][A-Za-z0-9_]{0,127}$/;
const MCP_HEADER_NAME = /^[!#$%&'*+.^_`|~0-9A-Za-z-]{1,128}$/;

function asMcpName(value: unknown, what: string): string {
  const name = asCleanNonEmpty(value, what, { max: 32 });
  if (!MCP_NAME.test(name)) fail(`${what}: letters, digits and '-' only`);
  return name;
}

/**
 * A map of secrets (env variables, headers). Values may be empty — that keeps
 * the stored one — and no refusal here quotes a value.
 */
function asSecretMap(value: unknown, what: string, keyPattern: RegExp, control: boolean): Record<string, string> {
  const o = asRecord(value, what);
  const entries = Object.entries(o);
  if (entries.length > 64) fail(`${what}: at most 64`);
  const out: Record<string, string> = {};
  for (const [k, v] of entries) {
    if (!keyPattern.test(k)) fail(`${what}: a name is not valid`);
    if (typeof v !== "string") fail(`${what}: a value is not a string`);
    if (v.length > 4096) fail(`${what}: a value is longer than 4096 characters`);
    if (control ? CONTROL_CHARS.test(v) : v.includes("\u0000")) fail(`${what}: a value contains control characters`);
    out[k] = v;
  }
  return out;
}

/**
 * The key window's MCP server `set`. Shape only — merging the stored secrets
 * and what the runner will accept are `main/keys/keys.ts`'s and the store's.
 */
export function validateMcpServerSet(raw: unknown): McpServerSetRequest {
  const o = asRecord(raw, "keys.mcp-set");
  const out: McpServerSetRequest = { name: asMcpName(o.name, "keys.mcp-set.name") };
  if (isReservedMcpName(out.name)) fail(`keys.mcp-set.name: '${out.name}' is reserved for TaskTrooper's own server`);
  const command = o.command === undefined ? "" : asClean(o.command, "keys.mcp-set.command", { max: 1024 }).trim();
  const url = o.url === undefined ? "" : asClean(o.url, "keys.mcp-set.url", { max: 2048 }).trim();
  if ((command === "") === (url === "")) fail("keys.mcp-set: a server has a command or a url, not both and not neither");
  if (url !== "") {
    let parsed: URL;
    try {
      parsed = new URL(url);
    } catch {
      return fail("keys.mcp-set.url: not an address");
    }
    if (!/^https?:$/.test(parsed.protocol) || parsed.username !== "" || parsed.password !== "") {
      fail("keys.mcp-set.url: must be http(s) without credentials in it");
    }
    if (o.args !== undefined || o.env !== undefined) fail("keys.mcp-set: an http server takes headers, not args or env");
    out.url = url;
    if (o.headers !== undefined) out.headers = asSecretMap(o.headers, "keys.mcp-set.headers", MCP_HEADER_NAME, true);
    return withDisabled(out, o.disabled);
  }
  if (o.headers !== undefined) fail("keys.mcp-set: a command server takes args and env, not headers");
  out.command = command;
  if (o.args !== undefined) {
    if (!Array.isArray(o.args)) fail("keys.mcp-set.args: expected a list");
    if (o.args.length > 64) fail("keys.mcp-set.args: at most 64");
    out.args = o.args.map((a, i) => {
      const arg = asString(a, `keys.mcp-set.args[${i}]`, { max: 4096 });
      if (arg.includes("\u0000")) fail(`keys.mcp-set.args[${i}]: contains a NUL`);
      return arg;
    });
  }
  if (o.env !== undefined) out.env = asSecretMap(o.env, "keys.mcp-set.env", MCP_ENV_NAME, false);
  return withDisabled(out, o.disabled);
}

function withDisabled(out: McpServerSetRequest, disabled: unknown): McpServerSetRequest {
  if (disabled === undefined) return out;
  if (typeof disabled !== "boolean") fail("keys.mcp-set.disabled: expected true or false");
  return { ...out, disabled };
}

export function validateMcpServerRemove(raw: unknown): McpServerRemoveRequest {
  const o = asRecord(raw, "keys.mcp-remove");
  return { name: asMcpName(o.name, "keys.mcp-remove.name") };
}

// --- remote access ------------------------------------------------------------

/** A DNS hostname, lowercase, at least two labels, no scheme/port/path. */
const HOSTNAME = /^(?=.{4,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/;

/**
 * What a person pastes for a domain: `https://x.example.com/`, `X.example.com`.
 * Reduced to the bare lowercase host; anything that is not one is refused.
 */
export function normalizeHostname(raw: string): string | null {
  let host = raw.trim().toLowerCase();
  host = host.replace(/^https?:\/\//, "").replace(/\/+$/, "");
  return HOSTNAME.test(host) ? host : null;
}

function asRemoteProvider(value: unknown, what: string): RemoteProvider {
  const provider = asString(value, what, { max: 32 });
  if (!(REMOTE_PROVIDERS as readonly string[]).includes(provider)) fail(`${what}: unknown provider ${provider}`);
  return provider as RemoteProvider;
}

/** Tokens are opaque, but they are one line of printable ASCII, which is all argv-free transport needs. */
function asSecretToken(value: unknown, what: string): string {
  const s = asClean(value, what, { max: 2048 }).trim();
  if (s === "") fail(`${what}: must not be empty`);
  if (!/^[\x21-\x7e]+$/.test(s)) fail(`${what}: expected printable characters without spaces`);
  return s;
}

export function validateRemoteAccessProvider(raw: unknown): RemoteAccessProviderRequest {
  const o = asRecord(raw, "remoteAccess");
  return { provider: asRemoteProvider(o.provider, "remoteAccess.provider") };
}

export function validateRemoteAccessConfigure(raw: unknown): RemoteAccessConfigureRequest {
  const o = asRecord(raw, "remoteAccess");
  const out: RemoteAccessConfigureRequest = {};
  if (o.provider !== undefined) out.provider = asRemoteProvider(o.provider, "remoteAccess.provider");
  if (o.mode !== undefined) {
    const mode = asString(o.mode, "remoteAccess.mode", { max: 16 });
    if (!(REMOTE_MODES as readonly string[]).includes(mode)) fail(`remoteAccess.mode: unknown mode ${mode}`);
    out.mode = mode as RemoteMode;
  }
  if (o.hostname !== undefined) {
    const raw = asClean(o.hostname, "remoteAccess.hostname", { max: 300 });
    if (raw.trim() === "") out.hostname = "";
    else {
      const host = normalizeHostname(raw);
      if (host === null) fail("remoteAccess.hostname: expected a hostname such as phone.example.com");
      out.hostname = host;
    }
  }
  if (o.autoStart !== undefined) out.autoStart = asBoolean(o.autoStart, "remoteAccess.autoStart");
  if (o.serverName !== undefined) out.serverName = asClean(o.serverName, "remoteAccess.serverName", { max: 80 }).trim();
  return out;
}

/** The ngrok credentials the person typed; each is printable ASCII without spaces. Neither means "refresh the domains". */
export function validateRemoteAccessNgrokConnect(raw: unknown): RemoteAccessNgrokConnectRequest {
  const o = asRecord(raw, "remoteAccess.ngrok");
  const out: RemoteAccessNgrokConnectRequest = {};
  if (o.authtoken !== undefined) out.authtoken = asSecretToken(o.authtoken, "remoteAccess.ngrok.authtoken");
  if (o.apiKey !== undefined) out.apiKey = asSecretToken(o.apiKey, "remoteAccess.ngrok.apiKey");
  return out;
}

// --- voice --------------------------------------------------------------------

const VOICE_ID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
/** 16 kHz s16le is 32 KB a second; the page sends about ten chunks a second. */
const VOICE_AUDIO_MAX_BYTES = 64 * 1024;
const VOICE_SPEAK_MAX_CHARS = 4000;

function asVoiceLanguage(value: unknown, what: string): VoiceLanguage {
  if (value === "tr" || value === "en") return value;
  fail(`${what} must be "tr" or "en"`);
}

function asVoiceId(value: unknown, what: string): string {
  if (typeof value === "string" && VOICE_ID.test(value)) return value;
  fail(`${what} must be an id this app issued`);
}

export function validateVoiceListenStart(raw: unknown): { lang: VoiceLanguage } {
  const o = asRecord(raw, "voice");
  return { lang: asVoiceLanguage(o.lang, "voice.lang") };
}

export function validateVoiceId(raw: unknown): { id: string } {
  const o = asRecord(raw, "voice");
  return { id: asVoiceId(o.id, "voice.id") };
}

export function validateVoiceListenAudio(raw: unknown): { id: string; pcm: Uint8Array } {
  const o = asRecord(raw, "voice");
  const id = asVoiceId(o.id, "voice.id");
  const pcm = o.pcm;
  const bytes =
    pcm instanceof ArrayBuffer ? new Uint8Array(pcm) : pcm instanceof Uint8Array ? pcm : fail("voice.pcm must be bytes");
  if (bytes.byteLength === 0 || bytes.byteLength > VOICE_AUDIO_MAX_BYTES || bytes.byteLength % 2 !== 0) {
    fail(`voice.pcm must be 2 to ${VOICE_AUDIO_MAX_BYTES} bytes of 16-bit samples`);
  }
  return { id, pcm: bytes };
}

const VOICE_STYLE = /^[A-Za-z0-9_]{1,32}$/;

/** `voice` and each of its fields may be null, which is the same as left out. */
export function validateVoiceSpeak(raw: unknown): { lang: VoiceLanguage; text: string; speed: number; engine?: VoiceEngine; style?: string } {
  const o = asRecord(raw, "voice");
  const lang = asVoiceLanguage(o.lang, "voice.lang");
  const text = asString(o.text, "voice.text", { max: VOICE_SPEAK_MAX_CHARS });
  if (!text.trim()) fail("voice.text must not be empty");
  let speed = 1;
  if (o.speed !== undefined) {
    if (typeof o.speed !== "number" || !Number.isFinite(o.speed) || o.speed < 0.5 || o.speed > 2) {
      fail("voice.speed must be a number from 0.5 to 2");
    }
    speed = o.speed;
  }
  const out: { lang: VoiceLanguage; text: string; speed: number; engine?: VoiceEngine; style?: string } = { lang, text, speed };
  if (o.voice === undefined || o.voice === null) return out;
  const choice = asRecord(o.voice, "voice.voice");
  if (choice.engine !== undefined && choice.engine !== null) {
    if (typeof choice.engine !== "string" || !(VOICE_ENGINES as readonly string[]).includes(choice.engine)) {
      fail(`voice.voice.engine must be one of ${VOICE_ENGINES.join(", ")}`);
    }
    out.engine = choice.engine as VoiceEngine;
  }
  if (choice.style !== undefined && choice.style !== null) {
    if (typeof choice.style !== "string" || !VOICE_STYLE.test(choice.style)) fail("voice.voice.style must be a voice style name like af_heart or F1");
    out.style = choice.style;
  }
  return out;
}
