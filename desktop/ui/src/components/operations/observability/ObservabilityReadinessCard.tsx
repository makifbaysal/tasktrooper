import { Telescope } from "lucide-react";
import type { DeployEnvironment } from "@/api";
import { EnableObservabilityButton } from "@/components/operations/observability/EnableObservabilityButton";
import { ConformanceSummary, hasConformance } from "@/components/operations/observability/ConformanceSummary";
import { ReadinessSummary } from "@/components/operations/observability/ReadinessSummary";
import { OPS_INSTRUMENTED_ROLES, type OpsEntity } from "@/components/operations/shell/useOpsEntities";
import { Card } from "@/components/ui/card";
import { useComponentConformance } from "@/hooks/useComponentConformance";
import { useI18n } from "@/hooks/useI18n";
import { useObservabilityReadiness } from "@/hooks/useObservabilityReadiness";

/** The entity Summary's compact readiness line: shown only while the
 * component has a gap or data the OpenTelemetry convention has something to
 * say about, with the way to close it. A read that fails (a server without AI
 * suggestions) shows nothing. */
export function ObservabilityReadinessCard({ entity, env }: { entity: OpsEntity; env: DeployEnvironment }) {
  const { t } = useI18n();
  const runs = OPS_INSTRUMENTED_ROLES.includes(entity.role);
  const readiness = useObservabilityReadiness(entity.id, env, runs);
  const data = readiness.data;
  const conformance = useComponentConformance(entity.id, env, runs, () => void readiness.reload()).data;
  if (!runs || !data) return null;
  const gaps = (data.suggestions ?? []).length > 0;
  const judged = hasConformance(conformance) ? conformance : null;
  if (!gaps && !judged) return null;
  const settled = judged?.conformant === true && !judged.outdated;
  return (
    <Card role="region" className="flex flex-wrap items-start gap-3 p-3" aria-labelledby={`readiness-${entity.id}`}>
      <Telescope className="mt-0.5 h-4 w-4 shrink-0 text-info" aria-hidden />
      <div className="min-w-0 flex-1 space-y-1.5">
        <h2 id={`readiness-${entity.id}`} className="text-body font-medium">
          {t(`operations.observability.card.${gaps ? "title" : "titleNoGaps"}`)}
        </h2>
        {gaps && <ReadinessSummary readiness={data} maxGaps={2} />}
        {judged && <ConformanceSummary conformance={judged} />}
      </div>
      {(gaps || !settled) && <EnableObservabilityButton entity={entity} env={env} variant="default" />}
    </Card>
  );
}
