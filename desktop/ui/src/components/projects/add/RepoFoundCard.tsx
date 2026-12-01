import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from "@/components/ui/accordion";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Notice } from "@/components/ui/notice";
import { Skeleton } from "@/components/ui/skeleton";
import { ReviewList } from "@/components/projects/model/ReviewList";
import { RepoShapeBadge } from "@/components/projects/model/RepoShapeBadge";
import { RoleBadge } from "@/components/projects/model/RoleBadge";
import { useI18n } from "@/hooks/useI18n";
import { useRepositoryModel } from "@/hooks/useRepositoryModel";
import { effectiveRole, factValue, requiredChecks, stackSummary } from "@/lib/project-model";

interface RepoFoundCardProps {
  repositoryId: string;
}

/** What the scan found in one repository, in plain sight: components, checks,
 * resources and links. Medium-confidence values are not questions here — the
 * detected value stands, and the folded list is for whoever wants to check. */
export function RepoFoundCard({ repositoryId }: RepoFoundCardProps) {
  const { t } = useI18n();
  const { model, error, reload } = useRepositoryModel(repositoryId);

  if (error && !model) {
    return (
      <Notice variant="error" title={t("addRepository.ready.loadFailed")}>
        <p>{error}</p>
        <Button variant="outline" size="sm" className="mt-2" onClick={reload}>
          {t("common.refresh")}
        </Button>
      </Notice>
    );
  }

  if (!model) {
    return (
      <Card>
        <CardContent className="space-y-2 py-6">
          <Skeleton className="h-5 w-1/3" />
          <Skeleton className="h-4 w-2/3" />
        </CardContent>
      </Card>
    );
  }

  const activeComponents = model.components.filter((c) => c.status === "active");
  const resourceCount = new Set(model.links.map((l) => l.to_resource_id).filter(Boolean)).size;
  const componentLinkCount = model.links.filter((l) => l.to_component_id).length;
  const totals = [
    t("addRepository.ready.checksValue", { total: model.checks.length, required: requiredChecks(model.checks) }),
    resourceCount > 0 ? t("addRepository.ready.resourcesCount", { count: resourceCount }) : "",
    componentLinkCount > 0 ? t("addRepository.ready.linksCount", { count: componentLinkCount }) : "",
  ].filter(Boolean);

  return (
    <Card>
      <CardHeader>
        <div className="flex items-center gap-2">
          <CardTitle>{model.repository.name}</CardTitle>
          <RepoShapeBadge shape={model.shape} />
        </div>
        <CardDescription>{t("addRepository.ready.foundTitle")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        {activeComponents.length > 0 && (
          <ul className="space-y-1">
            {activeComponents.map((c) => {
              const role = effectiveRole(c);
              return (
                <li key={c.id} className="flex flex-wrap items-center gap-2">
                  {role && <RoleBadge role={role} />}
                  <span className="truncate font-mono text-caption">{c.path === "." ? model.repository.name : c.path}</span>
                  <span className="truncate text-caption text-muted-foreground">{stackSummary(factValue(c.stack), 3)}</span>
                </li>
              );
            })}
          </ul>
        )}

        <p className="text-caption text-muted-foreground">{totals.join(" · ")}</p>

        {model.review.length > 0 && (
          <Accordion type="single" collapsible>
            <AccordionItem value="guesses">
              <AccordionTrigger>{t("addRepository.ready.guesses", { count: model.review.length })}</AccordionTrigger>
              <AccordionContent className="space-y-2">
                <p className="text-caption">{t("addRepository.ready.guessesHint")}</p>
                <ReviewList model={model} onChanged={reload} compact />
              </AccordionContent>
            </AccordionItem>
          </Accordion>
        )}
      </CardContent>
    </Card>
  );
}
