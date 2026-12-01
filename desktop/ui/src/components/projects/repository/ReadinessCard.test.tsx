import "@testing-library/jest-dom/vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ReadinessStep, RepositoryReadiness } from "@/api";
import { ReadinessCard } from "@/components/projects/repository/ReadinessCard";
import { I18nProvider } from "@/hooks/useI18n";

const { getRepositoryReadiness, runReadinessStep, runReadinessAll, setReadinessStepSkipped, setReadinessDismissed, toast } = vi.hoisted(() => ({
  getRepositoryReadiness: vi.fn(),
  runReadinessStep: vi.fn(),
  runReadinessAll: vi.fn(),
  setReadinessStepSkipped: vi.fn(),
  setReadinessDismissed: vi.fn(),
  toast: { success: vi.fn(), error: vi.fn() },
}));

vi.mock("sonner", () => ({ toast }));

vi.mock("@/api", async () => {
  const actual = await vi.importActual<typeof import("@/api")>("@/api");
  return {
    ...actual,
    api: {
      ...actual.api,
      getRepositoryReadiness,
      runReadinessStep,
      runReadinessAll,
      setReadinessStepSkipped,
      setReadinessDismissed,
    },
  };
});

function step(over: Partial<ReadinessStep> & Pick<ReadinessStep, "id">): ReadinessStep {
  return { status: "todo", action: "task", depends_on: ["scan"], ...over };
}

function checklist(steps: ReadinessStep[], over: Partial<RepositoryReadiness> = {}): RepositoryReadiness {
  const done = steps.filter((s) => s.status === "done").length;
  const skipped = steps.filter((s) => s.status === "skipped").length;
  const planned = steps.filter((s) => s.status === "todo" && (s.action === "task" || s.action === "run"));
  return {
    repository_id: "repo-1",
    steps,
    done,
    skipped,
    total: steps.length,
    complete: done + skipped === steps.length,
    dismissed: false,
    run_all: {
      tasks: planned.filter((s) => s.action === "task").length,
      runs: planned.filter((s) => s.action === "run").length,
      steps: planned.map((s) => s.id),
    },
    ...over,
  };
}

const fresh = checklist([
  step({ id: "scan", status: "done", action: "run", depends_on: [], facts: { components: 2 } }),
  step({ id: "index", action: "run", depends_on: [], reason: "not_indexed" }),
  step({ id: "guide", reason: "missing", facts: { missing: ["readme", "agent_guide"] } }),
  step({ id: "tests", reason: "gaps", facts: { count: 1, components: ["api"] } }),
  step({ id: "delivery", action: "navigate", reason: "gaps", facts: { components: ["api"] } }),
  step({ id: "observability", action: "navigate", status: "blocked", reason: "needs_delivery", depends_on: ["delivery"] }),
]);

function Where() {
  const loc = useLocation();
  return <div data-testid="where">{loc.pathname + loc.search}</div>;
}

function renderCard(props: { expandOnArrival?: boolean; onOpenTab?: (t: "deploy" | "findings" | "design") => void } = {}) {
  return render(
    <I18nProvider>
      <MemoryRouter initialEntries={["/repositories/repo-1"]}>
        <Routes>
          <Route
            path="/repositories/:id"
            element={<ReadinessCard repositoryId="repo-1" onOpenTab={props.onOpenTab ?? (() => {})} expandOnArrival={props.expandOnArrival} />}
          />
          <Route path="*" element={<Where />} />
        </Routes>
      </MemoryRouter>
    </I18nProvider>,
  );
}

describe("ReadinessCard", () => {
  beforeEach(() => {
    window.localStorage.clear();
    getRepositoryReadiness.mockReset().mockResolvedValue(fresh);
    runReadinessStep.mockReset().mockResolvedValue({ step: "guide", task: { id: "t1", key: "TT-5", title: "x", column: "todo" }, started: false });
    runReadinessAll.mockReset().mockResolvedValue({ results: [] });
    setReadinessStepSkipped.mockReset();
    setReadinessDismissed.mockReset();
    toast.success.mockReset();
    toast.error.mockReset();
  });

  it("is one calm line by default: progress, the bar and Run all, no steps", async () => {
    renderCard();

    expect(await screen.findByRole("heading", { name: "Setup: 1 of 6 done" })).toBeInTheDocument();
    expect(screen.getByRole("progressbar", { name: "Setup: 1 of 6 done" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Run all in order" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Show setup steps" })).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("listitem")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Hide setup" })).not.toBeInTheDocument();
  });

  it("opens on demand and remembers it for this repository", async () => {
    const { unmount } = renderCard();
    fireEvent.click(await screen.findByRole("button", { name: "Show setup steps" }));

    expect(screen.getAllByRole("listitem")).toHaveLength(6);
    expect(window.localStorage.getItem("tt.readiness.open.repo-1")).toBe("1");
    unmount();

    renderCard();
    expect(await screen.findAllByRole("listitem")).toHaveLength(6);
    fireEvent.click(screen.getByRole("button", { name: "Hide setup steps" }));
    expect(screen.queryByRole("listitem")).not.toBeInTheDocument();
    expect(window.localStorage.getItem("tt.readiness.open.repo-1")).toBeNull();
  });

  it("opens when the page was reached right after an import, and stays open afterwards", async () => {
    const { unmount } = renderCard({ expandOnArrival: true });
    expect(await screen.findAllByRole("listitem")).toHaveLength(6);
    unmount();

    renderCard();
    expect(await screen.findAllByRole("listitem")).toHaveLength(6);
  });

  it("groups the steps: settled ones as single lines, the ones that need the person with why and actions", async () => {
    getRepositoryReadiness.mockResolvedValue(
      checklist([
        ...fresh.steps,
        step({ id: "ci", status: "running", task: { id: "t9", key: "TT-9", title: "Add CI", column: "in_progress" } }),
        step({ id: "design", status: "skipped", action: "navigate" }),
      ]),
    );
    renderCard({ expandOnArrival: true });

    const settled = within(await screen.findByRole("list", { name: "Done or in progress" })).getAllByRole("listitem");
    expect(settled.map((li) => li.getAttribute("data-status"))).toEqual(["done", "running"]);
    expect(within(settled[0]).getByText("Scan the project")).toBeInTheDocument();
    expect(within(settled[0]).getByText(/2 components found\./)).toBeInTheDocument();
    expect(within(settled[0]).queryByText(/The scan finds the components/)).not.toBeInTheDocument();
    expect(within(settled[0]).queryByRole("button")).not.toBeInTheDocument();
    expect(within(settled[1]).getByRole("button", { name: "View TT-9" })).toBeInTheDocument();

    const needsYou = within(screen.getByRole("list", { name: "Needs you" })).getAllByRole("listitem");
    expect(needsYou.map((li) => li.getAttribute("data-status"))).toEqual(["todo", "todo", "todo", "todo", "blocked"]);
    expect(within(needsYou[1]).getByText("Add a README and an agent guide")).toBeInTheDocument();
    expect(within(needsYou[1]).getByText(/Agents start every task from these files/)).toBeInTheDocument();
    expect(within(needsYou[1]).getByText("Missing: README, agent guide.")).toBeInTheDocument();
    expect(within(needsYou[1]).getByRole("button", { name: "Do it" })).toBeInTheDocument();
    expect(within(needsYou[1]).getByRole("button", { name: "Skip" })).toBeInTheDocument();
    expect(within(needsYou[2]).getByText("No test command for: api.")).toBeInTheDocument();
    expect(within(needsYou[4]).getByText("Waiting for: Choose how changes ship.")).toBeInTheDocument();
    expect(within(needsYou[4]).queryByRole("button", { name: "Open" })).not.toBeInTheDocument();

    const skipped = within(screen.getByRole("list", { name: "Skipped" })).getAllByRole("listitem");
    expect(skipped).toHaveLength(1);
    expect(within(skipped[0]).getByText("Set up the design system")).toBeInTheDocument();
    expect(within(skipped[0]).queryByText(/A design system keeps new screens/)).not.toBeInTheDocument();
    expect(within(skipped[0]).getByRole("button", { name: "Undo skip" })).toBeInTheDocument();
  });

  it("opens a task for one step on its own click and refreshes", async () => {
    renderCard({ expandOnArrival: true });
    const guide = (await screen.findByText("Add a README and an agent guide")).closest("li")!;

    fireEvent.click(within(guide).getByRole("button", { name: "Do it" }));

    await waitFor(() => expect(runReadinessStep).toHaveBeenCalledWith("repo-1", "guide", true));
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Task TT-5 opened on the board."));
    expect(getRepositoryReadiness.mock.calls.length).toBeGreaterThan(1);
  });

  it("shows the task a step opened and links to it", async () => {
    getRepositoryReadiness.mockResolvedValue(
      checklist([
        step({ id: "scan", status: "done", action: "run", depends_on: [] }),
        step({ id: "tests", status: "running", task: { id: "t9", key: "TT-9", title: "Add automated tests", column: "in_progress" } }),
      ]),
    );
    renderCard({ expandOnArrival: true });

    expect(await screen.findByText(/Task TT-9 is in progress\./)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "View TT-9" }));
    expect(await screen.findByTestId("where")).toHaveTextContent("/board?task=t9");
  });

  it("states the cost before Run all and sends the count it showed", async () => {
    renderCard({ expandOnArrival: true });
    await screen.findByText("Setup: 1 of 6 done");

    fireEvent.click(screen.getByRole("button", { name: "Run all in order" }));

    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/2 tasks will be opened on the board/)).toBeInTheDocument();
    expect(within(dialog).getByText(/1 will start right away/)).toBeInTheDocument();
    expect(runReadinessAll).not.toHaveBeenCalled();

    fireEvent.click(within(dialog).getByRole("button", { name: "Run all" }));
    await waitFor(() => expect(runReadinessAll).toHaveBeenCalledWith("repo-1", 2));
  });

  it("offers no Run all when nothing can be started for you", async () => {
    getRepositoryReadiness.mockResolvedValue(
      checklist([
        step({ id: "scan", status: "done", action: "run", depends_on: [] }),
        step({ id: "delivery", action: "navigate", reason: "gaps", facts: { components: ["api"] } }),
      ]),
    );
    renderCard({ expandOnArrival: true });
    await screen.findByText("Setup: 1 of 2 done");
    expect(screen.queryByRole("button", { name: "Run all in order" })).not.toBeInTheDocument();
  });

  it("sends a navigate step to the tab that asks for what it needs", async () => {
    const onOpenTab = vi.fn();
    renderCard({ expandOnArrival: true, onOpenTab });
    const delivery = (await screen.findByText("Choose how changes ship")).closest("li")!;

    fireEvent.click(within(delivery).getByRole("button", { name: "Open" }));

    expect(onOpenTab).toHaveBeenCalledWith("deploy");
    expect(runReadinessStep).not.toHaveBeenCalled();
  });

  it("skips a step and takes the server's recount", async () => {
    setReadinessStepSkipped.mockResolvedValue(
      checklist(fresh.steps.map((s) => (s.id === "guide" ? { ...s, status: "skipped" as const } : s))),
    );
    renderCard({ expandOnArrival: true });
    const guide = (await screen.findByText("Add a README and an agent guide")).closest("li")!;

    fireEvent.click(within(guide).getByRole("button", { name: "Skip" }));

    await waitFor(() => expect(setReadinessStepSkipped).toHaveBeenCalledWith("repo-1", "guide", true));
    expect(await screen.findByText(/1 skipped/)).toBeInTheDocument();
    const skipped = within(screen.getByRole("list", { name: "Skipped" })).getByRole("listitem");
    expect(within(skipped).getByText("Add a README and an agent guide")).toBeInTheDocument();
    expect(within(skipped).getByRole("button", { name: "Undo skip" })).toBeInTheDocument();
  });

  it("hides the card to a one-line row that brings it back with the steps open", async () => {
    setReadinessDismissed.mockImplementation(async (_id: string, dismissed: boolean) => ({ ...fresh, dismissed }));
    renderCard({ expandOnArrival: true });
    await screen.findByText("Setup: 1 of 6 done");

    fireEvent.click(screen.getByRole("button", { name: "Hide setup" }));

    expect(await screen.findByRole("button", { name: "Show setup" })).toBeInTheDocument();
    expect(screen.queryByRole("listitem")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Run all in order" })).not.toBeInTheDocument();
    expect(screen.getByText("Setup: 1 of 6 done")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Show setup" }));
    expect(await screen.findAllByRole("listitem")).toHaveLength(6);
  });

  it("reads as a success line when everything is done, and still lets the person hide it", async () => {
    getRepositoryReadiness.mockResolvedValue(
      checklist([step({ id: "scan", status: "done", action: "run", depends_on: [] }), step({ id: "guide", status: "skipped" })]),
    );
    renderCard();

    expect(await screen.findByRole("heading", { name: /^Setup complete\s*· 1 skipped$/ })).toBeInTheDocument();
    expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Run all in order" })).not.toBeInTheDocument();
    expect(screen.queryByRole("listitem")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Show setup steps" }));
    expect(screen.queryByRole("list", { name: "Needs you" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Hide setup" })).toBeInTheDocument();
  });

  it("renders nothing when the repository has no checklist", async () => {
    getRepositoryReadiness.mockResolvedValue(checklist([]));
    const { container } = renderCard();
    await waitFor(() => expect(getRepositoryReadiness).toHaveBeenCalled());
    await waitFor(() => expect(container.querySelector('[data-testid="readiness-card"]')).toBeNull());
  });

  it("reports a refused step and reloads the checklist", async () => {
    runReadinessStep.mockRejectedValue(new Error("the checklist changed since it was shown"));
    renderCard({ expandOnArrival: true });
    const guide = (await screen.findByText("Add a README and an agent guide")).closest("li")!;

    fireEvent.click(within(guide).getByRole("button", { name: "Do it" }));

    await waitFor(() => expect(toast.error).toHaveBeenCalledWith("the checklist changed since it was shown"));
  });
});
