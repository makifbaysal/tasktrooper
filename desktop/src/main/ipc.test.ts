import { describe, expect, it, vi } from "vitest";
import type { KeySetRequest } from "../ipc/channels.js";
import type { ProviderKeysState } from "../ipc/types.js";

type Handler = (event: unknown, payload?: unknown) => Promise<unknown>;

const ipc = vi.hoisted(() => ({ handlers: new Map<string, Handler>() }));

vi.mock("electron", () => ({
  ipcMain: {
    handle: (channel: string, fn: Handler) => ipc.handlers.set(channel, fn),
    on: () => undefined,
  },
  app: { getAppPath: () => "/app", isPackaged: false },
  net: { fetch: () => Promise.resolve(new Response("")) },
  protocol: { registerSchemesAsPrivileged: () => {}, handle: () => {} },
}));

const { registerIpc } = await import("./ipc.js");
const { isOwnPage, isTrustedFrame } = await import("./sender-guard.js");
const { CLOUD_CHANNELS, KEYS_CHANNELS } = await import("../ipc/channels.js");

const ACCOUNT = "https://app.tasktrooper.ai";
const KEYS_PAGE = "file:///app/dist/renderer/keys.html";
const SECRET = "sk-ant-NEVER-CROSSES-BACK-42";
const IDLE = { phase: "idle", steps: [], percent: 0 };

function contents(processId: number) {
  return { isDestroyed: () => false, mainFrame: { processId, routingId: 1 } };
}

const keysWindow = contents(1);
const accountView = contents(2);
const chrome = contents(3);

function from(sender: ReturnType<typeof contents>, url: string) {
  return { sender, senderFrame: { processId: sender.mainFrame.processId, routingId: 1, url } };
}

/**
 * The real guards, over the three WebContents a running app has: the key
 * window, the web app's view (here on the account's origin), and the chrome.
 */
function wire(mode: "local" | "account" = "account", consent: boolean | Promise<boolean> = true, plan: string[] | null = null) {
  ipc.handlers.clear();
  const calls: string[] = [];
  let accepted = false;
  const paired = true;
  let devicesAllowed = false;
  const state = (): ProviderKeysState => ({
    providers: [{ id: "anthropic", type: "anthropic", hasKey: true }],
    runnerRestarting: false,
  });
  const services = new Proxy(
    {
      keysList: () => (calls.push("list"), state()),
      keysSet: (_request: KeySetRequest) => (calls.push("set"), state()),
      keysRemove: (id: string) => (calls.push(`remove ${id}`), state()),
      openKeys: (prefill?: unknown) => void calls.push(prefill ? `openKeys ${JSON.stringify(prefill)}` : "openKeys"),
      keysPrefill: () => (calls.push("prefill"), null),
      keysMcpList: () => (calls.push("mcp-list"), { servers: [], runnerRestarting: false }),
      keysMcpSet: (_request: unknown) => (calls.push("mcp-set"), { servers: [], runnerRestarting: false }),
      keysMcpRemove: (name: string) => (calls.push(`mcp-remove ${name}`), { servers: [], runnerRestarting: false }),
      accountMcpList: () => (calls.push("account-mcp-list"), { servers: [], runnerRestarting: false }),
      accountMcpSet: (request: { name: string }) => (calls.push(`account-mcp-set ${request.name}`), { servers: [], runnerRestarting: true }),
      accountMcpRemove: (name: string) => (calls.push(`account-mcp-remove ${name}`), { servers: [], runnerRestarting: false }),
      accountMcpConsent: (request: { name: string; disabled?: boolean }) =>
        request.disabled === undefined
          ? { name: request.name, added: true, command: "uvx", args: ["mcp-for-blender"], values: [], kept: [] }
          : null,
      confirmMcpServer: (asked: { name: string }) => (calls.push(`mcp-confirm ${asked.name}`), Promise.resolve(consent)),
      accountReflectionState: () => ({ paired, accepted }),
      accountReflectionPairing: () => (calls.push("reflection-pairing"), { tenant_id: "t", member_uid: "u" }),
      accountReflectionAccept: (asked: { member_uid: string }) => void (calls.push(`reflection-accept ${asked.member_uid}`), (accepted = true)),
      accountReflectionWithdraw: () => void (calls.push("reflection-withdraw"), (accepted = false)),
      confirmReflection: () => (calls.push("reflection-confirm"), Promise.resolve(consent)),
      accountMode: () => mode,
      runActivity: (runId: string, afterSeq: number) =>
        (calls.push(`run-activity ${runId} ${afterSeq}`), Promise.resolve({ steps: [], last: afterSeq, live: true, known: true })),
      agentDevices: () => ({ allowed: devicesAllowed, inUse: 0 }),
      setAgentDevices: (on: boolean) => (calls.push(`devices-set ${on}`), { allowed: (devicesAllowed = on), inUse: 0 }),
      confirmAgentDevices: () => (calls.push("devices-confirm"), Promise.resolve(consent)),
      analyticsState: () => (calls.push("analytics-get"), { available: true, enabled: true, forcedOff: false }),
      setAnalytics: (on: boolean) => (calls.push(`analytics-set ${on}`), { available: true, enabled: on, forcedOff: false }),
      trackAnalytics: (name: string, params: Record<string, string | number>) =>
        void calls.push(`analytics-track ${name} ${JSON.stringify(params)}`),
      identifyAnalytics: (userId: string | null) => void calls.push(`analytics-identify ${userId}`),
      toolchainReport: (force: boolean) => (calls.push(`toolchain-report ${force}`), Promise.resolve({ items: [] })),
      toolchainPlan: (ids: string[]) => (calls.push(`toolchain-plan ${ids.join(",")}`), Promise.resolve(plan ?? ["homebrew", ...ids])),
      toolchainState: () => (calls.push("toolchain-state"), IDLE),
      toolchainInstall: (ids: string[]) => (calls.push(`toolchain-install ${ids.join(",")}`), Promise.resolve(IDLE)),
      toolchainEnqueue: (ids: string[]) => (calls.push(`toolchain-enqueue ${ids.join(",")}`), IDLE),
      confirmToolchainInstall: (ids: string[]) => (calls.push(`toolchain-confirm ${ids.join(",")}`), Promise.resolve(consent)),
      toolchainCancel: () => (calls.push("toolchain-cancel"), IDLE),
      toolchainDismiss: () => (calls.push("toolchain-dismiss"), IDLE),
      toolchainOpenPage: (id: string) => (calls.push(`toolchain-open ${id}`), Promise.resolve()),
      remoteAccessState: () => (calls.push("remote-state"), { tunnel: "stopped" }),
      remoteAccessConfigure: (request: Record<string, unknown>) => (calls.push(`remote-configure ${Object.keys(request).join(",")}`), { tunnel: "stopped" }),
      remoteAccessStart: () => (calls.push("remote-start"), Promise.resolve({ tunnel: "starting" })),
      remoteAccessStop: () => (calls.push("remote-stop"), Promise.resolve({ tunnel: "stopped" })),
      remoteAccessDetect: (provider: string) => (calls.push(`remote-detect ${provider}`), Promise.resolve({ provider, installed: false })),
      remoteAccessOpenInstallPage: (provider: string) => (calls.push(`remote-install-page ${provider}`), Promise.resolve()),
      remoteAccessLogs: () => (calls.push("remote-logs"), []),
      remoteAccessRefreshAccount: () => (calls.push("remote-refresh"), Promise.resolve({ tunnel: "stopped" })),
      remoteAccessCloudflareLogin: () => (calls.push("remote-cf-login"), Promise.resolve({ tunnel: "stopped" })),
      remoteAccessCloudflareLoginCancel: () => (calls.push("remote-cf-login-cancel"), Promise.resolve({ tunnel: "stopped" })),
      remoteAccessCloudflareLogout: () => (calls.push("remote-cf-logout"), Promise.resolve({ tunnel: "stopped" })),
      remoteAccessNgrokConnect: (request: Record<string, unknown>) => (calls.push(`remote-ngrok-connect ${Object.keys(request).join(",")}`), Promise.resolve({ tunnel: "stopped" })),
      remoteAccessNgrokDisconnect: () => (calls.push("remote-ngrok-disconnect"), Promise.resolve({ tunnel: "stopped" })),
    },
    {
      get: (target, key: string) =>
        key in target ? target[key as keyof typeof target] : () => { throw new Error(`unexpected ${key}`); },
    },
  );
  registerIpc(services as never, {
    isTrustedCloudSender: (event) => isTrustedFrame(event as never, accountView, ACCOUNT),
    isCloudWebContents: (event) => event.sender === accountView,
    isShellSender: (event) => event.sender === chrome,
    isKeysSender: (event) => isOwnPage(event as never, keysWindow, KEYS_PAGE),
  });
  const invoke = (channel: string, event: unknown, payload?: unknown): Promise<unknown> => {
    const handler = ipc.handlers.get(channel);
    if (!handler) throw new Error(`no handler for ${channel}`);
    return handler(event, payload);
  };
  return { calls, invoke };
}

describe("shell:keys:*", () => {
  it("answers the key window's own page", async () => {
    const { calls, invoke } = wire();
    const reply = await invoke(KEYS_CHANNELS.set, from(keysWindow, KEYS_PAGE), { type: "anthropic", api_key: SECRET });
    expect(calls).toEqual(["set"]);
    expect(JSON.stringify(reply)).not.toContain(SECRET);
  });

  it("refuses the account origin's page — a trusted cloud sender — on every keys channel, before reading the payload", async () => {
    const { calls, invoke } = wire();
    const page = from(accountView, `${ACCOUNT}/settings`);
    for (const [channel, payload] of [
      [KEYS_CHANNELS.list, undefined],
      [KEYS_CHANNELS.set, { type: "anthropic", api_key: SECRET }],
      [KEYS_CHANNELS.remove, { id: "anthropic" }],
    ] as const) {
      await expect(invoke(channel, page, payload), channel).rejects.toThrow(/refused/);
    }
    expect(calls).toEqual([]);
  });

  it("refuses the chrome, an iframe of the key window, an unknown sender, and a key window that left its page", async () => {
    const { calls, invoke } = wire();
    const senders = [
      from(chrome, "file:///app/dist/renderer/index.html"),
      { sender: keysWindow, senderFrame: { processId: 1, routingId: 7, url: KEYS_PAGE } },
      from(contents(99), KEYS_PAGE),
      from(keysWindow, "https://evil.example/keys.html"),
    ];
    for (const event of senders) {
      await expect(invoke(KEYS_CHANNELS.list, event)).rejects.toThrow(/refused/);
    }
    expect(calls).toEqual([]);
  });

  it("refuses a malformed key without quoting it back", async () => {
    const { calls, invoke } = wire();
    const bad = `${SECRET}\nX-Injected: 1`;
    const refusal = await invoke(KEYS_CHANNELS.set, from(keysWindow, KEYS_PAGE), { type: "anthropic", api_key: bad }).then(
      () => "",
      (err: unknown) => (err instanceof Error ? err.message : String(err)),
    );
    expect(refusal).toMatch(/invalid request: keys.set.api_key/);
    expect(refusal).not.toContain(SECRET);
    expect(calls).toEqual([]);
  });
});

describe("cloud:agent-devices:*", () => {
  it("takes a yes only from the native dialog, and a no from the page", async () => {
    const page = from(accountView, `${ACCOUNT}/settings`);
    const declined = wire("account", false);
    await expect(declined.invoke(CLOUD_CHANNELS.agentDevicesSet, page, { on: true })).rejects.toThrow(/declined/);
    expect(declined.calls).toEqual(["devices-confirm"]);
    const { calls, invoke } = wire("account", true);
    await expect(invoke(CLOUD_CHANNELS.agentDevicesSet, page, { on: true })).resolves.toMatchObject({ allowed: true });
    await expect(invoke(CLOUD_CHANNELS.agentDevicesSet, page, { on: false })).resolves.toMatchObject({ allowed: false });
    expect(calls).toEqual(["devices-confirm", "devices-set true", "devices-set false"]);
  });

  it("is account mode's, the page's and a boolean's", async () => {
    const local = wire("local");
    await expect(local.invoke(CLOUD_CHANNELS.agentDevicesSet, from(accountView, ACCOUNT), { on: true })).rejects.toThrow();
    const { calls, invoke } = wire("account");
    await expect(invoke(CLOUD_CHANNELS.agentDevicesSet, from(chrome, "file:///x.html"), { on: true })).rejects.toThrow(/refused/);
    await expect(invoke(CLOUD_CHANNELS.agentDevicesSet, from(accountView, ACCOUNT), { on: 1 })).rejects.toThrow(/invalid request/);
    expect([...local.calls, ...calls]).toEqual([]);
  });
});

describe("cloud:runner:run-activity", () => {
  const RUN = "0b1f6a52-7c1e-4a5b-9a53-0d6b1a2c3d4e";

  it("reads a run's steps for the account's page, by the run's id", async () => {
    const { calls, invoke } = wire("account");
    const page = from(accountView, `${ACCOUNT}/board`);
    await expect(invoke(CLOUD_CHANNELS.runnerRunActivity, page, { runId: RUN.toUpperCase(), afterSeq: 12 })).resolves.toEqual({
      steps: [],
      last: 12,
      live: true,
      known: true,
    });
    await invoke(CLOUD_CHANNELS.runnerRunActivity, page, { runId: RUN });
    expect(calls).toEqual([`run-activity ${RUN} 12`, `run-activity ${RUN} 0`]);
  });

  it("is account mode's and the page's, and takes an id, never a path", async () => {
    const local = wire("local");
    await expect(local.invoke(CLOUD_CHANNELS.runnerRunActivity, from(accountView, ACCOUNT), { runId: RUN })).rejects.toThrow(/account mode only/);
    const { calls, invoke } = wire("account");
    await expect(invoke(CLOUD_CHANNELS.runnerRunActivity, from(chrome, "file:///x.html"), { runId: RUN })).rejects.toThrow(/refused/);
    await expect(invoke(CLOUD_CHANNELS.runnerRunActivity, from(accountView, "https://evil.example/board"), { runId: RUN })).rejects.toThrow(/refused/);
    for (const runId of ["../../pairing.bin", `../${RUN}`, `${RUN}.json`, "/etc/passwd", "", 7]) {
      await expect(invoke(CLOUD_CHANNELS.runnerRunActivity, from(accountView, ACCOUNT), { runId })).rejects.toThrow(/invalid request/);
    }
    await expect(invoke(CLOUD_CHANNELS.runnerRunActivity, from(accountView, ACCOUNT), { runId: RUN, path: "/x", afterSeq: -1 })).rejects.toThrow(/invalid request/);
    expect([...local.calls, ...calls]).toEqual([]);
  });
});

describe("cloud:analytics:*", () => {
  it.each(["local", "account"] as const)("answers the web app's page in %s mode and validates the payload", async (mode) => {
    const { calls, invoke } = wire(mode);
    const page = from(accountView, `${ACCOUNT}/settings`);
    await expect(invoke(CLOUD_CHANNELS.analyticsGet, page)).resolves.toMatchObject({ enabled: true });
    await expect(invoke(CLOUD_CHANNELS.analyticsSet, page, { on: false })).resolves.toMatchObject({ enabled: false });
    await expect(invoke(CLOUD_CHANNELS.analyticsSet, page, { on: "no" })).rejects.toThrow(/invalid request/);
    expect(calls).toEqual(["analytics-get", "analytics-set false"]);
  });

  it("passes a screen view through and refuses free text, reserved names and unhashed ids", async () => {
    const { calls, invoke } = wire("account");
    const page = from(accountView, `${ACCOUNT}/board`);
    const hashed = "a".repeat(64);
    await invoke(CLOUD_CHANNELS.analyticsTrack, page, {
      name: "page_view",
      params: { screen_name: "board", page_location: `${ACCOUNT}/projects/:projectId` },
    });
    await invoke(CLOUD_CHANNELS.analyticsIdentify, page, { userId: hashed });
    await invoke(CLOUD_CHANNELS.analyticsIdentify, page, { userId: null });
    for (const bad of [
      { name: "task_create", params: { title: "Fix the login page" } },
      { name: "member_invite", params: { email: "someone@example.com" } },
      { name: "app_open" },
      { name: "firebase_campaign" },
      { name: "Task Create" },
      { name: "task_create", params: { app_version: "9.9.9" } },
      { name: "task_create", params: { nested: { a: 1 } } },
    ]) {
      await expect(invoke(CLOUD_CHANNELS.analyticsTrack, page, bad)).rejects.toThrow(/invalid request/);
    }
    await expect(invoke(CLOUD_CHANNELS.analyticsIdentify, page, { userId: "uid-123" })).rejects.toThrow(/invalid request/);
    expect(calls).toEqual([
      `analytics-track page_view {"screen_name":"board","page_location":"${ACCOUNT}/projects/:projectId"}`,
      `analytics-identify ${hashed}`,
      "analytics-identify null",
    ]);
  });

  it("refuses any other sender", async () => {
    const { calls, invoke } = wire("account");
    await expect(invoke(CLOUD_CHANNELS.analyticsTrack, from(chrome, "file:///x.html"), { name: "page_view" })).rejects.toThrow(/refused/);
    await expect(invoke(CLOUD_CHANNELS.analyticsGet, from(chrome, "file:///x.html"))).rejects.toThrow(/refused/);
    await expect(invoke(CLOUD_CHANNELS.analyticsSet, from(chrome, "file:///x.html"), { on: false })).rejects.toThrow(/refused/);
    await expect(invoke(CLOUD_CHANNELS.analyticsSet, from(contents(99), ACCOUNT), { on: false })).rejects.toThrow(/refused/);
    expect(calls).toEqual([]);
  });
});

describe("shell:keys:mcp-*", () => {
  const server = { name: "notes", command: "/bin/notes", env: { NOTES_TOKEN: SECRET } };

  it("answers the key window's own page, without a secret in the reply", async () => {
    const { calls, invoke } = wire();
    const page = from(keysWindow, KEYS_PAGE);
    const replies = [
      await invoke(KEYS_CHANNELS.mcpList, page),
      await invoke(KEYS_CHANNELS.mcpSet, page, server),
      await invoke(KEYS_CHANNELS.mcpRemove, page, { name: "notes" }),
    ];
    expect(calls).toEqual(["mcp-list", "mcp-set", "mcp-remove notes"]);
    expect(JSON.stringify(replies)).not.toContain(SECRET);
  });

  it("refuses the account's page, the chrome and a stranger on every MCP channel, before reading the payload", async () => {
    const { calls, invoke } = wire();
    const senders = [
      from(accountView, `${ACCOUNT}/settings`),
      from(chrome, "file:///app/dist/renderer/index.html"),
      from(contents(99), KEYS_PAGE),
      from(keysWindow, "https://evil.example/keys.html"),
    ];
    for (const page of senders) {
      for (const [channel, payload] of [
        [KEYS_CHANNELS.mcpList, undefined],
        [KEYS_CHANNELS.mcpSet, server],
        [KEYS_CHANNELS.mcpRemove, { name: "notes" }],
      ] as const) {
        await expect(invoke(channel, page, payload), channel).rejects.toThrow(/refused/);
      }
    }
    expect(calls).toEqual([]);
  });

  it("refuses a malformed server without quoting its secret", async () => {
    const { calls, invoke } = wire();
    const bad = `${SECRET}\nX-Injected: 1`;
    const refusal = await invoke(KEYS_CHANNELS.mcpSet, from(keysWindow, KEYS_PAGE), {
      name: "wiki",
      url: "https://wiki.example/mcp",
      headers: { Authorization: bad },
    }).then(
      () => "",
      (err: unknown) => (err instanceof Error ? err.message : String(err)),
    );
    expect(refusal).toMatch(/invalid request: keys.mcp-set.headers/);
    expect(refusal).not.toContain(SECRET);
    expect(calls).toEqual([]);
  });
});

describe("cloud:account:open-keys", () => {
  it("lets the account's page open the window, and gives it nothing back", async () => {
    const { calls, invoke } = wire();
    await expect(invoke(CLOUD_CHANNELS.accountOpenKeys, from(accountView, `${ACCOUNT}/settings`))).resolves.toBeUndefined();
    expect(calls).toEqual(["openKeys"]);
  });

  it("hands the window a validated prefill and refuses one that carries a key or a bad address", async () => {
    const { calls, invoke } = wire();
    const page = from(accountView, `${ACCOUNT}/settings`);
    const prefill = { id: "openai", type: "openai" };
    await expect(invoke(CLOUD_CHANNELS.accountOpenKeys, page, prefill)).resolves.toBeUndefined();
    expect(calls).toEqual([`openKeys ${JSON.stringify(prefill)}`]);

    const refusals = [
      { ...prefill, api_key: SECRET },
      { id: "8f0e7c0a-1b2c-4d5e-9f00-0123456789ab", type: "openai_compatible", base_url: "http://evil.example/v1" },
      { id: "not-a-uuid", type: "openai_compatible", base_url: "https://x.example/v1" },
    ];
    for (const bad of refusals) {
      const message = await invoke(CLOUD_CHANNELS.accountOpenKeys, page, bad).then(
        () => "",
        (err: Error) => err.message,
      );
      expect(message, JSON.stringify(bad)).not.toBe("");
      expect(message).not.toContain(SECRET);
    }
    expect(calls).toHaveLength(1);
  });

  it("answers the prefill only to the key window's own page, and never with a key", async () => {
    const { calls, invoke } = wire();
    await expect(invoke(KEYS_CHANNELS.prefill, from(accountView, `${ACCOUNT}/settings`))).rejects.toThrow(/refused/);
    expect(calls).toEqual([]);
    const reply = await invoke(KEYS_CHANNELS.prefill, from(keysWindow, KEYS_PAGE));
    expect(JSON.stringify(reply)).not.toContain(SECRET);
    expect(calls).toEqual(["prefill"]);
  });

  it("is the only keys channel a cloud page can reach", () => {
    wire();
    const cloudKeyChannels = [...ipc.handlers.keys()].filter((c) => c.startsWith("cloud:") && c.includes("key"));
    expect(cloudKeyChannels).toEqual([CLOUD_CHANNELS.accountOpenKeys]);
  });
});

describe("cloud:account:mcp-*", () => {
  const page = from(accountView, `${ACCOUNT}/mcp-servers`);
  const blender = { name: "blender", command: "uvx", args: ["mcp-for-blender"] };

  it("lets the account's page list, add and remove this computer's servers, asking the person before it runs anything new", async () => {
    const { calls, invoke } = wire();
    await invoke(CLOUD_CHANNELS.accountMcpList, page);
    await expect(invoke(CLOUD_CHANNELS.accountMcpSet, page, blender)).resolves.toEqual({ servers: [], runnerRestarting: true });
    await invoke(CLOUD_CHANNELS.accountMcpSet, page, { ...blender, disabled: true });
    await invoke(CLOUD_CHANNELS.accountMcpRemove, page, { name: "blender" });
    expect(calls).toEqual([
      "account-mcp-list",
      "mcp-confirm blender",
      "account-mcp-set blender",
      "account-mcp-set blender",
      "account-mcp-remove blender",
    ]);
  });

  it("stores nothing when the person declines", async () => {
    const { calls, invoke } = wire("account", false);
    await expect(invoke(CLOUD_CHANNELS.accountMcpSet, page, blender)).rejects.toThrow(/declined/);
    expect(calls).toEqual(["mcp-confirm blender"]);
  });

  it("answers busy while a dialog is already open", async () => {
    let agree: (yes: boolean) => void = () => undefined;
    const { calls, invoke } = wire("account", new Promise<boolean>((resolve) => (agree = resolve)));
    const first = invoke(CLOUD_CHANNELS.accountMcpSet, page, blender);
    await expect(invoke(CLOUD_CHANNELS.accountMcpSet, page, { ...blender, name: "other" })).rejects.toThrow(/busy/);
    agree(true);
    await first;
    expect(calls).toEqual(["mcp-confirm blender", "account-mcp-set blender"]);
  });

  it("is account mode's only", async () => {
    const { calls, invoke } = wire("local");
    const local = from(accountView, ACCOUNT);
    await expect(invoke(CLOUD_CHANNELS.accountMcpList, local)).rejects.toThrow(/account mode only/);
    await expect(invoke(CLOUD_CHANNELS.accountMcpSet, local, blender)).rejects.toThrow(/account mode only/);
    expect(calls).toEqual([]);
  });

  it("refuses the key window, the chrome and a stranger before reading the payload", async () => {
    const { calls, invoke } = wire();
    for (const sender of [from(keysWindow, KEYS_PAGE), from(chrome, "file:///app/dist/renderer/index.html"), from(contents(99), ACCOUNT)]) {
      for (const [channel, payload] of [
        [CLOUD_CHANNELS.accountMcpList, undefined],
        [CLOUD_CHANNELS.accountMcpSet, blender],
        [CLOUD_CHANNELS.accountMcpRemove, { name: "blender" }],
      ] as const) {
        await expect(invoke(channel, sender, payload), channel).rejects.toThrow(/refused/);
      }
    }
    expect(calls).toEqual([]);
  });
});

describe("cloud:account:reflection-*", () => {
  const page = from(accountView, ACCOUNT);

  it("asks the person once, and can be withdrawn", async () => {
    const { calls, invoke } = wire();
    await expect(invoke(CLOUD_CHANNELS.accountReflectionGet, page)).resolves.toEqual({ paired: true, accepted: false });
    await expect(invoke(CLOUD_CHANNELS.accountReflectionAccept, page)).resolves.toEqual({ paired: true, accepted: true });
    await invoke(CLOUD_CHANNELS.accountReflectionAccept, page);
    await expect(invoke(CLOUD_CHANNELS.accountReflectionWithdraw, page)).resolves.toEqual({ paired: true, accepted: false });
    expect(calls).toEqual(["reflection-pairing", "reflection-confirm", "reflection-accept u", "reflection-withdraw"]);
  });

  it("accepts nothing when the person declines, or while the dialog is open", async () => {
    const no = wire("account", false);
    await expect(no.invoke(CLOUD_CHANNELS.accountReflectionAccept, page)).rejects.toThrow(/declined/);
    expect(no.calls).toEqual(["reflection-pairing", "reflection-confirm"]);

    let agree: (yes: boolean) => void = () => undefined;
    const open = wire("account", new Promise<boolean>((resolve) => (agree = resolve)));
    const first = open.invoke(CLOUD_CHANNELS.accountReflectionAccept, page);
    await expect(open.invoke(CLOUD_CHANNELS.accountReflectionAccept, page)).rejects.toThrow(/busy/);
    agree(true);
    await first;
    expect(open.calls).toEqual(["reflection-pairing", "reflection-confirm", "reflection-pairing", "reflection-accept u"]);
  });

  it("is account mode's only, and only the account page's", async () => {
    const channels = [CLOUD_CHANNELS.accountReflectionGet, CLOUD_CHANNELS.accountReflectionAccept, CLOUD_CHANNELS.accountReflectionWithdraw];
    const local = wire("local");
    for (const channel of channels) await expect(local.invoke(channel, page)).rejects.toThrow(/account mode only/);
    const { calls, invoke } = wire();
    for (const channel of channels) {
      for (const sender of [from(keysWindow, KEYS_PAGE), from(chrome, "file:///app/dist/renderer/index.html"), from(contents(99), ACCOUNT)]) {
        await expect(invoke(channel, sender)).rejects.toThrow(/refused/);
      }
    }
    expect([...calls, ...local.calls]).toEqual([]);
  });
});

describe("cloud:toolchain:*", () => {
  const TOOLCHAIN = [
    [CLOUD_CHANNELS.toolchainReport, { force: true }],
    [CLOUD_CHANNELS.toolchainPlan, { ids: ["node"] }],
    [CLOUD_CHANNELS.toolchainState, undefined],
    [CLOUD_CHANNELS.toolchainInstall, { ids: ["node"] }],
    [CLOUD_CHANNELS.toolchainCancel, undefined],
    [CLOUD_CHANNELS.toolchainDismiss, undefined],
    [CLOUD_CHANNELS.toolchainOpenPage, { id: "xcode" }],
  ] as const;

  it("registers all seven channels", () => {
    wire();
    for (const [channel] of TOOLCHAIN) expect(ipc.handlers.has(channel), channel).toBe(true);
  });

  it("answers the local app's page in local mode, installing without a dialog", async () => {
    const { calls, invoke } = wire("local");
    const page = from(accountView, ACCOUNT);
    for (const [channel, payload] of TOOLCHAIN) await invoke(channel, page, payload);
    expect(calls).toEqual([
      "toolchain-report true",
      "toolchain-plan node",
      "toolchain-state",
      "toolchain-install node",
      "toolchain-cancel",
      "toolchain-dismiss",
      "toolchain-open xcode",
    ]);
  });

  it("asks the person natively before the account's page installs anything, and enqueues exactly what they saw", async () => {
    const { calls, invoke } = wire("account", true);
    await invoke(CLOUD_CHANNELS.toolchainInstall, from(accountView, `${ACCOUNT}/home`), { ids: ["node"] });
    expect(calls).toEqual(["toolchain-plan node", "toolchain-confirm homebrew,node", "toolchain-enqueue homebrew,node"]);
  });

  it("shows no dialog when there is nothing left to install", async () => {
    const { calls, invoke } = wire("account", true, []);
    await invoke(CLOUD_CHANNELS.toolchainInstall, from(accountView, `${ACCOUNT}/home`), { ids: ["node"] });
    expect(calls).toEqual(["toolchain-plan node", "toolchain-state"]);
  });

  it("answers \"busy\" to a second install while the first one's dialog is open", async () => {
    let answer: (yes: boolean) => void = () => undefined;
    const pending = new Promise<boolean>((resolve) => {
      answer = resolve;
    });
    const { calls, invoke } = wire("account", pending);
    const page = from(accountView, `${ACCOUNT}/home`);
    const first = invoke(CLOUD_CHANNELS.toolchainInstall, page, { ids: ["node"] });
    await new Promise((r) => setTimeout(r, 0));
    await expect(invoke(CLOUD_CHANNELS.toolchainInstall, page, { ids: ["go"] })).rejects.toThrow(/^busy$/);
    answer(true);
    await first;
    expect(calls).toEqual(["toolchain-plan node", "toolchain-confirm homebrew,node", "toolchain-enqueue homebrew,node"]);
    await invoke(CLOUD_CHANNELS.toolchainInstall, page, { ids: ["go"] });
    expect(calls.at(-1)).toBe("toolchain-enqueue homebrew,go");
  });

  it("rejects with \"declined\" when the person cancels the dialog, and installs nothing", async () => {
    const { calls, invoke } = wire("account", false);
    await expect(invoke(CLOUD_CHANNELS.toolchainInstall, from(accountView, `${ACCOUNT}/home`), { ids: ["node"] })).rejects.toThrow(
      /^declined$/,
    );
    expect(calls).toEqual(["toolchain-plan node", "toolchain-confirm homebrew,node"]);
  });

  it("lets the account's page read, plan, cancel and open pages without a dialog", async () => {
    const { calls, invoke } = wire("account", false);
    const page = from(accountView, `${ACCOUNT}/settings`);
    for (const [channel, payload] of TOOLCHAIN.filter(([c]) => c !== CLOUD_CHANNELS.toolchainInstall)) {
      await invoke(channel, page, payload);
    }
    expect(calls.some((c) => c.startsWith("toolchain-confirm"))).toBe(false);
    expect(calls).toHaveLength(6);
  });

  it("refuses the chrome, a stranger and a page that left its origin, before reading the payload", async () => {
    const { calls, invoke } = wire("account");
    for (const event of [from(chrome, "file:///app/dist/renderer/index.html"), from(contents(99), ACCOUNT), from(accountView, "https://evil.example/")]) {
      for (const [channel, payload] of TOOLCHAIN) {
        await expect(invoke(channel, event, payload), channel).rejects.toThrow(/refused/);
      }
    }
    expect(calls).toEqual([]);
  });

  it("takes ids only: a command, a URL or an unknown id is an invalid request", async () => {
    const { calls, invoke } = wire("local");
    const page = from(accountView, ACCOUNT);
    for (const payload of [{ ids: ["brew install wget"] }, { ids: "node" }, { ids: ["https://evil.example/x.sh"] }]) {
      await expect(invoke(CLOUD_CHANNELS.toolchainInstall, page, payload)).rejects.toThrow(/invalid request/);
    }
    await expect(invoke(CLOUD_CHANNELS.toolchainOpenPage, page, { id: "https://evil.example" })).rejects.toThrow(/invalid request/);
    await expect(invoke(CLOUD_CHANNELS.toolchainReport, page, { force: "yes" })).rejects.toThrow(/invalid request/);
    expect(calls).toEqual([]);
  });
});

describe("cloud:remote-access:*", () => {
  const AUTHTOKEN = "2abcDEF1234ghi_5JkLmNoPqRsTuVwXyZ12";

  it("answers the local page, validates the form and passes the ngrok credentials in", async () => {
    const { calls, invoke } = wire("local");
    const page = from(accountView, `${ACCOUNT}/settings`);
    await invoke(CLOUD_CHANNELS.remoteAccessState, page);
    await invoke(CLOUD_CHANNELS.remoteAccessConfigure, page, { provider: "cloudflare", mode: "named", hostname: "https://Phone.Example.com/" });
    await invoke(CLOUD_CHANNELS.remoteAccessStart, page);
    await invoke(CLOUD_CHANNELS.remoteAccessDetect, page, { provider: "ngrok" });
    await invoke(CLOUD_CHANNELS.remoteAccessOpenInstallPage, page, { provider: "cloudflare" });
    await invoke(CLOUD_CHANNELS.remoteAccessStop, page);
    await invoke(CLOUD_CHANNELS.remoteAccessLogs, page);
    await invoke(CLOUD_CHANNELS.remoteAccessRefreshAccount, page);
    await invoke(CLOUD_CHANNELS.remoteAccessCloudflareLogin, page);
    await invoke(CLOUD_CHANNELS.remoteAccessCloudflareLoginCancel, page);
    await invoke(CLOUD_CHANNELS.remoteAccessCloudflareLogout, page);
    await invoke(CLOUD_CHANNELS.remoteAccessNgrokConnect, page, { authtoken: AUTHTOKEN, apiKey: "2xYz_apiKey123" });
    await invoke(CLOUD_CHANNELS.remoteAccessNgrokConnect, page, {});
    await invoke(CLOUD_CHANNELS.remoteAccessNgrokDisconnect, page);
    expect(calls).toEqual([
      "remote-state",
      "remote-configure provider,mode,hostname",
      "remote-start",
      "remote-detect ngrok",
      "remote-install-page cloudflare",
      "remote-stop",
      "remote-logs",
      "remote-refresh",
      "remote-cf-login",
      "remote-cf-login-cancel",
      "remote-cf-logout",
      "remote-ngrok-connect authtoken,apiKey",
      "remote-ngrok-connect ",
      "remote-ngrok-disconnect",
    ]);
  });

  it("refuses a malformed form without echoing the token back", async () => {
    const { calls, invoke } = wire("local");
    const page = from(accountView, `${ACCOUNT}/settings`);
    const bad = [
      { provider: "pwn" },
      { mode: "root" },
      { hostname: "evil.com/../x; rm" },
    ];
    for (const payload of bad) {
      const refusal = await invoke(CLOUD_CHANNELS.remoteAccessConfigure, page, payload).then(
        () => "",
        (err: unknown) => (err instanceof Error ? err.message : String(err)),
      );
      expect(refusal, JSON.stringify(payload)).toMatch(/invalid request/);
    }
    for (const payload of [{ authtoken: `${AUTHTOKEN}\nX: 1` }, { authtoken: "has space inside" }, { apiKey: "" }, "authtoken"]) {
      const refusal = await invoke(CLOUD_CHANNELS.remoteAccessNgrokConnect, page, payload).then(
        () => "",
        (err: unknown) => (err instanceof Error ? err.message : String(err)),
      );
      expect(refusal, JSON.stringify(payload)).toMatch(/invalid request/);
      expect(refusal).not.toContain(AUTHTOKEN);
    }
    await expect(invoke(CLOUD_CHANNELS.remoteAccessDetect, page, { provider: "tailscale" })).rejects.toThrow(/invalid request/);
    expect(calls).toEqual([]);
  });

  it("refuses every remote access channel in account mode, even for the trusted account page", async () => {
    const { calls, invoke } = wire("account");
    const page = from(accountView, `${ACCOUNT}/settings`);
    for (const [channel, payload] of [
      [CLOUD_CHANNELS.remoteAccessState, undefined],
      [CLOUD_CHANNELS.remoteAccessConfigure, { autoStart: true }],
      [CLOUD_CHANNELS.remoteAccessStart, undefined],
      [CLOUD_CHANNELS.remoteAccessStop, undefined],
      [CLOUD_CHANNELS.remoteAccessDetect, { provider: "ngrok" }],
      [CLOUD_CHANNELS.remoteAccessOpenInstallPage, { provider: "ngrok" }],
      [CLOUD_CHANNELS.remoteAccessLogs, undefined],
      [CLOUD_CHANNELS.remoteAccessRefreshAccount, undefined],
      [CLOUD_CHANNELS.remoteAccessCloudflareLogin, undefined],
      [CLOUD_CHANNELS.remoteAccessCloudflareLoginCancel, undefined],
      [CLOUD_CHANNELS.remoteAccessCloudflareLogout, undefined],
      [CLOUD_CHANNELS.remoteAccessNgrokConnect, { authtoken: AUTHTOKEN }],
      [CLOUD_CHANNELS.remoteAccessNgrokDisconnect, undefined],
    ] as const) {
      await expect(invoke(channel, page, payload), channel).rejects.toThrow(/locally/);
    }
    expect(calls).toEqual([]);
  });

  it("refuses any other sender before looking at the payload", async () => {
    const { calls, invoke } = wire("local");
    for (const sender of [from(chrome, "file:///x.html"), from(contents(99), ACCOUNT), from(accountView, "https://evil.example/")]) {
      await expect(invoke(CLOUD_CHANNELS.remoteAccessStart, sender)).rejects.toThrow(/refused/);
      await expect(invoke(CLOUD_CHANNELS.remoteAccessNgrokConnect, sender, { authtoken: AUTHTOKEN })).rejects.toThrow(/refused/);
      await expect(invoke(CLOUD_CHANNELS.remoteAccessCloudflareLogin, sender)).rejects.toThrow(/refused/);
    }
    expect(calls).toEqual([]);
  });
});
