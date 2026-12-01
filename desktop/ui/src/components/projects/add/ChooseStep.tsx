import { FolderOpen, Loader2 } from "lucide-react";
import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { toast } from "sonner";
import { api, type GitHubOwner, type GitHubRepoInfo, type InitiativeProject } from "@/api";
import { GitHubRepoPicker } from "@/components/projects/add/GitHubRepoPicker";
import {
  EMPTY_NEW_REPOSITORY,
  NewRepositoryForm,
  type NewRepositoryDraft,
  repoNameError,
  sanitizeRepoName,
  toNewRepositoryInput,
} from "@/components/projects/add/NewRepositoryForm";
import { ProjectChoiceLine } from "@/components/projects/add/ProjectChoiceLine";
import { SourceModePicker } from "@/components/projects/add/SourceModePicker";
import type { NewRepositoryInput, ProjectChoice, SourceMode, SourceSelection } from "@/components/projects/add/flow-types";
import { deriveProjectChoice, folderBasename } from "@/components/projects/add/projectChoice";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Notice } from "@/components/ui/notice";
import { useI18n } from "@/hooks/useI18n";
import { desktopRunner } from "@/lib/desktop-bridge";
import { exampleFolderPath, isWindowsPlatform } from "@/lib/platform";

// The server's 500 for a create that got past making the repository and then
// failed a later step: the name is taken now, so Retry would only collide.
const PARTIAL_CREATE = /^repository ".*?" was created, but /;

const FOLDER_INPUT_ID = "add-repository-folder";

// "owner/name", lower-cased, of a github.com remote (https or ssh); "" for any
// other remote. Same-named repositories of different owners are different.
export function githubFullName(remoteUrl: string | undefined): string {
  const m = /github\.com[:/]([^/\s]+)\/([^/\s]+?)(?:\.git)?\/?$/i.exec(remoteUrl ?? "");
  return m ? `${m[1]}/${m[2]}`.toLowerCase() : "";
}

function normalized(choice: ProjectChoice): ProjectChoice {
  return choice.mode === "new" ? { mode: "new", name: choice.name.trim() } : choice;
}

interface ChooseStepProps {
  initialProjectId?: string;
  onImport: (choice: ProjectChoice, selection: SourceSelection) => Promise<void>;
  onCreate: (choice: ProjectChoice, input: NewRepositoryInput) => Promise<void>;
}

/**
 * The one screen that asks anything: a folder, GitHub, or a new repository,
 * and only the picked one's details. The project is worked out from what is
 * being added (`deriveProjectChoice`) and shown as a line the person may
 * change; once they do, their choice is kept whatever the source becomes.
 */
export function ChooseStep({ initialProjectId, onImport, onCreate }: ChooseStepProps) {
  const { t } = useI18n();

  const [projects, setProjects] = useState<InitiativeProject[] | null>(null);
  const [manualChoice, setManualChoice] = useState<ProjectChoice | null>(null);

  const [sourceMode, setSourceMode] = useState<SourceMode | null>(null);

  const [githubConnected, setGithubConnected] = useState<boolean | null>(null);
  const [owners, setOwners] = useState<GitHubOwner[]>([]);
  const [ownersError, setOwnersError] = useState("");
  const [owner, setOwner] = useState("");
  const [ownerRepos, setOwnerRepos] = useState<GitHubRepoInfo[]>([]);
  const [ownerReposLoading, setOwnerReposLoading] = useState(false);
  const [selectedGithub, setSelectedGithub] = useState<Set<string>>(new Set());
  const [existingRepoNames, setExistingRepoNames] = useState<Set<string>>(new Set());

  const [folderPath, setFolderPath] = useState("");
  const [draft, setDraft] = useState<NewRepositoryDraft>(EMPTY_NEW_REPOSITORY);

  const [submitting, setSubmitting] = useState(false);
  const [createError, setCreateError] = useState<{ message: string; partial: boolean; name: string } | null>(null);

  const runner = desktopRunner();
  const canBrowse = typeof runner?.chooseDirectory === "function";

  useEffect(() => {
    api
      .listInitiativeProjects()
      .then((d) => setProjects(d.projects ?? []))
      .catch(() => setProjects([]));
  }, []);

  useEffect(() => {
    api
      .listRepositories()
      .then((d) => setExistingRepoNames(new Set((d.repositories ?? []).map((r) => githubFullName(r.remote_url)).filter((n) => n !== ""))))
      .catch(() => setExistingRepoNames(new Set()));
  }, []);

  useEffect(() => {
    api
      .githubStatus()
      .then((s) => setGithubConnected(s.connected))
      .catch(() => setGithubConnected(false));
  }, []);

  useEffect(() => {
    if (githubConnected !== true) return;
    api
      .githubOwners()
      .then((d) => {
        const list = d.owners ?? [];
        setOwners(list);
        setOwnersError("");
        if (list.length > 0) {
          setOwner((prev) => prev || list[0].login);
          setDraft((prev) => (prev.owner ? prev : { ...prev, owner: list[0].login }));
        }
      })
      .catch((e) => {
        setOwners([]);
        setOwnersError(e instanceof Error ? e.message : t("addRepository.source.githubOwnersFailed"));
      });
  }, [githubConnected, t]);

  useEffect(() => {
    if (!owner) return;
    setOwnerReposLoading(true);
    setSelectedGithub(new Set());
    api
      .githubOwnerRepos(owner)
      .then((d) => setOwnerRepos(d.repos ?? []))
      .catch(() => setOwnerRepos([]))
      .finally(() => setOwnerReposLoading(false));
  }, [owner]);

  const toggleGithub = (name: string) => {
    setSelectedGithub((prev) => {
      const next = new Set(prev);
      if (next.has(name)) next.delete(name);
      else next.add(name);
      return next;
    });
  };

  const sourceValid =
    sourceMode === "folder"
      ? folderPath.trim() !== ""
      : sourceMode === "github"
        ? selectedGithub.size > 0
        : sourceMode === "new"
          ? repoNameError(draft.name) === null
          : false;
  const sourceName =
    sourceMode === "folder"
      ? folderBasename(folderPath)
      : sourceMode === "github"
        ? ([...selectedGithub][0] ?? "")
        : sourceMode === "new"
          ? sanitizeRepoName(draft.name)
          : "";

  const derivedChoice = projects ? deriveProjectChoice(sourceName, projects, initialProjectId) : null;
  const projectChoice = manualChoice ?? derivedChoice;
  const projectValid =
    projectChoice !== null &&
    (projectChoice.mode === "existing" ? projectChoice.projectId !== "" : projectChoice.name.trim() !== "");
  const nameTaken = sourceMode === "new" && createError?.partial === true && createError.name === sanitizeRepoName(draft.name);
  const canSubmit = projectValid && sourceValid && !submitting && !nameTaken;

  const handleBrowse = async () => {
    if (!runner?.chooseDirectory) return;
    try {
      const chosen = await runner.chooseDirectory({
        title: t("addRepository.source.folderPathLabel"),
        defaultPath: folderPath.trim() || undefined,
      });
      if (chosen) setFolderPath(chosen);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : t("addRepository.source.newProjectFailed"));
    }
  };

  const handleImport = async (choice: ProjectChoice) => {
    const selection: SourceSelection =
      sourceMode === "github"
        ? {
            github: {
              owner,
              repos: [...selectedGithub].map((name) => ({
                name,
                cloneUrl: ownerRepos.find((r) => r.name === name)?.clone_url,
              })),
            },
            folderPath: "",
          }
        : { github: null, folderPath };
    try {
      await onImport(choice, selection);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : t("addRepository.source.newProjectFailed"));
    }
  };

  const handleCreate = async (choice: ProjectChoice) => {
    setCreateError(null);
    const input = toNewRepositoryInput(draft);
    try {
      await onCreate(choice, input);
    } catch (e) {
      const message = e instanceof Error ? e.message : String(e);
      setCreateError({ message, partial: PARTIAL_CREATE.test(message), name: input.name });
    }
  };

  const handleSubmit = async () => {
    if (!canSubmit || !projectChoice) return;
    const choice = normalized(projectChoice);
    setSubmitting(true);
    try {
      if (sourceMode === "new") await handleCreate(choice);
      else await handleImport(choice);
    } finally {
      setSubmitting(false);
    }
  };

  const submitLabel =
    sourceMode === "new"
      ? submitting
        ? t("addRepository.source.creating")
        : t("addRepository.source.createButton")
      : sourceMode === "github" && selectedGithub.size > 1
        ? t("addRepository.source.addCountButton", { count: selectedGithub.size })
        : t("addRepository.source.addButton");

  return (
    <div className="space-y-4">
      <SourceModePicker value={sourceMode} onChange={setSourceMode} disabled={submitting} />

      {sourceMode === "folder" && (
        <Card>
          <CardContent className="space-y-2 pt-6">
            <Label htmlFor={FOLDER_INPUT_ID}>{t("addRepository.source.folderPathLabel")}</Label>
            <div className="flex gap-2">
              <Input
                id={FOLDER_INPUT_ID}
                value={folderPath}
                onChange={(e) => setFolderPath(e.target.value)}
                placeholder={isWindowsPlatform() ? exampleFolderPath() : t("addRepository.source.folderPathPlaceholder")}
                className="flex-1"
              />
              {canBrowse && (
                <Button type="button" variant="outline" className="shrink-0" onClick={handleBrowse}>
                  <FolderOpen className="mr-1.5 h-4 w-4" aria-hidden />
                  {t("addRepository.source.folderBrowse")}
                </Button>
              )}
            </div>
            <p className="text-caption text-muted-foreground">{t("addRepository.source.folderHint")}</p>
          </CardContent>
        </Card>
      )}

      {sourceMode === "github" && (
        <Card>
          <CardContent className="pt-6">
            {githubConnected === false ? (
              <Notice variant="info" title={t("addRepository.source.githubNotConnectedTitle")}>
                <p>{t("addRepository.source.githubNotConnectedBody")}</p>
                <Link to="/settings/integrations" className="underline">
                  {t("addRepository.source.githubNotConnectedAction")}
                </Link>
              </Notice>
            ) : (
              <GitHubRepoPicker
                owners={owners}
                ownersError={ownersError}
                owner={owner}
                onOwnerChange={setOwner}
                repos={ownerRepos}
                loading={ownerReposLoading}
                selected={selectedGithub}
                onToggle={toggleGithub}
                existingNames={existingRepoNames}
              />
            )}
          </CardContent>
        </Card>
      )}

      {sourceMode === "new" && <NewRepositoryForm value={draft} onChange={setDraft} owners={owners} disabled={submitting} />}

      {sourceValid && projectChoice && projects && (
        <ProjectChoiceLine
          choice={projectChoice}
          projects={projects}
          suggestedName={sourceName}
          onChange={setManualChoice}
          disabled={submitting}
        />
      )}

      {sourceMode === "new" && createError && !createError.partial && (
        <Notice variant="error" title={t("addRepository.newRepo.createFailed")}>
          <p>{createError.message}</p>
          <Button size="sm" variant="outline" className="mt-2" disabled={!canSubmit} onClick={handleSubmit}>
            {t("addRepository.newRepo.retry")}
          </Button>
        </Notice>
      )}

      {sourceMode === "new" && createError?.partial && (
        <Notice variant="warning" title={t("addRepository.newRepo.partialTitle")}>
          <p>{createError.message}</p>
          <Button size="sm" variant="outline" className="mt-2" asChild>
            {projectChoice?.mode === "existing" && projectChoice.projectId ? (
              <Link to={`/projects/${projectChoice.projectId}`}>{t("addRepository.newRepo.openProject")}</Link>
            ) : (
              <Link to="/projects">{t("addRepository.newRepo.openProjects")}</Link>
            )}
          </Button>
        </Notice>
      )}

      {sourceMode && (
        <div className="flex justify-end">
          <Button size="lg" disabled={!canSubmit} onClick={handleSubmit}>
            {submitting && <Loader2 className="h-4 w-4 animate-spin" aria-hidden />}
            {submitLabel}
          </Button>
        </div>
      )}
    </div>
  );
}
