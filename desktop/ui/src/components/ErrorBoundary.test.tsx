import { render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ErrorBoundary } from "@/components/ErrorBoundary";
import { pageReload, reloadForStaleChunk } from "@/lib/staleChunk";

const CHUNK = new Error("Failed to fetch dynamically imported module: https://app/assets/AgentChatPage-CAOfXJki.js");

function Broken({ error }: { error: Error }): never {
  throw error;
}

describe("ErrorBoundary", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    window.sessionStorage.clear();
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    vi.spyOn(pageReload, "now").mockImplementation(() => undefined);
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it("loads the new version instead of showing an error when a chunk is gone", () => {
    render(<ErrorBoundary><Broken error={CHUNK} /></ErrorBoundary>);
    vi.runAllTimers();
    expect(pageReload.now).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("shows any other error", () => {
    render(<ErrorBoundary><Broken error={new Error("boom")} /></ErrorBoundary>);
    vi.runAllTimers();
    expect(pageReload.now).not.toHaveBeenCalled();
    expect(screen.getByText("boom")).toBeInTheDocument();
  });

  it("gives up after a few loads, and starts over later", () => {
    expect([1, 2, 3, 4].map((at) => reloadForStaleChunk(CHUNK, at))).toEqual([true, true, true, false]);
    expect(reloadForStaleChunk(CHUNK, 10 * 60_000)).toBe(true);
  });
});
