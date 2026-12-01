import { api, type ReadinessStep } from "@/api";

// The scan has just succeeded when this runs, so it is never restarted here.
function startsForFree(step: ReadinessStep): boolean {
  return step.action === "run" && step.id !== "scan" && (step.status === "todo" || step.status === "unknown");
}

/**
 * Starts the setup steps that cost nothing (the code index). Steps that open
 * an agent task spend the person's tokens and are left for them to approve.
 * A failure is dropped: every step stays available on the repository page.
 */
export async function startFreeSetupSteps(repositoryId: string): Promise<void> {
  try {
    const readiness = await api.getRepositoryReadiness(repositoryId);
    await Promise.allSettled(
      readiness.steps.filter(startsForFree).map((step) => api.runReadinessStep(repositoryId, step.id, true)),
    );
  } catch {
    return;
  }
}
