import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Agent, BoardTask, TaskAgentRun } from "@/api";
import { TaskAgentRunsSection } from "@/components/board/TaskAgentRunsSection";
import { I18nProvider } from "@/hooks/useI18n";
import type { DesktopRunActivityPage, TaskTrooperDesktopHost } from "@/lib/desktop-bridge";
import { setRunsOnMemberComputers } from "@/lib/runLocation";

vi.mock("@/hooks/useRunActivity", () => ({
  useRunActivity: (runId: string | null, _enabled: boolean, status?: string | null) => ({
    steps: runId
      ? [{ id: `${runId}-1`, run_id: runId, step_type: "assistant_message", payload: { content: `said in ${runId}` }, created_at: "2026-01-01T10:00:00Z" }]
      : [],
    plan: null,
    isLive: status === "running",
    loading: false,
    error: null,
  }),
}));

const task = { id: "t1", blocked_at: null } as unknown as BoardTask;
const agents = [{ id: "a1", name: "Developer" }, { id: "a2", name: "Reviewer" }] as Agent[];

function run(over: Partial<TaskAgentRun>): TaskAgentRun {
  return {
    id: "x",
    task_id: "t1",
    agent_id: "a1",
    board_event_id: "e",
    status: "completed",
    summary: "",
    created_at: "2026-01-01T10:00:00Z",
    updated_at: "2026-01-01T10:05:00Z",
    ...over,
  };
}

function renderSection(runs: TaskAgentRun[], extra: Partial<React.ComponentProps<typeof TaskAgentRunsSection>> = {}) {
  return render(
    <I18nProvider>
      <TaskAgentRunsSection
        task={task}
        runs={runs}
        agents={agents}
        agentNameMap={{}}
        active
        runActionId={null}
        onStop={() => {}}
        onInterrupt={() => {}}
        onRerun={() => {}}
        {...extra}
      />
    </I18nProvider>,
  );
}

describe("TaskAgentRunsSection", () => {
  it("shows the live run, offers Stop, and lists the others", () => {
    const onStop = vi.fn();
    renderSection(
      [
        run({ id: "old", session_run_id: "sr-old", summary: "old summary", created_at: "2026-01-01T09:00:00Z", agent_id: "a2" }),
        run({ id: "live", session_run_id: "sr-live", status: "running", created_at: "2026-01-01T10:00:00Z" }),
      ],
      { onStop },
    );
    expect(screen.getByText("said in sr-live")).toBeInTheDocument();
    expect(screen.getByText("Other runs (1)")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Stop" }));
    expect(onStop).toHaveBeenCalledWith("live");
  });

  it("offers Interrupt on a live run only", () => {
    const onInterrupt = vi.fn();
    const { unmount } = renderSection(
      [run({ id: "live", session_run_id: "sr-live", status: "running" })],
      { onInterrupt },
    );
    fireEvent.click(screen.getByRole("button", { name: "Interrupt" }));
    expect(onInterrupt).toHaveBeenCalledWith("live");
    unmount();
    renderSection([run({ id: "done", session_run_id: "sr-done" })]);
    expect(screen.queryByRole("button", { name: "Interrupt" })).not.toBeInTheDocument();
  });

  it("switches to another run when its row is clicked and offers Re-run for a finished one", () => {
    const onRerun = vi.fn();
    renderSection(
      [
        run({ id: "new", session_run_id: "sr-new", created_at: "2026-01-01T10:00:00Z" }),
        run({ id: "old", session_run_id: "sr-old", summary: "older work", created_at: "2026-01-01T09:00:00Z", agent_id: "a2" }),
      ],
      { onRerun },
    );
    expect(screen.getByText("said in sr-new")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Reviewer/ }));
    expect(screen.getByText("said in sr-old")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Re-run" }));
    expect(onRerun).toHaveBeenCalledWith("old");
  });

  it("says a pending run with no session has not started", () => {
    renderSection([run({ id: "p", status: "pending" })]);
    expect(screen.getByText("Queued, not started yet")).toBeInTheDocument();
  });

  it("hides Re-run on a blocked task", () => {
    renderSection([run({ id: "d", session_run_id: "s" })], { task: { id: "t1", blocked_at: "2026-01-01T00:00:00Z" } as unknown as BoardTask });
    expect(screen.queryByRole("button", { name: "Re-run" })).toBeNull();
  });

  it("explains an empty list", () => {
    renderSection([]);
    expect(screen.getByText("No agent runs for this task yet.")).toBeInTheDocument();
  });
});

describe("TaskAgentRunsSection, a run carried out on a member's computer", () => {
  const LOCAL = "Live from this computer. Teammates see the result when the run ends.";
  const ELSEWHERE = "Running on another computer. Its steps show there; the result lands here when it ends.";

  function accountShell(page: Partial<DesktopRunActivityPage>) {
    const runActivity = vi.fn().mockResolvedValue({ steps: [], last: 0, live: false, known: false, ...page });
    window.__tasktrooperDesktop = { mode: "account", runner: { runActivity } } as unknown as TaskTrooperDesktopHost;
    return runActivity;
  }

  afterEach(() => {
    delete window.__tasktrooperDesktop;
    setRunsOnMemberComputers(null);
  });

  it("shows the steps this computer holds of its own running run", async () => {
    const runActivity = accountShell({
      known: true,
      live: true,
      last: 1,
      steps: [{ seq: 1, id: "s1", run_id: "mine", step_type: "assistant_message", payload: { content: "said on this computer" }, created_at: "2026-01-01T10:00:01Z" }],
    });
    renderSection([run({ id: "mine", status: "running" })]);
    expect(await screen.findByText("said on this computer")).toBeInTheDocument();
    expect(screen.getByText(LOCAL)).toBeInTheDocument();
    expect(screen.queryByText("Queued, not started yet")).not.toBeInTheDocument();
    expect(runActivity).toHaveBeenCalledWith({ runId: "mine", afterSeq: 0 });
    expect(screen.getByRole("button", { name: "Stop" })).toBeInTheDocument();
  });

  it("says a run this computer holds has not written a step yet", async () => {
    accountShell({ known: true, live: true });
    renderSection([run({ id: "mine", status: "running" })]);
    expect(await screen.findByText(LOCAL)).toBeInTheDocument();
    expect(screen.getAllByText("Starting…").length).toBeGreaterThan(0);
  });

  it("says a running run is on another computer when this one holds nothing of it", async () => {
    accountShell({ known: false });
    renderSection([run({ id: "theirs", status: "running" })]);
    expect(await screen.findByText(ELSEWHERE)).toBeInTheDocument();
    expect(screen.queryByText("Queued, not started yet")).not.toBeInTheDocument();
    expect(screen.queryByText(LOCAL)).not.toBeInTheDocument();
  });

  it("says so in a browser of an edition that runs on its members' computers, and for a run that ended", () => {
    setRunsOnMemberComputers(true);
    const { unmount } = renderSection([run({ id: "theirs", status: "running" })]);
    expect(screen.getByText(ELSEWHERE)).toBeInTheDocument();
    unmount();
    renderSection([run({ id: "theirs", status: "completed" })]);
    expect(screen.getByText("This run's steps were shown only on the computer that ran it.")).toBeInTheDocument();
  });

  it("keeps Queued for a run that has not started, and asks this computer nothing about it", () => {
    const runActivity = accountShell({ known: true, live: true });
    renderSection([run({ id: "p", status: "pending" })]);
    expect(screen.getByText("Queued, not started yet")).toBeInTheDocument();
    expect(runActivity).not.toHaveBeenCalled();
  });

  it("leaves the local edition as it was: a run about to start is queued, and the server's steps are the ones shown", () => {
    const { unmount } = renderSection([run({ id: "soon", status: "running" })]);
    expect(screen.getByText("Queued, not started yet")).toBeInTheDocument();
    unmount();
    const runActivity = accountShell({ known: true, live: true });
    renderSection([run({ id: "live", session_run_id: "sr-live", status: "running" })]);
    expect(screen.getByText("said in sr-live")).toBeInTheDocument();
    expect(runActivity).not.toHaveBeenCalled();
  });
});
