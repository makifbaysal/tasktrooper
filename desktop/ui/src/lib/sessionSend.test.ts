import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { SessionMessage, SessionRun } from "@/api";
import { sendSessionMessageWithRecovery } from "@/lib/sessionSend";
import type { ChatStreamEvent } from "@/lib/sse";

const { getSession, sessionActivity, runSteps, sendMessageStream } = vi.hoisted(() => ({
  getSession: vi.fn(),
  sessionActivity: vi.fn(),
  runSteps: vi.fn(),
  sendMessageStream: vi.fn(),
}));

vi.mock("@/api", async () => {
  const actual = await vi.importActual<typeof import("@/api")>("@/api");
  return { ...actual, api: { ...actual.api, getSession, sessionActivity, runSteps, sendMessageStream } };
});

const run: SessionRun = { id: "run-1", request_id: "", status: "running", started_at: "2026-11-30T10:00:00Z" };
const reply: SessionMessage = { id: "m1", role: "assistant", content: "done", created_at: "2026-11-30T10:01:00Z" };

// A stream the test drives: events arrive when pushed, keepalives via alive().
function fakeStream() {
  const pending: (ChatStreamEvent | Error | null)[] = [];
  let wake: () => void = () => {};
  let onAlive: () => void = () => {};
  const push = (item: ChatStreamEvent | Error | null) => {
    onAlive();
    pending.push(item);
    wake();
  };
  sendMessageStream.mockImplementation(async function* (
    _id: string,
    _content: string,
    options: { onAlive?: () => void; signal?: AbortSignal },
  ) {
    onAlive = options.onAlive ?? (() => {});
    onAlive();
    options.signal?.addEventListener("abort", () => push(new DOMException("aborted", "AbortError")));
    for (;;) {
      while (pending.length === 0) await new Promise<void>((resolve) => (wake = resolve));
      const item = pending.shift()!;
      if (item === null) return;
      if (item instanceof Error) throw item;
      yield item;
    }
  });
  return { push, alive: () => onAlive() };
}

const advance = (ms: number) => vi.advanceTimersByTimeAsync(ms);
const reads = () => getSession.mock.calls.length;

// Seconds go by with the server's 15 s keepalive, as long as the stream lives.
async function streaming(stream: { alive: () => void }, seconds: number) {
  for (let s = 1; s <= seconds; s++) {
    await advance(1000);
    if (s % 15 === 0) stream.alive();
  }
}

function send(extra: Partial<Parameters<typeof sendSessionMessageWithRecovery>[2]> = {}) {
  const result = sendSessionMessageWithRecovery("s1", "hi", { baselineAssistantCount: 0, onProgress: () => {}, ...extra });
  result.catch(() => {});
  return result;
}

describe("sendSessionMessageWithRecovery polling", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    getSession.mockReset().mockResolvedValue({ session: {}, messages: [], actions: [] });
    sessionActivity.mockReset().mockResolvedValue({ runs: [run] });
    runSteps.mockReset().mockResolvedValue({ steps: [] });
    sendMessageStream.mockReset();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("reads the session every 10 s, not every 2 s, while the stream is heard from", async () => {
    const stream = fakeStream();
    void send();
    await streaming(stream, 62);
    // The first read at 2 s finds the run; then one every 10 s.
    expect(reads()).toBe(7);
    expect(sessionActivity.mock.calls.length).toBe(7);
  });

  it("keeps the 2 s poll until the turn's run has been read", async () => {
    sessionActivity.mockResolvedValue({ runs: [] });
    const stream = fakeStream();
    void send();
    await streaming(stream, 10);
    expect(reads()).toBe(5);
  });

  it("goes back to 2 s once the stream falls silent without an error, and recovers the reply", async () => {
    const stream = fakeStream();
    const result = send();
    await streaming(stream, 30);
    await advance(36_000);
    const before = reads();
    await advance(10_000);
    expect(reads() - before).toBe(5);

    getSession.mockResolvedValue({ session: {}, messages: [reply], actions: [] });
    await advance(2000);
    await expect(result).resolves.toMatchObject({ status: "recovered", messages: [reply] });
  });

  it("polls every 2 s against a server that sends no bytes at all", async () => {
    sendMessageStream.mockImplementation(async function* () {
      await new Promise(() => {});
      yield { kind: "done" };
    });
    void send();
    await advance(10_000);
    expect(reads()).toBe(5);
  });

  it("recovers with a single 2 s poll after the stream breaks", async () => {
    const stream = fakeStream();
    const result = send();
    await streaming(stream, 4);
    const before = reads();
    stream.push(new TypeError("network error"));
    await advance(8000);
    expect(reads() - before).toBe(4);

    getSession.mockResolvedValue({ session: {}, messages: [reply], actions: [] });
    await advance(2000);
    await expect(result).resolves.toMatchObject({ status: "recovered" });
  });

  it("reads once more when a tool call ends, for the cards it moved", async () => {
    const stream = fakeStream();
    void send();
    await streaming(stream, 4);
    const before = reads();
    stream.push({ kind: "token", token: "moving it" });
    stream.push({ kind: "reasoning_end" });
    await advance(2000);
    expect(reads() - before).toBe(0);
    stream.push({ kind: "token", token: "moved" });
    await advance(2000);
    expect(reads() - before).toBe(1);
  });

  it.each([
    ["the reply", [{ kind: "token", token: "done" }, { kind: "finished" }, null]],
    ["an error frame", [{ kind: "error", message: "boom", type: "agent_error" }]],
  ] as const)("stops polling after %s", async (_name, events) => {
    const stream = fakeStream();
    void send();
    await streaming(stream, 4);
    for (const event of events) stream.push(event as ChatStreamEvent | null);
    await advance(0);
    const before = reads();
    await advance(30_000);
    expect(reads()).toBe(before);
  });

  it("hands every read to the caller, and none after the caller left", async () => {
    const stream = fakeStream();
    const onSnapshot = vi.fn();
    const abort = new AbortController();
    void send({ onSnapshot, signal: abort.signal });
    await streaming(stream, 2);
    expect(onSnapshot).toHaveBeenCalledExactlyOnceWith({ messages: [], actions: [], runs: [run] });

    abort.abort();
    await advance(30_000);
    expect(onSnapshot).toHaveBeenCalledTimes(1);
    expect(reads()).toBe(1);
  });
});
