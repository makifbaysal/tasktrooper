import { Box } from "lucide-react";
import { useState } from "react";
import type { RepositoryModel } from "@/api";
import { RoleBadge } from "@/components/projects/model/RoleBadge";
import { ReviewList } from "@/components/projects/model/ReviewList";
import { ReadinessCard } from "@/components/projects/repository/ReadinessCard";
import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from "@/components/ui/accordion";
import { useI18n } from "@/hooks/useI18n";
import type { ReadinessDestination } from "@/lib/readiness";
import { componentLabel, factValue, requiredChecks, reviewCount, stackSummary } from "@/lib/project-model";

type ReadinessTab = Extract<ReadinessDestination, { kind: "tab" }>["tab"];

interface OverviewTabProps {
  model: RepositoryModel;
  onReload: () => void;
  onOpenComponent: (componentId: string) => void;
  onOpenTab: (tab: ReadinessTab) => void;
  /** The page was reached right after an import: the setup steps start open. */
  expandSetupOnArrival?: boolean;
}

const REVIEW = "review";

/** Conclusion first: the setup line, the scan's guesses to check (folded), then the components. */
export function OverviewTab({ model, onReload, onOpenComponent, onOpenTab, expandSetupOnArrival = false }: OverviewTabProps) {
  const { t } = useI18n();
  const [openSection, setOpenSection] = useState("");
  const activeComponents = model.components.filter((c) => c.status === "active");
  const activeChecks = model.checks.filter((c) => c.status === "active").length;
  const confirmedLinks = model.links.filter((l) => l.status === "confirmed").length;
  const reviewTotal = reviewCount(model.review);

  return (
    <div className="space-y-6">
      <ReadinessCard
        key={model.repository.id}
        repositoryId={model.repository.id}
        expandOnArrival={expandSetupOnArrival}
        onOpenTab={onOpenTab}
      />

      {reviewTotal > 0 && (
        <Accordion value={openSection} onValueChange={setOpenSection}>
          <AccordionItem value={REVIEW}>
            <AccordionTrigger>
              {t("repositoryPage.overview.reviewTitle", { count: reviewTotal })}
              <span className="block text-caption font-normal text-muted-foreground">{t("repositoryPage.overview.reviewHint")}</span>
            </AccordionTrigger>
            <AccordionContent>{openSection === REVIEW && <ReviewList model={model} onChanged={onReload} />}</AccordionContent>
          </AccordionItem>
        </Accordion>
      )}

      <div>
        <h2 className="font-semibold">{t("repositoryPage.overview.componentsTitle")}</h2>
        <p className="mb-3 text-caption text-muted-foreground">
          {t("repositoryPage.overview.summary", {
            checks: activeChecks,
            required: requiredChecks(model.checks),
            links: confirmedLinks,
          })}
        </p>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
          {activeComponents.map((component) => {
            const role = factValue(component.role);
            const stack = stackSummary(factValue(component.stack), 3);
            const checksCount = model.checks.filter((c) => c.component_id === component.id && c.status === "active").length;
            return (
              <button
                key={component.id}
                type="button"
                onClick={() => onOpenComponent(component.id)}
                className="flex flex-col items-start gap-2 rounded-xl border border-border bg-card p-4 text-left shadow-[var(--shadow-raised)] transition-colors hover:bg-muted/40"
              >
                <div className="flex w-full items-center justify-between gap-2">
                  {role ? <RoleBadge role={role} /> : <Box className="h-4 w-4 text-muted-foreground" aria-hidden />}
                </div>
                <span className="truncate font-mono text-caption">{componentLabel(component, model.repository.name)}</span>
                {stack && <span className="line-clamp-2 text-micro text-muted-foreground">{stack}</span>}
                <span className="text-micro text-muted-foreground">
                  {t("repositoryPage.overview.checksCount", { count: checksCount })}
                </span>
              </button>
            );
          })}
        </div>
      </div>
    </div>
  );
}
