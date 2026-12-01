import type { InitiativeProject } from "@/api";
import type { ProjectChoice } from "@/components/projects/add/flow-types";

export function folderBasename(path: string): string {
  const parts = path.trim().split(/[\\/]+/).filter(Boolean);
  return parts[parts.length - 1] ?? "";
}

function existingChoice(project: InitiativeProject): ProjectChoice {
  return { mode: "existing", projectId: project.id, projectName: project.name };
}

/**
 * The project a repository lands in when nobody chose one: the project the
 * page was opened for, else one named after what is being added — the
 * existing project of that name when there is one, so a second import of the
 * same thing does not make a duplicate.
 */
export function deriveProjectChoice(
  sourceName: string,
  projects: readonly InitiativeProject[],
  presetProjectId?: string,
): ProjectChoice | null {
  if (presetProjectId) {
    const preset = projects.find((p) => p.id === presetProjectId);
    return { mode: "existing", projectId: presetProjectId, projectName: preset?.name ?? "" };
  }
  const name = sourceName.trim();
  if (!name) return null;
  const sameName = projects.find((p) => p.name.trim().toLowerCase() === name.toLowerCase());
  return sameName ? existingChoice(sameName) : { mode: "new", name };
}
