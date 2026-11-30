import { rm } from "node:fs/promises";
import path from "node:path";

/**
 * The executor's copies of companies' agents, skills, rules and repositories
 * (`boardruns.CopiesDir` in the agent-server). They are the company's, so they
 * go when this computer signs out of it or is turned away.
 */
export const BOARD_CONFIG_DIR = "board-config";

export async function forgetBoardConfig(executorData: string): Promise<void> {
  await rm(path.join(executorData, BOARD_CONFIG_DIR), { recursive: true, force: true, maxRetries: 3 });
}
