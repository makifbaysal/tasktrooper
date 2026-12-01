import "@testing-library/jest-dom/vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const {
  navigate,
  listInitiativeProjects,
  listRepositories,
  githubStatus,
  createNewRepository,
  createInitiativeProject,
  openRepository,
  getLatestRepositoryScan,
  getRepositoryModel,
  getRepositoryReadiness,
  runReadinessStep,
  runReadinessAll,
} = vi.hoisted(() => ({
  navigate: vi.fn(),
  listInitiativeProjects: vi.fn(),
  listRepositories: vi.fn(),
  githubStatus: vi.fn(),
  createNewRepository: vi.fn(),
  createInitiativeProject: vi.fn(),
  openRepository: vi.fn(),
  getLatestRepositoryScan: vi.fn(),
  getRepositoryModel: vi.fn(),
  getRepositoryReadiness: vi.fn(),
  runReadinessStep: vi.fn(),
  runReadinessAll: vi.fn(),
}));

vi.mock("react-router-dom", async () => {
  const actual = await vi.importActual<typeof import("react-router-dom")>("react-router-dom");
  return { ...actual, useNavigate: () => navigate };
});

vi.mock("@/api", async () => {
  const actual = await vi.importActual<typeof import("@/api")>("@/api");
  return {
    ...actual,
    api: {
      ...actual.api,
      listInitiativeProjects,
      listRepositories,
      githubStatus,
      createNewRepository,
      createInitiativeProject,
      openRepository,
      getLatestRepositoryScan,
      getRepositoryModel,
      getRepositoryReadiness,
      runReadinessStep,
      runReadinessAll,
    },
  };
});

import { I18nProvider } from "@/hooks/useI18n";
import { AddRepositoryPage } from "@/pages/AddRepositoryPage";

function renderPage(entry = "/projects/new?project=p1") {
  render(
    <I18nProvider>
      <MemoryRouter initialEntries={[entry]}>
        <AddRepositoryPage />
      </MemoryRouter>
    </I18nProvider>,
  );
}

describe("AddRepositoryPage — new repository", () => {
  beforeEach(() => {
    navigate.mockReset();
    listInitiativeProjects.mockReset().mockResolvedValue({ projects: [{ id: "p1", name: "Acme Shop" }] });
    listRepositories.mockReset().mockResolvedValue({ repositories: [] });
    githubStatus.mockReset().mockResolvedValue({ connected: false });
    getLatestRepositoryScan.mockReset();
    createNewRepository.mockReset().mockResolvedValue({
      repository: { id: "repo-new", name: "acme-web", description: "", root_path: "/code/acme-web", created_at: "", updated_at: "" },
      component_id: "comp-1",
      task: { id: "task-1", key: "TT-12", title: "Set up acme-web" },
    });
  });

  it("has no stepper", async () => {
    renderPage();
    await waitFor(() => expect(listInitiativeProjects).toHaveBeenCalled());
    expect(screen.queryByRole("navigation", { name: "Add repository steps" })).not.toBeInTheDocument();
    expect(screen.getAllByRole("radio")).toHaveLength(3);
  });

  it("goes straight to the created screen with the setup task", async () => {
    renderPage();
    await waitFor(() => expect(listInitiativeProjects).toHaveBeenCalled());

    fireEvent.click(screen.getByRole("radio", { name: /Create a new repository/ }));

    fireEvent.change(screen.getByLabelText("Repository name"), { target: { value: "acme-web" } });
    fireEvent.click(screen.getByRole("button", { name: "Create" }));

    expect(await screen.findByText("acme-web created in Acme Shop")).toBeInTheDocument();
    expect(createNewRepository).toHaveBeenCalledWith({
      name: "acme-web",
      role: "frontend",
      scaffold: true,
      docs: ["coding_standards", "test_standards", "architecture", "local_run"],
      project_ids: ["p1"],
    });
    expect(screen.getByText("Setup task added to the board: TT-12 — Set up acme-web")).toBeInTheDocument();
    expect(screen.queryByText(/^Setting up/)).not.toBeInTheDocument();
    expect(getLatestRepositoryScan).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "Open task" }));
    expect(navigate).toHaveBeenCalledWith("/board?task=task-1");
    fireEvent.click(screen.getByRole("button", { name: "Open repository" }));
    expect(navigate).toHaveBeenCalledWith("/repositories/repo-new?project=p1&setup=1");
  });

  it("says so when the server opened no setup task", async () => {
    createNewRepository.mockResolvedValueOnce({
      repository: { id: "repo-new", name: "acme-web", description: "", root_path: "/code/acme-web", created_at: "", updated_at: "" },
      component_id: "comp-1",
      task: null,
    });
    renderPage();
    await waitFor(() => expect(listInitiativeProjects).toHaveBeenCalled());

    fireEvent.click(screen.getByRole("radio", { name: /Create a new repository/ }));
    fireEvent.change(screen.getByLabelText("Repository name"), { target: { value: "acme-web" } });
    fireEvent.click(screen.getByRole("button", { name: "Create" }));

    expect(await screen.findByText("No setup task was opened")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Open task" })).not.toBeInTheDocument();
  });
});

describe("AddRepositoryPage — import", () => {
  beforeEach(() => {
    navigate.mockReset();
    localStorage.clear();
    listInitiativeProjects.mockReset().mockResolvedValue({ projects: [{ id: "p1", name: "Acme Shop" }] });
    listRepositories.mockReset().mockResolvedValue({ repositories: [] });
    githubStatus.mockReset().mockResolvedValue({ connected: false });
    createInitiativeProject.mockReset().mockResolvedValue({ id: "p-new", name: "storefront" });
    openRepository.mockReset().mockResolvedValue({ id: "repo-1" });
    runReadinessAll.mockReset();
    runReadinessStep.mockReset().mockResolvedValue({ step: "index", started: true });
    getLatestRepositoryScan.mockReset().mockResolvedValue({
      scan: {
        id: "scan-1",
        repository_id: "repo-1",
        trigger: "import",
        status: "succeeded",
        events: [],
        review_count: 0,
        started_at: "2026-01-01T00:00:00Z",
        finished_at: "2026-01-01T00:00:05Z",
      },
    });
    getRepositoryModel.mockReset().mockResolvedValue({
      repository: { id: "repo-1", name: "storefront", description: "", root_path: "/code/storefront", created_at: "", updated_at: "" },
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
    getRepositoryReadiness.mockReset().mockResolvedValue({
      repository_id: "repo-1",
      steps: [
        { id: "index", action: "run", status: "todo", depends_on: [] },
        { id: "guide", action: "task", status: "todo", depends_on: [] },
      ],
      done: 0,
      skipped: 0,
      total: 2,
      complete: false,
      dismissed: false,
      run_all: { tasks: 1, runs: 1, steps: ["index", "guide"] },
    });
  });

  it("takes one click from a folder to the ready screen, in a project named after it", async () => {
    renderPage("/projects/new");
    await waitFor(() => expect(listInitiativeProjects).toHaveBeenCalled());

    fireEvent.click(screen.getByRole("radio", { name: /Choose a folder/ }));
    fireEvent.change(screen.getByLabelText("Folder"), { target: { value: "/code/storefront" } });
    fireEvent.click(await screen.findByRole("button", { name: "Add" }));

    expect(await screen.findByText("storefront added to storefront")).toBeInTheDocument();
    expect(createInitiativeProject).toHaveBeenCalledWith({ name: "storefront" });
    expect(openRepository).toHaveBeenCalledWith("/code/storefront", undefined, ["p-new"]);
    expect(runReadinessStep).toHaveBeenCalledTimes(1);
    expect(runReadinessStep).toHaveBeenCalledWith("repo-1", "index", true);
    expect(runReadinessAll).not.toHaveBeenCalled();
    expect(await screen.findByText("Let agents finish the setup")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Open repository" }));
    expect(navigate).toHaveBeenCalledWith("/repositories/repo-1?project=p-new&setup=1");
  });
});
