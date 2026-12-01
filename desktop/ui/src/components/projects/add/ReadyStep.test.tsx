import "@testing-library/jest-dom/vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError, type Component, type ReadinessStep, type Repository, type RepositoryModel, type RepositoryReadiness } from "@/api";

const { navigate, getRepositoryModel, getRepositoryReadiness, runReadinessAll, runReadinessStep } = vi.hoisted(() => ({
  navigate: vi.fn(),
  getRepositoryModel: vi.fn(),
  getRepositoryReadiness: vi.fn(),
  runReadinessAll: vi.fn(),
  runReadinessStep: vi.fn(),
}));

vi.mock("react-router-dom", async () => {
  const actual = await vi.importActual<typeof import("react-router-dom")>("react-router-dom");
  return { ...actual, useNavigate: () => navigate };
});

vi.mock("@/api", async () => {
  const actual = await vi.importActual<typeof import("@/api")>("@/api");
  return {
    ...actual,
    api: { ...actual.api, getRepositoryModel, getRepositoryReadiness, runReadinessAll, runReadinessStep },
  };
});

import { ReadyStep } from "@/components/projects/add/ReadyStep";
import type { PendingRepo } from "@/components/projects/add/flow-types";
import { I18nProvider } from "@/hooks/useI18n";

function makeRepository(id: string, name: string): Repository {
  return {
    id,
    name,
    description: "",
    root_path: `/repos/${name}`,
    created_at: "2026-01-01T00:00:00Z",
    updated_at: "2026-01-01T00:00:00Z",
  };
}

function makeComponent(id: string, repositoryId: string): Component {
  return {
    id,
    repository_id: repositoryId,
    path: "services/worker",
    name: {},
    role: { detected: "worker", confidence: "medium" },
    stack: {},
    commands: [],
    docs: {},
    gates: {},
    status: "active",
    manually_added: false,
    needs_review: false,
    created_at: "2026-01-01T00:00:00Z",
    updated_at: "2026-01-01T00:00:00Z",
  };
}

function makeModel(repo: Repository, opts: { withReview: boolean }): RepositoryModel {
  const component = makeComponent("c1", repo.id);
  return {
    repository: repo,
    shape: "single",
    components: [component],
    checks: [],
    links: [],
    incoming_links: [],
    resources: [],
    linked_components: [],
    environments: [],
    review: opts.withReview
      ? [{ kind: "role", entity_id: component.id, repository_id: repo.id, component_id: component.id, confidence: "medium" }]
      : [],
  };
}

function makeRepo(repositoryId: string, label: string, overrides: Partial<PendingRepo> = {}): PendingRepo {
  return {
    localId: repositoryId,
    label,
    recipe: { method: "folder", rootPath: `/repos/${label}` },
    status: "ready",
    repositoryId,
    scanOutcome: "succeeded",
    ...overrides,
  };
}

function makeReadiness(repositoryId: string, tasks: ReadinessStep["id"][]): RepositoryReadiness {
  const steps: ReadinessStep[] = [
    { id: "scan", action: "run", status: "done", depends_on: [] },
    { id: "index", action: "run", status: "running", depends_on: [] },
    ...(["guide", "tests", "ci"] as const).map(
      (id): ReadinessStep => ({ id, action: "task", status: tasks.includes(id) ? "todo" : "done", depends_on: [] }),
    ),
    { id: "delivery", action: "navigate", status: "todo", depends_on: [] },
  ];
  return {
    repository_id: repositoryId,
    steps,
    done: 1,
    skipped: 0,
    total: steps.length,
    complete: false,
    dismissed: false,
    run_all: { tasks: tasks.length, runs: 0, steps: tasks },
  };
}

function renderReady(repos: PendingRepo[]) {
  render(
    <I18nProvider>
      <MemoryRouter>
        <ReadyStep repos={repos} projectId="p1" projectName="Acme" />
      </MemoryRouter>
    </I18nProvider>,
  );
}

const agentsButton = () => screen.findByRole("button", { name: "Finish setup with agents" });

describe("ReadyStep", () => {
  beforeEach(() => {
    navigate.mockReset();
    localStorage.clear();
    getRepositoryModel.mockReset();
    runReadinessStep.mockReset();
    runReadinessAll.mockReset();
    getRepositoryReadiness.mockReset().mockImplementation((id: string) => Promise.resolve(makeReadiness(id, [])));
  });

  it("says what was added and shows what was found without asking anything", async () => {
    getRepositoryModel.mockResolvedValue(makeModel(makeRepository("repo-1", "platform"), { withReview: false }));
    renderReady([makeRepo("repo-1", "platform")]);

    expect(screen.getByText("platform added to Acme")).toBeInTheDocument();
    expect(await screen.findByText("What TaskTrooper found")).toBeInTheDocument();
    expect(screen.getByText("services/worker")).toBeInTheDocument();
    expect(screen.getByText("0 checks (0 required)")).toBeInTheDocument();
    expect(screen.queryByText(/guesses you may want to check/)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Finish" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Open repository" })).toBeEnabled();
  });

  it("folds medium-confidence values under an optional accordion", async () => {
    getRepositoryModel.mockImplementation((id: string) =>
      Promise.resolve(
        id === "repo-1"
          ? makeModel(makeRepository("repo-1", "platform"), { withReview: true })
          : makeModel(makeRepository("repo-2", "docs"), { withReview: false }),
      ),
    );
    renderReady([makeRepo("repo-1", "platform"), makeRepo("repo-2", "docs")]);

    const triggers = await screen.findAllByRole("button", { name: "1 guesses you may want to check" });
    expect(triggers).toHaveLength(1);
    expect(triggers[0]).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByRole("button", { name: "Open repository" })).toBeEnabled();

    fireEvent.click(triggers[0]);
    expect(triggers[0]).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByText(/the detected value stays unless you change it/)).toBeInTheDocument();
  });

  it("gives un-analyzed repositories one line each and loads nothing for them", async () => {
    renderReady([
      makeRepo("repo-failed", "platform", { scanOutcome: "failed" }),
      makeRepo("repo-running", "docs", { scanOutcome: "pending" }),
      makeRepo("repo-silent", "infra", { scanOutcome: "not_started" }),
      makeRepo("", "broken", { localId: "l-broken", status: "import_failed", repositoryId: undefined }),
    ]);

    expect(getRepositoryModel).not.toHaveBeenCalled();
    expect(getRepositoryReadiness).not.toHaveBeenCalled();
    expect(screen.getAllByText("Not analyzed — you can rescan it from the repository page.")).toHaveLength(2);
    expect(screen.getByText(/Analysis is still running in the background/)).toBeInTheDocument();
    expect(screen.getByText("Import failed — not added.")).toBeInTheDocument();
    expect(screen.queryByText("Let agents finish the setup")).not.toBeInTheDocument();
  });

  it("shows a model that fails to load without blocking the way out", async () => {
    getRepositoryModel.mockRejectedValue(new Error("model unavailable"));
    renderReady([makeRepo("repo-unloadable", "platform")]);

    expect(await screen.findByText("model unavailable")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Open project" })).toBeEnabled();
  });

  it("opens the single repository with the setup card unfolded, or the project for several", async () => {
    getRepositoryModel.mockImplementation((id: string) => Promise.resolve(makeModel(makeRepository(id, id), { withReview: false })));
    renderReady([makeRepo("repo-1", "platform")]);
    fireEvent.click(screen.getByRole("button", { name: "Open repository" }));
    expect(navigate).toHaveBeenCalledWith("/repositories/repo-1?project=p1&setup=1");
    fireEvent.click(screen.getByRole("button", { name: "Open project" }));
    expect(navigate).toHaveBeenCalledWith("/projects/p1");
  });

  it("opens the project when several repositories were added", async () => {
    getRepositoryModel.mockImplementation((id: string) => Promise.resolve(makeModel(makeRepository(id, id), { withReview: false })));
    renderReady([makeRepo("repo-1", "platform"), makeRepo("repo-2", "docs")]);
    fireEvent.click(screen.getByRole("button", { name: "Open repository" }));
    expect(navigate).toHaveBeenCalledWith("/projects/p1");
  });
});

describe("ReadyStep — finish with agents", () => {
  beforeEach(() => {
    navigate.mockReset();
    localStorage.clear();
    runReadinessStep.mockReset();
    runReadinessAll.mockReset();
    getRepositoryReadiness.mockReset();
    getRepositoryModel
      .mockReset()
      .mockImplementation((id: string) => Promise.resolve(makeModel(makeRepository(id, id), { withReview: false })));
  });

  it("is not there when no task step is open", async () => {
    getRepositoryReadiness.mockImplementation((id: string) => Promise.resolve(makeReadiness(id, [])));
    renderReady([makeRepo("repo-1", "platform")]);

    await waitFor(() => expect(getRepositoryReadiness).toHaveBeenCalled());
    await screen.findByText("What TaskTrooper found");
    expect(screen.queryByText("Let agents finish the setup")).not.toBeInTheDocument();
  });

  it("names the open task steps and starts nothing until asked", async () => {
    getRepositoryReadiness.mockImplementation((id: string) => Promise.resolve(makeReadiness(id, ["guide", "tests"])));
    renderReady([makeRepo("repo-1", "platform")]);

    expect(await screen.findByText("Let agents finish the setup")).toBeInTheDocument();
    expect(screen.getByText("Add a README and an agent guide")).toBeInTheDocument();
    expect(screen.getByText("Make the tests runnable")).toBeInTheDocument();
    expect(screen.queryByText("Run the checks in CI")).not.toBeInTheDocument();
    expect(screen.queryByText("Index the code")).not.toBeInTheDocument();
    expect(screen.getByText(/use your AI plan's tokens/)).toBeInTheDocument();
    expect(runReadinessAll).not.toHaveBeenCalled();
    expect(runReadinessStep).not.toHaveBeenCalled();
  });

  it("approves exactly the plan's task count per repository and reports what was opened", async () => {
    getRepositoryReadiness.mockImplementation((id: string) =>
      Promise.resolve(makeReadiness(id, id === "repo-1" ? ["guide", "tests"] : id === "repo-2" ? ["ci"] : [])),
    );
    runReadinessAll.mockImplementation((id: string, count: number) =>
      Promise.resolve({
        results: Array.from({ length: count }, (_, i) => ({
          step: "guide",
          started: false,
          task: { id: `${id}-t${i}`, key: "TT-1", title: "t", column: "todo" },
        })),
      }),
    );
    renderReady([makeRepo("repo-1", "platform"), makeRepo("repo-2", "docs"), makeRepo("repo-3", "infra")]);

    fireEvent.click(await agentsButton());

    expect(await screen.findByText("3 tasks opened on the board")).toBeInTheDocument();
    expect(runReadinessAll).toHaveBeenCalledTimes(2);
    expect(runReadinessAll).toHaveBeenCalledWith("repo-1", 2);
    expect(runReadinessAll).toHaveBeenCalledWith("repo-2", 1);
    expect(screen.queryByRole("button", { name: "Finish setup with agents" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Open repository" })).toBeEnabled();
  });

  it("sends the count read right before the call, not the one first shown", async () => {
    getRepositoryReadiness
      .mockResolvedValueOnce(makeReadiness("repo-1", ["guide", "tests"]))
      .mockResolvedValue(makeReadiness("repo-1", ["guide", "tests", "ci"]));
    runReadinessAll.mockResolvedValue({ results: [] });
    renderReady([makeRepo("repo-1", "platform")]);

    fireEvent.click(await agentsButton());
    await waitFor(() => expect(runReadinessAll).toHaveBeenCalledWith("repo-1", 3));
  });

  it("re-reads the plan once when the server says it changed", async () => {
    getRepositoryReadiness
      .mockResolvedValueOnce(makeReadiness("repo-1", ["guide", "tests"]))
      .mockResolvedValueOnce(makeReadiness("repo-1", ["guide", "tests"]))
      .mockResolvedValue(makeReadiness("repo-1", ["tests"]));
    runReadinessAll
      .mockRejectedValueOnce(new ApiError("the checklist changed since it was shown", 409, "conflict"))
      .mockResolvedValueOnce({
        results: [{ step: "tests", started: false, task: { id: "t1", key: "TT-2", title: "t", column: "todo" } }],
      });
    renderReady([makeRepo("repo-1", "platform")]);

    fireEvent.click(await agentsButton());

    expect(await screen.findByText("1 tasks opened on the board")).toBeInTheDocument();
    expect(runReadinessAll).toHaveBeenNthCalledWith(1, "repo-1", 2);
    expect(runReadinessAll).toHaveBeenNthCalledWith(2, "repo-1", 1);
  });

  it("shows a failure in the card and keeps the way out open", async () => {
    getRepositoryReadiness.mockImplementation((id: string) => Promise.resolve(makeReadiness(id, ["guide"])));
    runReadinessAll.mockRejectedValue(new Error("board unavailable"));
    renderReady([makeRepo("repo-1", "platform")]);

    fireEvent.click(await agentsButton());

    expect(await screen.findByText("board unavailable")).toBeInTheDocument();
    expect(screen.getByText("Could not open the setup tasks")).toBeInTheDocument();
    expect(await agentsButton()).toBeEnabled();
    expect(screen.getByRole("button", { name: "Open repository" })).toBeEnabled();
  });
});
