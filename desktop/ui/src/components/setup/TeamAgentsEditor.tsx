import { useCallback, useEffect, useMemo, useState } from "react";
import { api, type Agent } from "@/api";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Notice } from "@/components/ui/notice";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { catalogSyncBusy } from "@/hooks/useCatalogSync";
import { useI18n } from "@/hooks/useI18n";
import {
  TEAM_TEMPLATES,
  agentUpdate,
  coreAgentIds,
  templateAgentIds,
  type TeamTemplateId,
} from "@/lib/teamTemplates";

const ROSTER_RETRY_MS = 2000;
const ROSTER_RETRIES = 60;

interface TeamAgentsEditorProps {
  /** First run starts from nothing and needs a template pick; editing starts from the current enabled set. */
  startFrom: "template" | "current";
  confirmLabel: string;
  /** "dialog" scrolls the body inside its parent's height and pins the save button below it. */
  layout?: "page" | "dialog";
  onSaved: () => void;
}

/**
 * Template presets plus one switch per catalog agent. Saving writes `enabled`
 * only for the agents whose flag changed, through the agents API; the core
 * agents are pinned on.
 */
export function TeamAgentsEditor({
  startFrom,
  confirmLabel,
  layout = "page",
  onSaved,
}: TeamAgentsEditorProps) {
  const { t } = useI18n();
  const [agents, setAgents] = useState<Agent[] | null>(null);
  const [loadError, setLoadError] = useState("");
  const [templateId, setTemplateId] = useState<TeamTemplateId | null>(null);
  // What the person switched by hand, kept apart from the template so that
  // agents arriving after the pick still get the template's answer.
  const [overrides, setOverrides] = useState<ReadonlyMap<string, boolean>>(new Map());
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState("");
  const [syncing, setSyncing] = useState(false);
  const [retries, setRetries] = useState(0);

  const load = useCallback(async () => {
    setLoadError("");
    try {
      // Asked before the roster: a sync that had ended by then has every agent
      // in the list read after it.
      const status = await api.getCatalogStatus().catch(() => null);
      const { agents: list } = await api.listAgents();
      setAgents(list ?? []);
      setSyncing(catalogSyncBusy(status?.progress));
    } catch (e) {
      setAgents(null);
      setLoadError(e instanceof Error ? e.message : t("setup.team.loadFailed"));
    }
  }, [t]);

  useEffect(() => {
    void load();
  }, [load]);

  const incomplete = agents !== null && (agents.length === 0 || syncing);

  // A workspace created a moment ago gets its catalog agents one by one
  // (the pod's first-sight sync), so a roster that is empty or still being
  // filled is asked again.
  useEffect(() => {
    if (!incomplete || retries >= ROSTER_RETRIES) return;
    const timer = setTimeout(() => {
      setRetries((n) => n + 1);
      void load();
    }, ROSTER_RETRY_MS);
    return () => clearTimeout(timer);
  }, [incomplete, retries, load]);

  const preparing = incomplete && retries < ROSTER_RETRIES;

  const coreIds = useMemo(
    () => (agents ? new Set(coreAgentIds(agents)) : new Set<string>()),
    [agents],
  );

  const selected = useMemo(() => {
    const list = agents ?? [];
    const template = TEAM_TEMPLATES.find((entry) => entry.id === templateId);
    const ids = new Set(
      template
        ? templateAgentIds(list, template)
        : startFrom === "current"
          ? list.filter((agent) => agent.enabled).map((agent) => agent.id)
          : [],
    );
    for (const [id, on] of overrides) {
      if (on) ids.add(id);
      else ids.delete(id);
    }
    for (const id of coreIds) ids.add(id);
    return ids;
  }, [agents, templateId, startFrom, overrides, coreIds]);

  const pickTemplate = (id: TeamTemplateId) => {
    setTemplateId(id);
    setOverrides(new Map());
    setSaveError("");
  };

  const toggle = (id: string, on: boolean) => {
    if (coreIds.has(id) && !on) return;
    setOverrides((prev) => new Map(prev).set(id, on));
  };

  const ready = startFrom === "current" || templateId !== null;

  const confirm = async () => {
    if (!agents || !ready) return;
    setSaving(true);
    setSaveError("");
    try {
      const changed = agents.filter(
        (agent) => selected.has(agent.id) !== agent.enabled,
      );
      await Promise.all(
        changed.map((agent) =>
          api.updateAgent(agent.id, agentUpdate(agent, selected.has(agent.id))),
        ),
      );
      setSaving(false);
      onSaved();
    } catch (e) {
      setSaveError(e instanceof Error ? e.message : t("setup.team.saveFailed"));
      setSaving(false);
    }
  };

  const inDialog = layout === "dialog";

  return (
    <div
      className={inDialog ? "flex min-h-0 flex-1 flex-col gap-3" : "space-y-3"}
    >
      <div
        className={
          inDialog
            ? "min-h-0 flex-1 space-y-3 overflow-y-auto overflow-x-hidden pr-1"
            : "space-y-3"
        }
        data-testid="team-editor-body"
      >
        {loadError && (
          <Notice variant="error" title={t("setup.team.loadFailed")}>
            <p>{loadError}</p>
            <Button
              variant="outline"
              size="sm"
              className="mt-2"
              onClick={() => void load()}
            >
              {t("common.refresh")}
            </Button>
          </Notice>
        )}

        {agents === null && !loadError && (
          <Skeleton className="h-40 rounded-xl" />
        )}

        {agents !== null && (
          <>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              {TEAM_TEMPLATES.map((template) => (
                <Button
                  key={template.id}
                  variant={templateId === template.id ? "default" : "outline"}
                  className="h-auto min-w-0 flex-col items-start gap-1 whitespace-normal break-words p-4 text-left"
                  onClick={() => pickTemplate(template.id)}
                >
                  <span className="text-body font-medium">
                    {t(template.nameKey)}
                  </span>
                  <span className="text-sm font-normal text-muted-foreground">
                    {t(template.descriptionKey)}
                  </span>
                </Button>
              ))}
            </div>

            {ready && (
              <Card className="divide-y divide-border">
                <div className="flex items-center justify-between gap-3 px-4 py-3">
                  <p className="min-w-0 truncate text-body font-medium">
                    {t("setup.team.agentsLabel")}
                  </p>
                  <p className="shrink-0 text-xs text-muted-foreground">
                    {t("setup.team.coreLocked")}
                  </p>
                </div>
                {preparing && (
                  <p className="px-4 py-3 text-sm text-muted-foreground">{t("setup.team.preparing")}</p>
                )}
                {agents.map((agent) => {
                  const locked = coreIds.has(agent.id);
                  const checked = locked || selected.has(agent.id);
                  return (
                    <div
                      key={agent.id}
                      className="flex min-w-0 items-center justify-between gap-3 px-4 py-3"
                    >
                      <div className="min-w-0">
                        <p className="truncate text-body">{agent.name}</p>
                        {agent.description && (
                          <p className="truncate text-xs text-muted-foreground">
                            {agent.description}
                          </p>
                        )}
                      </div>
                      <Switch
                        className="shrink-0"
                        checked={checked}
                        disabled={locked}
                        aria-label={agent.name}
                        onCheckedChange={(on) => toggle(agent.id, on)}
                      />
                    </div>
                  );
                })}
              </Card>
            )}

            {saveError && (
              <Notice variant="error" title={t("setup.team.saveFailed")}>
                {saveError}
              </Notice>
            )}
          </>
        )}
      </div>

      {agents !== null && (
        <div
          className={
            inDialog
              ? "flex shrink-0 justify-end border-t border-border pt-3"
              : undefined
          }
        >
          <Button disabled={!ready || saving || (startFrom === "template" && preparing)} onClick={() => void confirm()}>
            {confirmLabel}
          </Button>
        </div>
      )}
    </div>
  );
}
