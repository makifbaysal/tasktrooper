import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useLocalRunActivity } from "@/hooks/useLocalRunActivity";
import type { DesktopRunActivityPage, DesktopRunActivityStep, TaskTrooperDesktopHost } from "@/lib/desktop-bridge";

const runActivity = vi.fn<(req: { runId: string; afterSeq?: number }) => Promise<DesktopRunActivityPage>>();

function step(seq: number): DesktopRunActivityStep {
  return {
    seq,
    id: `s${seq}`,
    run_id: "r1",
    step_type: "assistant_message",
    payload: { content: `step ${seq}` },
    created_at: `2026-10-01T10:00:0${seq}Z`,
  };
}

function shell(mode: "local" | "account") {
  window.__tasktrooperDesktop = { mode, runner: { runActivity } } as unknown as TaskTrooperDesktopHost;
}

beforeEach(() => {
  vi.useFakeTimers();
  runActivity.mockReset();
  shell("account");
});

afterEach(() => {
  vi.useRealTimers();
  delete window.__tasktrooperDesktop;
});

describe("useLocalRunActivity", () => {
  it("gathers the steps a poll at a time, asking only for what came after", async () => {
    runActivity.mockResolvedValueOnce({ steps: [step(1), step(2)], last: 2, live: true, known: true });
    const { result } = renderHook(() => useLocalRunActivity("r1", true, true));
    expect(result.current.loading).toBe(true);
    await act(() => vi.advanceTimersByTimeAsync(0));
    expect(runActivity).toHaveBeenLastCalledWith({ runId: "r1", afterSeq: 0 });
    expect(result.current).toMatchObject({ known: true, isLive: true, loading: false });
    expect(result.current.steps.map((s) => s.id)).toEqual(["s1", "s2"]);

    runActivity.mockResolvedValueOnce({ steps: [step(3)], last: 3, live: true, known: true });
    await act(() => vi.advanceTimersByTimeAsync(1500));
    expect(runActivity).toHaveBeenLastCalledWith({ runId: "r1", afterSeq: 2 });
    expect(result.current.steps.map((s) => s.id)).toEqual(["s1", "s2", "s3"]);
  });

  it("keeps what it read when the settled run's file is gone, and stops asking", async () => {
    runActivity.mockResolvedValueOnce({ steps: [step(1)], last: 1, live: true, known: true });
    const { result, rerender } = renderHook(({ running }) => useLocalRunActivity("r1", true, running), {
      initialProps: { running: true },
    });
    await act(() => vi.advanceTimersByTimeAsync(0));
    runActivity.mockResolvedValue({ steps: [], last: 1, live: false, known: false });
    rerender({ running: false });
    await act(() => vi.advanceTimersByTimeAsync(1500));
    expect(result.current).toMatchObject({ known: true, isLive: false });
    expect(result.current.steps.map((s) => s.id)).toEqual(["s1"]);
    const asked = runActivity.mock.calls.length;
    await act(() => vi.advanceTimersByTimeAsync(6000));
    expect(runActivity).toHaveBeenCalledTimes(asked);
  });

  it("keeps asking about a running run this computer does not hold yet", async () => {
    runActivity.mockResolvedValue({ steps: [], last: 0, live: false, known: false });
    const { result } = renderHook(() => useLocalRunActivity("r1", true, true));
    await act(() => vi.advanceTimersByTimeAsync(0));
    expect(result.current).toMatchObject({ known: false, isLive: false, loading: false });
    await act(() => vi.advanceTimersByTimeAsync(3000));
    expect(runActivity.mock.calls.length).toBeGreaterThanOrEqual(3);
  });

  it("reads a run that ended once", async () => {
    runActivity.mockResolvedValue({ steps: [], last: 0, live: false, known: false });
    renderHook(() => useLocalRunActivity("r1", true, false));
    await act(() => vi.advanceTimersByTimeAsync(6000));
    expect(runActivity).toHaveBeenCalledTimes(1);
  });

  it("asks nothing in local mode, in a browser, when off, and of a shell that refuses", async () => {
    shell("local");
    const local = renderHook(() => useLocalRunActivity("r1", true, true));
    delete window.__tasktrooperDesktop;
    const browser = renderHook(() => useLocalRunActivity("r1", true, true));
    shell("account");
    const off = renderHook(() => useLocalRunActivity("r1", false, true));
    await act(() => vi.advanceTimersByTimeAsync(3000));
    expect(runActivity).not.toHaveBeenCalled();
    for (const hook of [local, browser, off]) expect(hook.result.current).toMatchObject({ known: false, loading: false, steps: [] });

    runActivity.mockRejectedValue(new Error("refused"));
    const refused = renderHook(() => useLocalRunActivity("r1", true, true));
    await act(() => vi.advanceTimersByTimeAsync(0));
    expect(refused.result.current).toMatchObject({ known: false, isLive: false, loading: false });
  });

  it("starts over for another run", async () => {
    runActivity.mockResolvedValue({ steps: [step(1)], last: 1, live: true, known: true });
    const { result, rerender } = renderHook(({ id }) => useLocalRunActivity(id, true, true), { initialProps: { id: "r1" } });
    await act(() => vi.advanceTimersByTimeAsync(0));
    runActivity.mockResolvedValue({ steps: [], last: 0, live: false, known: false });
    rerender({ id: "r2" });
    await act(() => vi.advanceTimersByTimeAsync(0));
    expect(runActivity).toHaveBeenLastCalledWith({ runId: "r2", afterSeq: 0 });
    expect(result.current).toMatchObject({ known: false, steps: [] });
  });
});
