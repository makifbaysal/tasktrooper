import "@testing-library/jest-dom/vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ComponentProps } from "react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, type Mock, vi } from "vitest";

const { listInitiativeProjects, listRepositories, githubStatus, githubOwners, githubOwnerRepos } = vi.hoisted(() => ({
  listInitiativeProjects: vi.fn(),
  listRepositories: vi.fn(),
  githubStatus: vi.fn(),
  githubOwners: vi.fn(),
  githubOwnerRepos: vi.fn(),
}));

vi.mock("@/api", async () => {
  const actual = await vi.importActual<typeof import("@/api")>("@/api");
  return {
    ...actual,
    api: {
      ...actual.api,
      listInitiativeProjects,
      listRepositories,
      githubStatus,
      githubOwners,
      githubOwnerRepos,
    },
  };
});

import { repoNameError, sanitizeRepoName } from "@/components/projects/add/NewRepositoryForm";
import { ChooseStep, githubFullName } from "@/components/projects/add/ChooseStep";
import { deriveProjectChoice, folderBasename } from "@/components/projects/add/projectChoice";
import { I18nProvider } from "@/hooks/useI18n";

const FOLDER_PLACEHOLDER = "/path/to/project";

type OnImport = ComponentProps<typeof ChooseStep>["onImport"];
type OnCreate = ComponentProps<typeof ChooseStep>["onCreate"];

function renderStep(props: { onCreate?: Mock<OnCreate>; initialProjectId?: string } = {}) {
  const onImport = vi.fn<OnImport>().mockResolvedValue(undefined);
  const onCreate = props.onCreate ?? vi.fn<OnCreate>().mockResolvedValue(undefined);
  render(
    <I18nProvider>
      <MemoryRouter>
        <ChooseStep initialProjectId={props.initialProjectId} onImport={onImport} onCreate={onCreate} />
      </MemoryRouter>
    </I18nProvider>,
  );
  return { onImport, onCreate };
}

function pickMode(name: RegExp) {
  fireEvent.click(screen.getByRole("radio", { name }));
}

function typeFolder(path: string) {
  fireEvent.change(screen.getByPlaceholderText(FOLDER_PLACEHOLDER), { target: { value: path } });
}

describe("ChooseStep mode picker", () => {
  beforeEach(() => {
    listInitiativeProjects.mockReset().mockResolvedValue({ projects: [{ id: "p1", name: "Acme Shop" }] });
    listRepositories.mockReset().mockResolvedValue({ repositories: [] });
    githubStatus.mockReset().mockResolvedValue({ connected: false });
    githubOwners.mockReset().mockResolvedValue({ owners: [] });
    githubOwnerRepos.mockReset().mockResolvedValue({ repos: [] });
  });

  it("leads with the three sources and asks nothing about the project", async () => {
    renderStep();
    await waitFor(() => expect(listInitiativeProjects).toHaveBeenCalled());

    expect(screen.getAllByRole("radio")).toHaveLength(3);
    expect(screen.queryByText("Which project?")).not.toBeInTheDocument();
    expect(screen.queryByRole("tab")).not.toBeInTheDocument();
    expect(screen.queryByText(/^Project:/)).not.toBeInTheDocument();
    expect(screen.queryByPlaceholderText(FOLDER_PLACEHOLDER)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^(Add|Create)$/ })).not.toBeInTheDocument();
  });

  it("shows only the picked mode's details", async () => {
    renderStep();
    await waitFor(() => expect(listInitiativeProjects).toHaveBeenCalled());

    pickMode(/Choose a folder/);
    expect(screen.getByRole("radio", { name: /Choose a folder/ })).toHaveAttribute("aria-checked", "true");
    expect(screen.getByPlaceholderText(FOLDER_PLACEHOLDER)).toBeInTheDocument();
    expect(screen.queryByLabelText("Repository name")).not.toBeInTheDocument();
    expect(screen.queryByText("GitHub isn't connected")).not.toBeInTheDocument();

    pickMode(/Choose from GitHub/);
    expect(await screen.findByText("GitHub isn't connected")).toBeInTheDocument();
    expect(screen.queryByPlaceholderText(FOLDER_PLACEHOLDER)).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Repository name")).not.toBeInTheDocument();

    pickMode(/Create a new repository/);
    expect(screen.getByLabelText("Repository name")).toBeInTheDocument();
    expect(screen.queryByPlaceholderText(FOLDER_PLACEHOLDER)).not.toBeInTheDocument();
    expect(screen.queryByText("GitHub isn't connected")).not.toBeInTheDocument();
  });

  it("labels the primary button by mode", async () => {
    renderStep();
    await waitFor(() => expect(listInitiativeProjects).toHaveBeenCalled());

    pickMode(/Choose a folder/);
    expect(screen.getByRole("button", { name: "Add" })).toBeDisabled();
    pickMode(/Create a new repository/);
    expect(screen.getByRole("button", { name: "Create" })).toBeInTheDocument();
  });
});

describe("ChooseStep project", () => {
  beforeEach(() => {
    listInitiativeProjects.mockReset().mockResolvedValue({ projects: [{ id: "p1", name: "Acme Shop" }] });
    listRepositories.mockReset().mockResolvedValue({ repositories: [] });
    githubStatus.mockReset().mockResolvedValue({ connected: false });
    githubOwners.mockReset().mockResolvedValue({ owners: [] });
    githubOwnerRepos.mockReset().mockResolvedValue({ repos: [] });
  });

  it("names a new project after the folder", async () => {
    const { onImport } = renderStep();
    await waitFor(() => expect(listInitiativeProjects).toHaveBeenCalled());
    pickMode(/Choose a folder/);
    typeFolder("/Users/me/code/Storefront/");

    expect(await screen.findByText("Storefront")).toBeInTheDocument();
    expect(screen.getByText("(new)")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Add" }));
    await waitFor(() =>
      expect(onImport).toHaveBeenCalledWith(
        { mode: "new", name: "Storefront" },
        { github: null, folderPath: "/Users/me/code/Storefront/" },
      ),
    );
  });

  it("uses the existing project of the same name instead of making a duplicate", async () => {
    const { onImport } = renderStep();
    await waitFor(() => expect(listInitiativeProjects).toHaveBeenCalled());
    pickMode(/Choose a folder/);
    typeFolder("/Users/me/code/acme shop");

    expect(await screen.findByText("Acme Shop")).toBeInTheDocument();
    expect(screen.queryByText("(new)")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Add" }));
    await waitFor(() => expect(onImport).toHaveBeenCalledTimes(1));
    expect(onImport.mock.calls[0][0]).toEqual({ mode: "existing", projectId: "p1", projectName: "Acme Shop" });
  });

  it("keeps the project the page was opened for", async () => {
    const { onImport } = renderStep({ initialProjectId: "p1" });
    await waitFor(() => expect(listInitiativeProjects).toHaveBeenCalled());
    pickMode(/Choose a folder/);
    typeFolder("/Users/me/code/storefront");

    expect(await screen.findByText("Acme Shop")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Add" }));
    await waitFor(() => expect(onImport).toHaveBeenCalledTimes(1));
    expect(onImport.mock.calls[0][0]).toEqual({ mode: "existing", projectId: "p1", projectName: "Acme Shop" });
  });

  it("lets a changed project win over what the source would derive later", async () => {
    const { onImport } = renderStep();
    await waitFor(() => expect(listInitiativeProjects).toHaveBeenCalled());
    pickMode(/Choose a folder/);
    typeFolder("/Users/me/code/storefront");

    fireEvent.click(await screen.findByRole("button", { name: "Change" }));
    const name = screen.getByLabelText("Project name");
    expect(name).toHaveValue("storefront");
    fireEvent.change(name, { target: { value: " My Product " } });

    typeFolder("/Users/me/code/acme shop");
    expect(screen.getByLabelText("Project name")).toHaveValue(" My Product ");

    fireEvent.click(screen.getByRole("button", { name: "Add" }));
    await waitFor(() => expect(onImport).toHaveBeenCalledTimes(1));
    expect(onImport.mock.calls[0][0]).toEqual({ mode: "new", name: "My Product" });
  });

  it("refuses an emptied project name", async () => {
    renderStep();
    await waitFor(() => expect(listInitiativeProjects).toHaveBeenCalled());
    pickMode(/Choose a folder/);
    typeFolder("/Users/me/code/storefront");

    fireEvent.click(await screen.findByRole("button", { name: "Change" }));
    fireEvent.change(screen.getByLabelText("Project name"), { target: { value: "  " } });
    expect(screen.getByRole("button", { name: "Add" })).toBeDisabled();
  });

  it("names the project after the first GitHub repository selected", async () => {
    githubStatus.mockResolvedValue({ connected: true });
    githubOwners.mockResolvedValue({ owners: [{ login: "acme", type: "org" }] });
    githubOwnerRepos.mockResolvedValue({
      repos: [
        { name: "infra", full_name: "acme/infra", clone_url: "https://example.com/acme/infra.git", private: false },
        { name: "platform", full_name: "acme/platform", clone_url: "https://example.com/acme/platform.git", private: false },
      ],
    });
    const { onImport } = renderStep();
    await waitFor(() => expect(listInitiativeProjects).toHaveBeenCalled());
    pickMode(/Choose from GitHub/);

    fireEvent.click(await screen.findByRole("checkbox", { name: /platform/ }));
    fireEvent.click(screen.getByRole("checkbox", { name: /infra/ }));

    fireEvent.click(screen.getByRole("button", { name: "Add (2)" }));
    await waitFor(() => expect(onImport).toHaveBeenCalledTimes(1));
    expect(onImport.mock.calls[0][0]).toEqual({ mode: "new", name: "platform" });
    expect(onImport.mock.calls[0][1].github?.repos.map((r) => r.name)).toEqual(["platform", "infra"]);
  });

  it("names the project after a new repository", async () => {
    const { onCreate } = renderStep();
    await waitFor(() => expect(listInitiativeProjects).toHaveBeenCalled());
    pickMode(/Create a new repository/);
    fireEvent.change(screen.getByLabelText("Repository name"), { target: { value: "Acme Web" } });

    fireEvent.click(screen.getByRole("button", { name: "Create" }));
    await waitFor(() => expect(onCreate).toHaveBeenCalledTimes(1));
    expect(onCreate.mock.calls[0][0]).toEqual({ mode: "new", name: "acme-web" });
  });
});

describe("deriveProjectChoice", () => {
  const projects = [{ id: "p1", name: "Acme Shop", description: "", created_at: "", updated_at: "" }];

  it("reads a folder's last segment on either kind of path", () => {
    expect(folderBasename(" /Users/me/code/acme/ ")).toBe("acme");
    expect(folderBasename("C:\\code\\Acme Shop\\")).toBe("Acme Shop");
    expect(folderBasename("")).toBe("");
  });

  it("prefers the preset, then an existing name, then a new project", () => {
    expect(deriveProjectChoice("anything", projects, "p1")).toEqual({ mode: "existing", projectId: "p1", projectName: "Acme Shop" });
    expect(deriveProjectChoice("ACME SHOP", projects)).toEqual({ mode: "existing", projectId: "p1", projectName: "Acme Shop" });
    expect(deriveProjectChoice(" Storefront ", projects)).toEqual({ mode: "new", name: "Storefront" });
    expect(deriveProjectChoice("  ", projects)).toBeNull();
  });
});

describe("ChooseStep new repository", () => {
  beforeEach(() => {
    listInitiativeProjects.mockReset().mockResolvedValue({ projects: [{ id: "p1", name: "Acme Shop" }] });
    listRepositories.mockReset().mockResolvedValue({ repositories: [] });
    githubStatus.mockReset().mockResolvedValue({ connected: true });
    githubOwners.mockReset().mockResolvedValue({ owners: [{ login: "acme", type: "org" }] });
    githubOwnerRepos.mockReset().mockResolvedValue({ repos: [] });
  });

  it("applies the server's naming rule and previews the name it will get", async () => {
    const { onCreate } = renderStep({ initialProjectId: "p1" });
    await waitFor(() => expect(listInitiativeProjects).toHaveBeenCalled());
    pickMode(/Create a new repository/);

    const create = screen.getByRole("button", { name: "Create" });
    expect(create).toBeDisabled();
    expect(screen.getByText(/Lower-case letters, digits/)).toBeInTheDocument();

    const name = screen.getByLabelText("Repository name");
    fireEvent.change(name, { target: { value: "çğü" } });
    expect(name).toHaveAttribute("aria-invalid", "true");
    expect(screen.getByText(/Needs at least one letter or digit/)).toBeInTheDocument();
    expect(create).toBeDisabled();

    fireEvent.change(name, { target: { value: "My Web App" } });
    expect(name).not.toHaveAttribute("aria-invalid");
    expect(screen.getByText("my-web-app")).toBeInTheDocument();
    expect(create).toBeEnabled();

    fireEvent.click(create);
    await waitFor(() => expect(onCreate).toHaveBeenCalledTimes(1));
    expect(onCreate.mock.calls[0][1].name).toBe("my-web-app");
  });

  it("submits exactly what the form says", async () => {
    const { onCreate, onImport } = renderStep({ initialProjectId: "p1" });
    await waitFor(() => expect(githubOwners).toHaveBeenCalled());
    await waitFor(() => expect(listInitiativeProjects).toHaveBeenCalled());
    pickMode(/Create a new repository/);

    fireEvent.change(screen.getByLabelText("Repository name"), { target: { value: " acme-web " } });
    fireEvent.change(screen.getByLabelText("What will this repository be?"), { target: { value: "The web shop" } });
    fireEvent.change(screen.getByLabelText("Stack"), { target: { value: "Next.js (TypeScript)" } });
    fireEvent.click(screen.getByRole("switch", { name: "Scaffold the project" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Architecture" }));

    fireEvent.click(screen.getByRole("button", { name: "Create" }));

    await waitFor(() => expect(onCreate).toHaveBeenCalledTimes(1));
    expect(onCreate).toHaveBeenCalledWith(
      { mode: "existing", projectId: "p1", projectName: "Acme Shop" },
      {
        name: "acme-web",
        owner: "acme",
        description: "The web shop",
        role: "frontend",
        stack: "Next.js (TypeScript)",
        notes: undefined,
        scaffold: false,
        docs: ["coding_standards", "test_standards", "local_run"],
      },
    );
    expect(onImport).not.toHaveBeenCalled();
  });

  it("shows a failed create inline and retries it", async () => {
    const onCreate = vi
      .fn<OnCreate>()
      .mockRejectedValueOnce(new Error("directory already exists"))
      .mockResolvedValueOnce(undefined);
    renderStep({ initialProjectId: "p1", onCreate });
    await waitFor(() => expect(listInitiativeProjects).toHaveBeenCalled());
    pickMode(/Create a new repository/);
    fireEvent.change(screen.getByLabelText("Repository name"), { target: { value: "acme-web" } });

    fireEvent.click(screen.getByRole("button", { name: "Create" }));
    expect(await screen.findByText("directory already exists")).toBeInTheDocument();
    expect(screen.getByText("Could not create the repository")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(onCreate).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.queryByText("directory already exists")).not.toBeInTheDocument());
  });

  it("offers a way out instead of Retry when the repository was created but its setup failed", async () => {
    const message =
      'repository "acme-web" was created, but the bootstrap task failed: board unavailable — finish its setup from the repository page';
    const onCreate = vi.fn<OnCreate>().mockRejectedValueOnce(new Error(message));
    renderStep({ initialProjectId: "p1", onCreate });
    await waitFor(() => expect(listInitiativeProjects).toHaveBeenCalled());
    pickMode(/Create a new repository/);
    fireEvent.change(screen.getByLabelText("Repository name"), { target: { value: "acme-web" } });

    fireEvent.click(screen.getByRole("button", { name: "Create" }));
    expect(await screen.findByText(message)).toBeInTheDocument();
    expect(screen.getByText("The repository was created, but its setup didn't finish")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Retry" })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open project" })).toHaveAttribute("href", "/projects/p1");
    expect(screen.getByRole("button", { name: "Create" })).toBeDisabled();

    fireEvent.change(screen.getByLabelText("Repository name"), { target: { value: "acme-web-2" } });
    expect(screen.getByRole("button", { name: "Create" })).toBeEnabled();
  });
});

describe("repository name rule (mirrors domain.NewRepoDirName)", () => {
  it("sanitizes the way the server does", () => {
    expect(sanitizeRepoName("My App")).toBe("my-app");
    expect(sanitizeRepoName("  api_v2.service  ")).toBe("api_v2.service");
    expect(sanitizeRepoName("../../etc/passwd")).toBe("etcpasswd");
    expect(sanitizeRepoName("-.leading and trailing._-")).toBe("leading-and-trailing");
    expect(sanitizeRepoName("CON")).toBe("con-repo");
    expect(sanitizeRepoName("Aux.txt")).toBe("aux-repo.txt");
    expect(sanitizeRepoName("prn.tar.gz")).toBe("prn-repo.tar.gz");
    expect(sanitizeRepoName("console")).toBe("console");
    expect(sanitizeRepoName("com10")).toBe("com10");
  });

  it("refuses what the server refuses", () => {
    expect(repoNameError("")).toBe("required");
    expect(repoNameError("   ")).toBe("required");
    expect(repoNameError("..")).toBe("no_letters");
    expect(repoNameError("çğü")).toBe("no_letters");
    expect(repoNameError("a".repeat(101))).toBe("too_long");
    expect(repoNameError("My App")).toBeNull();
  });
});

describe("githubFullName", () => {
  it("reads owner/name from https and ssh remotes and tells owners apart", () => {
    expect(githubFullName("https://github.com/makifbaysal/tasktrooper.git")).toBe("makifbaysal/tasktrooper");
    expect(githubFullName("git@github.com:Task-Trooper/tasktrooper")).toBe("task-trooper/tasktrooper");
    expect(githubFullName("https://gitlab.com/a/b.git")).toBe("");
    expect(githubFullName(undefined)).toBe("");
  });
});
