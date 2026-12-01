import { lstat, readFile } from "node:fs/promises";
import path from "node:path";
import type { RunActivityPage, RunActivityStep } from "../../ipc/types.js";

/**
 * The steps of the board runs the executor carries out on this computer
 * (`boardruns/activity.go` in the agent-server): one file per run beside its
 * held file, a JSON line per step, written for this app alone. The page names
 * a run by its id; the path is built here.
 */
export const BOARD_RUNS_DIR = "board-runs";
export const RUN_ACTIVITY_SUFFIX = ".activity.jsonl";
export const RUN_ACTIVITY_PAGE = 500;

/** The executor stops a file at 4 MB; one that is larger is not its own. */
const MAX_FILE_BYTES = 8 * 1024 * 1024;
const RUN_ID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

function unknown(afterSeq: number): RunActivityPage {
  return { steps: [], last: afterSeq, live: false, known: false };
}

function record(value: unknown): Record<string, unknown> | null {
  return typeof value === "object" && value !== null && !Array.isArray(value) ? (value as Record<string, unknown>) : null;
}

function seqOf(line: Record<string, unknown>): number {
  return typeof line.seq === "number" && Number.isSafeInteger(line.seq) && line.seq > 0 ? line.seq : 0;
}

function stepOf(line: Record<string, unknown>, seq: number): RunActivityStep | null {
  const { id, run_id, step_type, created_at } = line;
  if (typeof id !== "string" || typeof run_id !== "string" || typeof created_at !== "string") return null;
  if (typeof step_type !== "string" || step_type === "") return null;
  return { seq, id, run_id, step_type, payload: record(line.payload), created_at };
}

export async function readRunActivity(executorData: string, runId: string, afterSeq: number): Promise<RunActivityPage> {
  if (!RUN_ID.test(runId)) throw new Error("not a run id");
  const file = path.join(executorData, BOARD_RUNS_DIR, runId + RUN_ACTIVITY_SUFFIX);
  let text: string;
  try {
    const info = await lstat(file);
    if (!info.isFile() || info.size > MAX_FILE_BYTES) return unknown(afterSeq);
    text = await readFile(file, "utf8");
  } catch {
    return unknown(afterSeq);
  }

  // The executor may be in the middle of its last line.
  const lines = text.slice(0, text.lastIndexOf("\n") + 1).split("\n");
  const read = (from: number): { newer: RunActivityStep[]; tail: number; ended: boolean } => {
    const newer: RunActivityStep[] = [];
    let tail = 0;
    let ended = false;
    for (let i = lines.length - 1; i >= 0; i--) {
      if (lines[i] === "") continue;
      let line: Record<string, unknown> | null = null;
      try {
        line = record(JSON.parse(lines[i]));
      } catch {
        continue;
      }
      const seq = line ? seqOf(line) : 0;
      if (!line || seq === 0) continue;
      if (tail === 0) {
        tail = seq;
        ended = typeof line.ended === "string";
      }
      if (seq <= from) break;
      const step = stepOf(line, seq);
      if (step) newer.push(step);
    }
    return { newer: newer.reverse(), tail, ended };
  };

  let found = read(afterSeq);
  // A run offered anew starts its file again; what the page holds is the old one's.
  if (found.tail < afterSeq) found = read(0);
  if (found.newer.length > RUN_ACTIVITY_PAGE) {
    const steps = found.newer.slice(0, RUN_ACTIVITY_PAGE);
    return { steps, last: steps[steps.length - 1].seq, live: true, known: true };
  }
  return { steps: found.newer, last: found.tail, live: !found.ended, known: true };
}
