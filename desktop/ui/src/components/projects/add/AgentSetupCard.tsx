import { Loader2 } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { api, ApiError, type ReadinessStepId, type RepositoryReadiness } from "@/api";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Notice } from "@/components/ui/notice";
import { useI18n } from "@/hooks/useI18n";
import { logEvent } from "@/lib/analytics";

interface AgentSetupCardProps {
  repositoryIds: string[];
}

function openTaskSteps(readiness: RepositoryReadiness): ReadinessStepId[] {
  return readiness.steps.filter((s) => s.action === "task" && readiness.run_all.steps.includes(s.id)).map((s) => s.id);
}

// The server refuses an approval for a task count other than its current
// plan's (409), so the count sent is always one read just before the call.
async function openSetupTasks(repositoryId: string, retry = true): Promise<number> {
  const plan = (await api.getRepositoryReadiness(repositoryId)).run_all;
  if (plan.tasks === 0) return 0;
  try {
    const res = await api.runReadinessAll(repositoryId, plan.tasks);
    return res.results.filter((r) => r.task).length;
  } catch (e) {
    if (retry && e instanceof ApiError && e.status === 409) return openSetupTasks(repositoryId, false);
    throw e;
  }
}

/**
 * The one optional decision after an import: let agents do the setup steps
 * that need one (docs, tests, CI). Those open board tasks and spend the
 * person's AI plan, so nothing starts without the click; without open task
 * steps the card is not there at all.
 */
export function AgentSetupCard({ repositoryIds }: AgentSetupCardProps) {
  const { t } = useI18n();
  const [plans, setPlans] = useState<RepositoryReadiness[]>([]);
  const [running, setRunning] = useState(false);
  const [opened, setOpened] = useState<number | null>(null);
  const [error, setError] = useState<string | null>(null);
  const idsKey = repositoryIds.join(",");

  const load = useCallback(async () => {
    const ids = idsKey ? idsKey.split(",") : [];
    const results = await Promise.allSettled(ids.map((id) => api.getRepositoryReadiness(id)));
    setPlans(results.flatMap((r) => (r.status === "fulfilled" ? [r.value] : [])));
  }, [idsKey]);

  useEffect(() => {
    void load();
  }, [load]);

  const withTasks = plans.filter((p) => p.run_all.tasks > 0);
  const stepIds = [...new Set(withTasks.flatMap(openTaskSteps))];

  const run = async () => {
    setRunning(true);
    setError(null);
    logEvent("readiness_action", { action: "run_all" });
    let count = 0;
    try {
      for (const plan of withTasks) count += await openSetupTasks(plan.repository_id);
      setOpened(count);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      if (count > 0) setOpened(count);
      await load();
    } finally {
      setRunning(false);
    }
  };

  if (opened !== null && !error) {
    return <Notice variant="info" role="status" title={t("addRepository.ready.agents.opened", { count: opened })} />;
  }
  if (stepIds.length === 0) return null;

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("addRepository.ready.agents.title")}</CardTitle>
        <CardDescription>{t("addRepository.ready.agents.cost")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <ul className="list-disc space-y-1 pl-5 text-body">
          {stepIds.map((id) => (
            <li key={id}>{t(`readiness.steps.${id}.title`)}</li>
          ))}
        </ul>
        {error && (
          <Notice variant="error" title={t("addRepository.ready.agents.failed")}>
            <p>{error}</p>
          </Notice>
        )}
        <Button onClick={() => void run()} disabled={running}>
          {running && <Loader2 className="h-4 w-4 animate-spin" aria-hidden />}
          {t("addRepository.ready.agents.button")}
        </Button>
      </CardContent>
    </Card>
  );
}
