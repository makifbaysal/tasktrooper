import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

const getReviewHistory = vi.hoisted(() => vi.fn());
vi.mock("@/api", () => ({ api: { getReviewHistory } }));

import { useReviewHistory } from "@/hooks/useReviewHistory";

let visibility: DocumentVisibilityState = "visible";

function setVisibility(next: DocumentVisibilityState) {
  visibility = next;
  act(() => {
    document.dispatchEvent(new Event("visibilitychange"));
  });
}

beforeEach(() => {
  vi.useFakeTimers();
  visibility = "visible";
  Object.defineProperty(document, "visibilityState", { configurable: true, get: () => visibility });
  getReviewHistory.mockReset().mockResolvedValue({});
});
afterEach(() => vi.useRealTimers());

it("reads on open, on a column change and slowly while open", async () => {
  const { rerender } = renderHook(({ column }) => useReviewHistory("r", "t", true, column), {
    initialProps: { column: "code_review" },
  });
  expect(getReviewHistory).toHaveBeenCalledTimes(1);
  await act(() => vi.advanceTimersByTimeAsync(20_000));
  expect(getReviewHistory).toHaveBeenCalledTimes(2);
  rerender({ column: "done" });
  expect(getReviewHistory).toHaveBeenCalledTimes(3);
});

it("reads nothing from a hidden window", async () => {
  renderHook(() => useReviewHistory("r", "t", true, "todo"));
  getReviewHistory.mockClear();
  setVisibility("hidden");
  await act(() => vi.advanceTimersByTimeAsync(120_000));
  expect(getReviewHistory).not.toHaveBeenCalled();
  setVisibility("visible");
  expect(getReviewHistory).toHaveBeenCalledTimes(1);
});

it("reads nothing while closed", async () => {
  renderHook(() => useReviewHistory("r", "t", false, "todo"));
  await act(() => vi.advanceTimersByTimeAsync(60_000));
  expect(getReviewHistory).not.toHaveBeenCalled();
});
