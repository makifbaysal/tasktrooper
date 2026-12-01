import "@testing-library/jest-dom/vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ProjectScan, ReadinessStep, ScanStatus } from "@/api";

const { getLatestRepositoryScan, getRepositoryModel, getRepositoryReadiness, runReadinessStep, runReadinessAll } = vi.hoisted(
  () => ({
    getLatestRepositoryScan: vi.fn(),
    getRepositoryModel: vi.fn(),
    getRepositoryReadiness: vi.fn(),
    runReadinessStep: vi.fn(),
    runReadinessAll: vi.fn(),
  }),
);

vi.mock("@/api", async () => {
  const actual = await vi.importActual<typeof import("@/api")>("@/api");
  return {
    ...actual,
    api: { ...actual.api, getLatestRepositoryScan, getRepositoryModel, getRepositoryReadiness, runReadinessStep, runReadinessAll },
  };
});

import { SetupStep } from "@/components/projects/add/SetupStep";
import type { PendingRepo } from "@/components/projects/add/flow-types";
import { I18nProvider } from "@/hooks/useI18n";

function makeRepo(overrides: Partial<PendingRepo> = {}): PendingRepo {
  return {
    localId: "l1",
    label: "platform",
    recipe: { method: "github", owner: "acme", name: "platform" },
    status: "ready",
    repositoryId: "repo-1",
    ...overrides,
  };
}

function makeScan(status: ScanStatus): { scan: ProjectScan } {
  return {
    scan: {
      id: "scan-1",
      repository_id: "repo-1",
      trigger: "import",
      status,
      events: [],
      review_count: 0,
      started_at: "2026-01-01T00:00:00Z",
      finished_at: status === "succeeded" || status === "failed" ? "2026-01-01T00:00:05Z" : undefined,
    },
  };
}

function step(id: ReadinessStep["id"], action: ReadinessStep["action"], status: ReadinessStep["status"]): ReadinessStep {
  return { id, action, status, depends_on: [] };
}

function renderStep(repos: PendingRepo[], extra: { noScanTimeoutMs?: number; scanCapMs?: number } = {}) {
  const onContinue = vi.fn();
  const onRetry = vi.fn();
  render(
    <I18nProvider>
      <SetupStep repos={repos} onRetry={onRetry} onContinue={onContinue} {...extra} />
    </I18nProvider>,
  );
  return { onContinue, onRetry };
}

const settle = () => new Promise((resolve) => setTimeout(resolve, 60));

describe("SetupStep", () => {
  beforeEach(() => {
    getLatestRepositoryScan.mockReset();
    runReadinessAll.mockReset();
    runReadinessStep.mockReset().mockResolvedValue({ step: "index", started: true });
    getRepositoryReadiness.mockReset().mockResolvedValue({
      repository_id: "repo-1",
      steps: [],
      done: 0,
      skipped: 0,
      total: 0,
      complete: false,
      dismissed: false,
      run_all: { tasks: 0, runs: 0, steps: [] },
    });
    getRepositoryModel.mockReset().mockResolvedValue({
      repository: { id: "repo-1", name: "platform", description: "", root_path: "/repos/platform", created_at: "", updated_at: "" },
      shape: "single",
      components: [],
      checks: [],
      links: [],
      incoming_links: [],
      resources: [],
      linked_components: [],
      environments: [],
      review: [],
    });
  });

  it("says there is nothing to do and offers no review button", () => {
    renderStep([makeRepo({ status: "importing", repositoryId: undefined })]);
    expect(screen.getByText("Setting up platform")).toBeInTheDocument();
    expect(screen.getByText(/Nothing to do here/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Continue to review/i })).not.toBeInTheDocument();
  });

  it("moves on by itself once the scan comes back succeeded", async () => {
    getLatestRepositoryScan.mockResolvedValue(makeScan("succeeded"));
    const { onContinue } = renderStep([makeRepo()]);

    await waitFor(() => expect(onContinue).toHaveBeenCalledWith({ l1: "succeeded" }));
    await settle();
    expect(onContinue).toHaveBeenCalledTimes(1);
  });

  it("stays while a repository is still importing", async () => {
    const { onContinue } = renderStep([makeRepo({ status: "importing", repositoryId: undefined })]);
    await settle();
    expect(onContinue).not.toHaveBeenCalled();
  });

  it("stays when every import failed, with Retry in reach", async () => {
    const { onContinue, onRetry } = renderStep([
      makeRepo({ status: "import_failed", repositoryId: undefined, error: "clone failed" }),
    ]);
    await settle();
    expect(onContinue).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", { name: "Continue without waiting" })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(onRetry).toHaveBeenCalledWith("l1");
  });

  it("moves on when one import failed and the other is analyzed", async () => {
    getLatestRepositoryScan.mockResolvedValue(makeScan("succeeded"));
    const { onContinue } = renderStep([
      makeRepo(),
      makeRepo({ localId: "l2", label: "infra", status: "import_failed", repositoryId: undefined, error: "clone failed" }),
    ]);
    await waitFor(() => expect(onContinue).toHaveBeenCalledWith({ l1: "succeeded", l2: "pending" }));
  });

  it("moves on after a failed scan without starting anything for it", async () => {
    getLatestRepositoryScan.mockResolvedValue(makeScan("failed"));
    const { onContinue } = renderStep([makeRepo()]);

    await waitFor(() => expect(onContinue).toHaveBeenCalledWith({ l1: "failed" }));
    expect(getRepositoryModel).not.toHaveBeenCalled();
    expect(getRepositoryReadiness).not.toHaveBeenCalled();
  });

  it("lets the person continue without waiting while a scan still runs", async () => {
    getLatestRepositoryScan.mockResolvedValue(makeScan("running"));
    const { onContinue } = renderStep([makeRepo()]);

    await waitFor(() => expect(getLatestRepositoryScan).toHaveBeenCalled());
    expect(onContinue).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Continue without waiting" }));
    expect(onContinue).toHaveBeenCalledWith({ l1: "pending" });
  });

  it("moves on when a scan never appears", async () => {
    getLatestRepositoryScan.mockResolvedValue({ scan: null });
    const { onContinue } = renderStep([makeRepo()], { noScanTimeoutMs: 30 });
    await waitFor(() => expect(onContinue).toHaveBeenCalledWith({ l1: "not_started" }));
  });

  it("moves on when a scan runs past the client cap", async () => {
    getLatestRepositoryScan.mockResolvedValue(makeScan("running"));
    const { onContinue } = renderStep([makeRepo()], { scanCapMs: 30 });
    await waitFor(() => expect(onContinue).toHaveBeenCalledWith({ l1: "slow" }));
  });

  it("starts the free steps of an analyzed repository once, and never a task step", async () => {
    getLatestRepositoryScan.mockResolvedValue(makeScan("succeeded"));
    getRepositoryReadiness.mockResolvedValue({
      repository_id: "repo-1",
      steps: [
        step("scan", "run", "done"),
        step("toolchain", "desktop", "unknown"),
        step("index", "run", "todo"),
        step("guide", "task", "todo"),
        step("tests", "task", "unknown"),
        step("ci", "task", "blocked"),
        step("delivery", "navigate", "todo"),
      ],
      done: 1,
      skipped: 0,
      total: 7,
      complete: false,
      dismissed: false,
      run_all: { tasks: 2, runs: 1, steps: ["index", "guide", "tests"] },
    });
    renderStep([makeRepo()]);

    await waitFor(() => expect(runReadinessStep).toHaveBeenCalledWith("repo-1", "index", true));
    await settle();
    expect(runReadinessStep).toHaveBeenCalledTimes(1);
    expect(getRepositoryReadiness).toHaveBeenCalledTimes(1);
    expect(runReadinessAll).not.toHaveBeenCalled();
  });

  it("does not start a step that is already running or done", async () => {
    getLatestRepositoryScan.mockResolvedValue(makeScan("succeeded"));
    getRepositoryReadiness.mockResolvedValue({
      repository_id: "repo-1",
      steps: [step("scan", "run", "unknown"), step("index", "run", "running")],
      done: 0,
      skipped: 0,
      total: 2,
      complete: false,
      dismissed: false,
      run_all: { tasks: 0, runs: 0, steps: [] },
    });
    renderStep([makeRepo()]);

    await waitFor(() => expect(getRepositoryReadiness).toHaveBeenCalled());
    await settle();
    expect(runReadinessStep).not.toHaveBeenCalled();
  });

  it("moves on even when the automatic setup cannot start", async () => {
    getLatestRepositoryScan.mockResolvedValue(makeScan("succeeded"));
    getRepositoryReadiness.mockRejectedValue(new Error("unavailable"));
    const { onContinue } = renderStep([makeRepo()]);
    await waitFor(() => expect(onContinue).toHaveBeenCalledWith({ l1: "succeeded" }));
  });
});
