import { useCallback, useEffect, useRef, useState } from "react";
import { startFreeSetupSteps } from "@/components/projects/add/autoSetup";
import { ScanRepoRow } from "@/components/projects/add/ScanRepoRow";
import type { PendingRepo, ScanOutcome } from "@/components/projects/add/flow-types";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/hooks/useI18n";

interface SetupStepProps {
  repos: PendingRepo[];
  onRetry: (localId: string) => void;
  onContinue: (outcomes: Record<string, ScanOutcome>) => void;
  noScanTimeoutMs?: number;
  scanCapMs?: number;
}

/**
 * One row per queued repository, each driving its own import + scan. The
 * screen leaves by itself once every row is settled — a failed scan, one that
 * never started or one past the client cap all count, since each can be
 * re-run from the repository page. It stays only when every import failed,
 * so Retry is still there. A scan that succeeded starts the free setup steps
 * right away.
 */
export function SetupStep({ repos, onRetry, onContinue, noScanTimeoutMs, scanCapMs }: SetupStepProps) {
  const { t } = useI18n();
  const [outcomes, setOutcomes] = useState<Record<string, ScanOutcome>>({});
  const autoStarted = useRef(new Set<string>());
  const left = useRef(false);

  const handleOutcomeChange = useCallback((localId: string, outcome: ScanOutcome) => {
    setOutcomes((prev) => (prev[localId] === outcome ? prev : { ...prev, [localId]: outcome }));
  }, []);

  useEffect(() => {
    for (const repo of repos) {
      if (!repo.repositoryId || outcomes[repo.localId] !== "succeeded") continue;
      if (autoStarted.current.has(repo.repositoryId)) continue;
      autoStarted.current.add(repo.repositoryId);
      void startFreeSetupSteps(repo.repositoryId);
    }
  }, [repos, outcomes]);

  const settled = (r: PendingRepo) => {
    if (r.status === "import_failed") return true;
    const outcome = outcomes[r.localId];
    return r.status === "ready" && outcome !== undefined && outcome !== "pending";
  };
  const allSettled = repos.length > 0 && repos.every(settled);
  const anyImported = repos.some((r) => r.status === "ready");
  const names = repos.map((r) => r.label).join(", ");

  const leave = useCallback(() => {
    if (left.current) return;
    left.current = true;
    onContinue(outcomes);
  }, [onContinue, outcomes]);

  useEffect(() => {
    if (allSettled && anyImported) leave();
  }, [allSettled, anyImported, leave]);

  return (
    <div className="space-y-4">
      <div>
        <h2 className="text-title font-semibold">{t("addRepository.setup.heading", { names })}</h2>
        <p className="text-caption text-muted-foreground">{t("addRepository.setup.subheading")}</p>
      </div>

      <div className="space-y-3">
        {repos.map((repo) => (
          <ScanRepoRow
            key={repo.localId}
            repo={repo}
            onRetry={onRetry}
            onOutcomeChange={handleOutcomeChange}
            noScanTimeoutMs={noScanTimeoutMs}
            scanCapMs={scanCapMs}
          />
        ))}
      </div>

      {!allSettled && repos.length > 0 && (
        <div className="flex justify-end">
          <Button variant="outline" onClick={leave}>
            {t("addRepository.setup.skipWaiting")}
          </Button>
        </div>
      )}
    </div>
  );
}
