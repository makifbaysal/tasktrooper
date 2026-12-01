import { useCallback, useReducer, useRef } from "react";
import { api, type NewRepositoryResponse, type Repository } from "@/api";
import type {
  FlowStep,
  ImportRecipe,
  NewRepositoryInput,
  PendingRepo,
  ProjectChoice,
  ScanOutcome,
  SourceSelection,
} from "@/components/projects/add/flow-types";
import { folderBasename } from "@/components/projects/add/projectChoice";
import { logEvent } from "@/lib/analytics";

interface FlowState {
  step: FlowStep;
  projectId: string | null;
  projectName: string;
  repos: PendingRepo[];
  created: NewRepositoryResponse | null;
}

const initialState: FlowState = {
  step: "choose",
  projectId: null,
  projectName: "",
  repos: [],
  created: null,
};

type Action =
  | { type: "START_SETUP"; projectId: string; projectName: string; repos: PendingRepo[] }
  | { type: "SET_IMPORTING"; localId: string }
  | { type: "IMPORT_SUCCEEDED"; localId: string; repositoryId: string }
  | { type: "IMPORT_FAILED"; localId: string; error: string }
  | { type: "SHOW_READY"; outcomes: Record<string, ScanOutcome> }
  | { type: "CREATED"; projectId: string; projectName: string; result: NewRepositoryResponse };

function reducer(state: FlowState, action: Action): FlowState {
  switch (action.type) {
    case "START_SETUP":
      return { ...state, step: "setup", projectId: action.projectId, projectName: action.projectName, repos: action.repos };
    case "SET_IMPORTING":
      return {
        ...state,
        repos: state.repos.map((r) => (r.localId === action.localId ? { ...r, status: "importing", error: undefined } : r)),
      };
    case "IMPORT_SUCCEEDED":
      return {
        ...state,
        repos: state.repos.map((r) =>
          r.localId === action.localId ? { ...r, status: "ready", repositoryId: action.repositoryId, error: undefined } : r,
        ),
      };
    case "IMPORT_FAILED":
      return {
        ...state,
        repos: state.repos.map((r) => (r.localId === action.localId ? { ...r, status: "import_failed", error: action.error } : r)),
      };
    case "SHOW_READY":
      return {
        ...state,
        step: "ready",
        repos: state.repos.map((r) => ({ ...r, scanOutcome: action.outcomes[r.localId] ?? r.scanOutcome })),
      };
    case "CREATED":
      return {
        ...state,
        step: "created",
        projectId: action.projectId,
        projectName: action.projectName,
        created: action.result,
      };
    default:
      return state;
  }
}

function buildRepos(selection: SourceSelection): PendingRepo[] {
  const repos: PendingRepo[] = [];
  if (selection.github) {
    for (const repo of selection.github.repos) {
      repos.push({
        localId: crypto.randomUUID(),
        label: repo.name,
        recipe: { method: "github", owner: selection.github.owner, name: repo.name, cloneUrl: repo.cloneUrl },
        status: "importing",
      });
    }
  }
  const folderPath = selection.folderPath.trim();
  if (folderPath) {
    repos.push({
      localId: crypto.randomUUID(),
      label: folderBasename(folderPath) || folderPath,
      recipe: { method: "folder", rootPath: folderPath },
      status: "importing",
    });
  }
  return repos;
}

/** Every import call the flow can run, none of them passing a description —
 * the scan writes one after it runs, per the "never ask what the scan can
 * answer" rule. */
function runRecipe(recipe: ImportRecipe, projectId: string): Promise<Repository> {
  switch (recipe.method) {
    case "github":
      return api.importGitHubRepository({
        owner: recipe.owner,
        name: recipe.name,
        clone_url: recipe.cloneUrl,
        project_ids: [projectId],
      });
    case "folder":
      return api.openRepository(recipe.rootPath, undefined, [projectId]);
  }
}

/**
 * The add-repository flow's state: choose → setup → ready for an import,
 * choose → created for a repository made from scratch (nothing to scan yet).
 *
 * GitHub imports run one at a time (each is a synchronous clone on the
 * server — running several at once would just queue behind each other
 * anyway and makes the per-row order confusing); a folder open has no clone
 * to wait on, so it starts immediately and in parallel with the GitHub queue.
 */
export function useAddRepositoryFlow() {
  const [state, dispatch] = useReducer(reducer, initialState);
  const stateRef = useRef(state);
  stateRef.current = state;
  // A new-repository create that fails after its new project was made must
  // not make a second project with the same name on Retry.
  const createdProjectRef = useRef<{ name: string; id: string } | null>(null);

  const resolveProject = useCallback(async (choice: ProjectChoice) => {
    if (choice.mode === "existing") return { projectId: choice.projectId, projectName: choice.projectName };
    const reused = createdProjectRef.current;
    if (reused && reused.name === choice.name) return { projectId: reused.id, projectName: choice.name };
    const project = await api.createInitiativeProject({ name: choice.name });
    logEvent("project_create", {});
    createdProjectRef.current = { name: choice.name, id: project.id };
    return { projectId: project.id, projectName: choice.name };
  }, []);

  const runOne = useCallback((repo: PendingRepo, projectId: string) => {
    return runRecipe(repo.recipe, projectId)
      .then((created) => {
        logEvent("repo_add", { provider: repo.recipe.method });
        dispatch({ type: "IMPORT_SUCCEEDED", localId: repo.localId, repositoryId: created.id });
      })
      .catch((e) =>
        dispatch({ type: "IMPORT_FAILED", localId: repo.localId, error: e instanceof Error ? e.message : String(e) }),
      );
  }, []);

  /** Resolves once every repo is queued (project resolved, rows created) —
   * NOT once every import finishes; those keep running and report back via
   * dispatch, which is what the setup screen watches. Throws (and queues
   * nothing) if creating a brand-new project fails. */
  const startImport = useCallback(
    async (choice: ProjectChoice, selection: SourceSelection) => {
      const { projectId, projectName } = await resolveProject(choice);
      const repos = buildRepos(selection);
      dispatch({ type: "START_SETUP", projectId, projectName, repos });

      const githubRepos = repos.filter((r) => r.recipe.method === "github");
      const otherRepos = repos.filter((r) => r.recipe.method !== "github");

      void (async () => {
        for (const repo of githubRepos) await runOne(repo, projectId);
      })();
      for (const repo of otherRepos) void runOne(repo, projectId);
    },
    [resolveProject, runOne],
  );

  /** Throws on any failure so the caller can show it next to the form it came from. */
  const createNewRepository = useCallback(
    async (choice: ProjectChoice, input: NewRepositoryInput) => {
      const { projectId, projectName } = await resolveProject(choice);
      const result = await api.createNewRepository({ ...input, project_ids: [projectId] });
      logEvent("repo_add", { provider: "new" });
      dispatch({ type: "CREATED", projectId, projectName, result });
    },
    [resolveProject],
  );

  const retryImport = useCallback(
    (localId: string) => {
      const current = stateRef.current;
      const repo = current.repos.find((r) => r.localId === localId);
      if (!repo || !current.projectId) return;
      dispatch({ type: "SET_IMPORTING", localId });
      void runOne({ ...repo, status: "importing" }, current.projectId);
    },
    [runOne],
  );

  const showReady = useCallback((outcomes: Record<string, ScanOutcome>) => dispatch({ type: "SHOW_READY", outcomes }), []);

  return { state, startImport, createNewRepository, retryImport, showReady };
}
