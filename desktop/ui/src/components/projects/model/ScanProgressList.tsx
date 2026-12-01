import { CheckCircle2, CircleDashed, Loader2, XCircle } from "lucide-react";
import { useEffect, useState } from "react";
import type { ProjectScan, ScanEvent, ScanStage } from "@/api";
import { useI18n } from "@/hooks/useI18n";
import { scanStagesInOrder } from "@/lib/project-model";
import { cn } from "@/lib/utils";

type StageState = "pending" | "running" | "done" | "failed";

/** On this machine the clone happens inside the GitHub import call, before any
 * scan exists, so only the caller knows how it went. In the cloud the import
 * returns at once and the scan clones; its own events then say how that went. */
export interface CloneProgress {
  state: "running" | "done" | "failed";
  error?: string;
}

function stageState(scan: ProjectScan | null | undefined, stage: ScanStage, event: ScanEvent | undefined): StageState {
  if (event?.done) return "done";
  if (scan?.status === "failed" && (event || scan.stage === stage)) return "failed";
  if (event) return "running";
  if (scan?.status === "running" && scan.stage === stage) return "running";
  return "pending";
}

interface ScanProgressListProps {
  scan: ProjectScan | null | undefined;
  clone?: CloneProgress;
  /** The scan is on its way but has no row yet. */
  waiting?: boolean;
  className?: string;
}

/** Counts up from the moment it is shown, so a long stage is seen to move. */
function Elapsed() {
  const [start] = useState(() => Date.now());
  const [now, setNow] = useState(start);
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);
  const seconds = Math.max(0, Math.floor((now - start) / 1000));
  return (
    <span className="tabular-nums">
      {Math.floor(seconds / 60)}:{String(seconds % 60).padStart(2, "0")}
    </span>
  );
}

/** The scan's fixed stage pipeline, each marked pending/running/done/failed;
 * the running one says what it is doing and for how long,
 * a done stage shows the event's own summary sentence, a failed one the error.
 * The clone row only appears when something cloned: a rescan never does. */
export function ScanProgressList({ scan, clone, waiting, className }: ScanProgressListProps) {
  const { t } = useI18n();
  const latestByStage = new Map<ScanStage, ScanEvent>();
  for (const event of scan?.events ?? []) {
    latestByStage.set(event.stage, event);
  }
  const stages = scanStagesInOrder().filter((stage) => stage !== "clone" || clone || latestByStage.has("clone"));

  const ownClone = (stage: ScanStage) => stage === "clone" && clone !== undefined && !latestByStage.has("clone");
  const states = stages.map((stage) =>
    ownClone(stage) && clone ? clone.state : stageState(scan, stage, latestByStage.get(stage)),
  );
  // Between two stages nothing is marked running; the next one is about to.
  const active = (waiting && !scan) || scan?.status === "queued" || scan?.status === "running" || clone?.state === "running";
  if (active && !states.includes("running") && !states.includes("failed")) {
    const next = states.indexOf("pending");
    if (next >= 0) states[next] = "running";
  }
  const done = states.filter((state) => state === "done").length;

  return (
    <div className={className}>
      {active && (
        <div
          role="progressbar"
          aria-label={t("projectModel.scanProgress")}
          aria-valuemin={0}
          aria-valuemax={stages.length}
          aria-valuenow={done}
          className="mb-1 h-1 overflow-hidden rounded-full bg-muted"
        >
          <div
            className="h-full animate-pulse rounded-full bg-primary transition-[width] duration-500"
            style={{ width: `${Math.max(4, (done / stages.length) * 100)}%` }}
          />
        </div>
      )}
      <ol className="flex flex-col divide-y divide-border">
        {stages.map((stage, index) => {
          const event = latestByStage.get(stage);
          const state = states[index];
          const error = ownClone(stage) ? clone?.error : scan?.error;
          return (
            <li key={stage} className="flex items-start gap-3 py-2">
              {state === "done" && <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-success" aria-hidden />}
              {state === "running" && (
                <Loader2 className="mt-0.5 h-4 w-4 shrink-0 animate-spin text-primary" aria-hidden />
              )}
              {state === "failed" && <XCircle className="mt-0.5 h-4 w-4 shrink-0 text-destructive" aria-hidden />}
              {state === "pending" && (
                <CircleDashed className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" aria-hidden />
              )}
              <div className="flex min-w-0 flex-col">
                <span
                  className={cn(
                    "text-body",
                    state === "pending" && "text-muted-foreground",
                    state === "failed" && "text-destructive",
                  )}
                >
                  {t(`projectModel.scanStages.${stage}`)}
                </span>
                {state === "running" && (
                  <span className="text-caption text-muted-foreground">
                    {t(`projectModel.scanDoing.${stage}`)} · <Elapsed />
                  </span>
                )}
                {state === "done" && event?.summary && (
                  <span className="text-caption text-muted-foreground">{event.summary}</span>
                )}
                {state === "failed" && error && (
                  <span className="break-words text-caption text-destructive/90">{error}</span>
                )}
              </div>
            </li>
          );
        })}
      </ol>
    </div>
  );
}
