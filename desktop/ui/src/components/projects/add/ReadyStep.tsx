import { CheckCircle2 } from "lucide-react";
import { useNavigate } from "react-router-dom";
import { AgentSetupCard } from "@/components/projects/add/AgentSetupCard";
import { RepoFoundCard } from "@/components/projects/add/RepoFoundCard";
import type { PendingRepo } from "@/components/projects/add/flow-types";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { useI18n } from "@/hooks/useI18n";

interface ReadyStepProps {
  repos: PendingRepo[];
  projectId: string;
  projectName: string;
}

type Imported = PendingRepo & { repositoryId: string };

function notAnalyzedLineKey(repo: PendingRepo): string {
  if (repo.status === "import_failed") return "addRepository.ready.importFailedLine";
  if (repo.status === "importing") return "addRepository.ready.stillImportingLine";
  if (repo.scanOutcome === "failed" || repo.scanOutcome === "not_started") return "addRepository.ready.notAnalyzedLine";
  return "addRepository.ready.stillScanningLine";
}

/**
 * The end of an import: what landed, what was found in each analyzed
 * repository, one line for every repository that was not analyzed, and the
 * optional hand-off to agents. Nothing here has to be answered — both
 * buttons work from the first render. A single repository opens straight to
 * it; several open the project, since there is no one obvious one.
 */
export function ReadyStep({ repos, projectId, projectName }: ReadyStepProps) {
  const { t } = useI18n();
  const navigate = useNavigate();

  const imported = repos.filter((r): r is Imported => r.status === "ready" && Boolean(r.repositoryId));
  const analyzed = imported.filter((r) => r.scanOutcome === "succeeded");
  const analyzedIds = new Set(analyzed.map((r) => r.localId));
  const notAnalyzed = repos.filter((r) => !analyzedIds.has(r.localId));
  const names = imported.map((r) => r.label).join(", ");

  const openRepository = () => {
    if (imported.length === 1) navigate(`/repositories/${imported[0].repositoryId}?project=${projectId}&setup=1`);
    else navigate(`/projects/${projectId}`);
  };

  return (
    <div className="space-y-4">
      <div className="flex flex-col items-center gap-2 py-4 text-center">
        {imported.length > 0 && <CheckCircle2 className="h-10 w-10 text-success" aria-hidden />}
        <h2 className="text-title font-semibold">
          {imported.length > 0
            ? t("addRepository.done.added", { names, project: projectName })
            : t("addRepository.done.noneAdded", { project: projectName })}
        </h2>
      </div>

      {analyzed.map((r) => (
        <RepoFoundCard key={r.repositoryId} repositoryId={r.repositoryId} />
      ))}

      {notAnalyzed.length > 0 && (
        <Card>
          <CardContent className="py-3">
            <ul className="divide-y divide-border">
              {notAnalyzed.map((r) => (
                <li key={r.localId} className="flex flex-wrap items-baseline gap-x-2 py-2 text-body">
                  <span className="truncate font-medium">{r.label}</span>
                  <span className="text-caption text-muted-foreground">{t(notAnalyzedLineKey(r))}</span>
                </li>
              ))}
            </ul>
          </CardContent>
        </Card>
      )}

      {analyzed.length > 0 && <AgentSetupCard repositoryIds={analyzed.map((r) => r.repositoryId)} />}

      <div className="flex justify-center gap-2">
        <Button onClick={openRepository}>{t("addRepository.done.openRepository")}</Button>
        <Button variant="outline" onClick={() => navigate(`/projects/${projectId}`)}>
          {t("addRepository.done.openProject")}
        </Button>
      </div>
    </div>
  );
}
