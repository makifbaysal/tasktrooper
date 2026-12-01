import { FolderX } from "lucide-react";
import { useEffect, useState } from "react";
import { useParams, useSearchParams } from "react-router-dom";
import { toast } from "sonner";
import { api } from "@/api";
import { ChecksTab } from "@/components/projects/repository/ChecksTab";
import { ComponentsTab } from "@/components/projects/repository/ComponentsTab";
import { RepositoryDesignSystemTab } from "@/components/projects/designsystem/RepositoryDesignSystemTab";
import { DeployRuntimeTab } from "@/components/projects/repository/deploy/DeployRuntimeTab";
import { FindingsTab } from "@/components/projects/repository/findings/FindingsTab";
import { LinksTab } from "@/components/projects/repository/LinksTab";
import { OverviewTab } from "@/components/projects/repository/OverviewTab";
import { RepositoryMoreTabs, type MoreTabItem } from "@/components/projects/repository/RepositoryMoreTabs";
import { RepositoryHeader } from "@/components/projects/repository/RepositoryHeader";
import { SettingsTab } from "@/components/projects/repository/SettingsTab";
import { PageContent } from "@/components/layout/PageContent";
import { Badge } from "@/components/ui/badge";
import { EmptyState } from "@/components/ui/empty-state";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useI18n } from "@/hooks/useI18n";
import { useRepositoryModel } from "@/hooks/useRepositoryModel";
import { useScanProgress } from "@/hooks/useScanProgress";
import { hasHighOpen, openFindings } from "@/lib/findings";
import { reviewCount } from "@/lib/project-model";

const TABS = ["overview", "components", "checks", "links", "findings", "deploy", "design", "settings"] as const;
type RepositoryTab = (typeof TABS)[number];
const MORE_TABS = ["checks", "links", "findings", "design"] as const satisfies readonly RepositoryTab[];
type MoreTab = (typeof MORE_TABS)[number];

function tabFromParam(raw: string | null): RepositoryTab {
  return (TABS as readonly string[]).includes(raw ?? "") ? (raw as RepositoryTab) : "overview";
}

export function RepositoryPage() {
  const { t } = useI18n();
  const { repositoryId } = useParams();
  const [searchParams, setSearchParams] = useSearchParams();
  const { model, loading, error, reload } = useRepositoryModel(repositoryId);

  const [arrivedFromImport, setArrivedFromImport] = useState(() => searchParams.get("setup") === "1");
  useEffect(() => {
    if (!searchParams.has("setup")) return;
    setSearchParams(
      (prev) => {
        const params = new URLSearchParams(prev);
        params.delete("setup");
        return params;
      },
      { replace: true },
    );
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const tab = tabFromParam(searchParams.get("tab"));
  useEffect(() => {
    if (tab !== "overview") setArrivedFromImport(false);
  }, [tab]);
  const selectedComponentParam = searchParams.get("component");

  const setTab = (next: string) =>
    setSearchParams(
      (prev) => {
        const params = new URLSearchParams(prev);
        params.set("tab", next);
        return params;
      },
      { replace: true },
    );

  const setSelectedComponentId = (id: string | null) =>
    setSearchParams(
      (prev) => {
        const params = new URLSearchParams(prev);
        if (id) params.set("component", id);
        else params.delete("component");
        return params;
      },
      { replace: true },
    );

  const openComponentFindings = (componentId: string) => {
    setSearchParams(
      (prev) => {
        const params = new URLSearchParams(prev);
        params.set("tab", "findings");
        params.set("component", componentId);
        return params;
      },
      { replace: true },
    );
  };

  const openComponent = (componentId: string) => {
    setSearchParams(
      (prev) => {
        const params = new URLSearchParams(prev);
        params.set("tab", "components");
        params.set("component", componentId);
        return params;
      },
      { replace: true },
    );
  };

  const [scanTriggered, setScanTriggered] = useState(false);
  const scanEnabled = scanTriggered || model?.latest_scan?.status === "running";
  const { scan, finished: scanFinished, refresh: refreshScan } = useScanProgress(repositoryId, { enabled: scanEnabled });

  useEffect(() => {
    if (scanEnabled && scanFinished) {
      setScanTriggered(false);
      void reload();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [scanFinished]);

  const handleRescan = async () => {
    if (!repositoryId) return;
    try {
      await api.startRepositoryScan(repositoryId);
      setScanTriggered(true);
      await refreshScan();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : t("repositoryPage.header.scanStartFailed"));
    }
  };

  const queryProjectId = searchParams.get("project");
  const fallbackProjectId = model?.repository.project_ids?.[0];
  const projectId = queryProjectId ?? fallbackProjectId;
  const [projectName, setProjectName] = useState<string | undefined>(undefined);

  useEffect(() => {
    if (!projectId) {
      setProjectName(undefined);
      return;
    }
    let cancelled = false;
    api
      .getInitiativeProject(projectId)
      .then((project) => {
        if (!cancelled) setProjectName(project.name);
      })
      .catch(() => {
        if (!cancelled) setProjectName(undefined);
      });
    return () => {
      cancelled = true;
    };
  }, [projectId]);

  if (loading && !model) {
    return (
      <PageContent className="space-y-4">
        <Skeleton className="h-20 w-full" />
        <Skeleton className="h-10 w-full" />
        <Skeleton className="h-64 w-full" />
      </PageContent>
    );
  }

  if (!model) {
    return (
      <PageContent>
        <EmptyState icon={FolderX} title={error ?? t("repositoryPage.title")} />
      </PageContent>
    );
  }

  const review = reviewCount(model.review);
  const findings = model.findings ?? [];
  const openFindingCount = openFindings(findings).length;
  const findingsBadge =
    openFindingCount > 0 ? <Badge variant={hasHighOpen(findings) ? "destructive" : "secondary"}>{openFindingCount}</Badge> : undefined;
  const moreLabels: Record<MoreTab, string> = {
    checks: t("repositoryPage.tabs.checks"),
    links: t("repositoryPage.tabs.links"),
    findings: t("repositoryPage.tabs.findings"),
    design: t("repositoryPage.tabs.designSystem"),
  };
  const moreItems: MoreTabItem<MoreTab>[] = MORE_TABS.map((value) => ({
    value,
    label: moreLabels[value],
    badge: value === "findings" ? findingsBadge : undefined,
  }));
  const onMoreTab = (MORE_TABS as readonly string[]).includes(tab);

  return (
    <PageContent className="space-y-4">
      <RepositoryHeader
        repository={model.repository}
        model={model}
        projectId={projectId}
        projectName={projectName}
        scanning={scanEnabled}
        scan={scan}
        onRescan={handleRescan}
        onGitRestored={reload}
      />

      <Tabs value={tab} onValueChange={setTab}>
        <div className="flex flex-wrap items-end gap-1 border-b border-border">
          <TabsList className="border-b-0">
            {/* No tab is selected while a "More" tab is open, so the first one keeps the row reachable by keyboard. */}
            <TabsTrigger value="overview" {...(onMoreTab ? { tabIndex: 0 } : {})}>
              {t("repositoryPage.tabs.overview")}
              {review > 0 && (
                <Badge variant="warning" className="ml-1.5">
                  {review}
                </Badge>
              )}
            </TabsTrigger>
            <TabsTrigger value="components">{t("repositoryPage.tabs.components")}</TabsTrigger>
            <TabsTrigger value="deploy">{t("repositoryPage.tabs.deployRuntime")}</TabsTrigger>
            <TabsTrigger value="settings">{t("repositoryPage.tabs.settings")}</TabsTrigger>
          </TabsList>
          <RepositoryMoreTabs items={moreItems} active={tab} onSelect={setTab} badge={findingsBadge} />
        </div>

        <TabsContent value="overview">
          <OverviewTab
            model={model}
            onReload={reload}
            onOpenComponent={openComponent}
            onOpenTab={setTab}
            expandSetupOnArrival={arrivedFromImport}
          />
        </TabsContent>
        <TabsContent value="components">
          <ComponentsTab
            model={model}
            repositoryId={model.repository.id}
            selectedComponentId={selectedComponentParam}
            onSelectComponent={setSelectedComponentId}
            onReload={reload}
            onOpenFindings={openComponentFindings}
          />
        </TabsContent>
        <TabsContent value="checks" aria-label={moreLabels.checks}>
          <ChecksTab model={model} selectedComponentId={selectedComponentParam} onSelectComponent={setSelectedComponentId} onReload={reload} />
        </TabsContent>
        <TabsContent value="links" aria-label={moreLabels.links}>
          <LinksTab model={model} selectedComponentId={selectedComponentParam} onSelectComponent={setSelectedComponentId} onReload={reload} />
        </TabsContent>
        <TabsContent value="findings" aria-label={moreLabels.findings}>
          <FindingsTab
            model={model}
            repositoryId={model.repository.id}
            selectedComponentId={selectedComponentParam}
            onSelectComponent={setSelectedComponentId}
            onReload={reload}
          />
        </TabsContent>
        <TabsContent value="deploy">
          <DeployRuntimeTab
            model={model}
            repositoryId={model.repository.id}
            selectedComponentId={selectedComponentParam}
            onSelectComponent={setSelectedComponentId}
            onReload={reload}
          />
        </TabsContent>
        <TabsContent value="design" aria-label={moreLabels.design}>
          <RepositoryDesignSystemTab repositoryId={model.repository.id} />
        </TabsContent>
        <TabsContent value="settings">
          <SettingsTab model={model} repositoryId={model.repository.id} onReload={reload} />
        </TabsContent>
      </Tabs>
    </PageContent>
  );
}
