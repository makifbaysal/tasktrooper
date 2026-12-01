import { useState } from "react";
import type { InitiativeProject } from "@/api";
import type { ProjectChoice } from "@/components/projects/add/flow-types";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { useI18n } from "@/hooks/useI18n";

const NEW_PROJECT = "__new__";

interface ProjectChoiceLineProps {
  choice: ProjectChoice;
  projects: InitiativeProject[];
  /** The name a new project gets when the person switches to one without typing. */
  suggestedName: string;
  onChange: (choice: ProjectChoice) => void;
  disabled?: boolean;
}

/** Where the repository lands, as one quiet line: the project was worked out
 * already, and "Change" opens the only control that can overrule it. */
export function ProjectChoiceLine({ choice, projects, suggestedName, onChange, disabled }: ProjectChoiceLineProps) {
  const { t } = useI18n();
  const [editing, setEditing] = useState(false);
  const name = choice.mode === "existing" ? choice.projectName : choice.name;

  const handleSelect = (value: string) => {
    if (value === NEW_PROJECT) {
      onChange({ mode: "new", name: choice.mode === "new" ? choice.name : suggestedName });
      return;
    }
    const project = projects.find((p) => p.id === value);
    if (project) onChange({ mode: "existing", projectId: project.id, projectName: project.name });
  };

  if (!editing) {
    return (
      <p className="flex flex-wrap items-center gap-x-1.5 text-caption text-muted-foreground">
        <span>{t("addRepository.source.projectLabel")}:</span>
        <strong className="font-semibold text-foreground">{name}</strong>
        {choice.mode === "new" && <span>({t("addRepository.source.projectNewTag")})</span>}
        <span aria-hidden>·</span>
        <Button type="button" variant="link" size="sm" className="h-auto p-0" disabled={disabled} onClick={() => setEditing(true)}>
          {t("addRepository.source.projectChange")}
        </Button>
      </p>
    );
  }

  return (
    <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
      <span className="shrink-0 text-caption text-muted-foreground">{t("addRepository.source.projectLabel")}:</span>
      <Select value={choice.mode === "existing" ? choice.projectId : NEW_PROJECT} onValueChange={handleSelect} disabled={disabled}>
        <SelectTrigger aria-label={t("addRepository.source.projectLabel")} className="sm:w-64">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {projects.map((p) => (
            <SelectItem key={p.id} value={p.id}>
              {p.name}
            </SelectItem>
          ))}
          <SelectItem value={NEW_PROJECT}>{t("addRepository.source.newProjectOption")}</SelectItem>
        </SelectContent>
      </Select>
      {choice.mode === "new" && (
        <Input
          value={choice.name}
          onChange={(e) => onChange({ mode: "new", name: e.target.value })}
          placeholder={t("addRepository.source.newProjectPlaceholder")}
          aria-label={t("addRepository.source.newProjectLabel")}
          disabled={disabled}
          className="flex-1"
        />
      )}
    </div>
  );
}
