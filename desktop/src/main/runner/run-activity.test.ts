import { appendFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { BOARD_RUNS_DIR, RUN_ACTIVITY_PAGE, RUN_ACTIVITY_SUFFIX, readRunActivity } from "./run-activity.js";

const RUN = "0b1f6a52-7c1e-4a5b-9a53-0d6b1a2c3d4e";

function step(seq: number, content = `step ${seq}`): string {
  return `${JSON.stringify({
    seq,
    id: `00000000-0000-4000-8000-${String(seq).padStart(12, "0")}`,
    run_id: RUN,
    step_type: "assistant_message",
    payload: { content },
    created_at: "2026-12-01T10:00:00Z",
  })}\n`;
}

function executorData(lines?: string): { dir: string; file: string } {
  const dir = mkdtempSync(path.join(tmpdir(), "tt-run-activity-"));
  mkdirSync(path.join(dir, BOARD_RUNS_DIR));
  const file = path.join(dir, BOARD_RUNS_DIR, RUN + RUN_ACTIVITY_SUFFIX);
  if (lines !== undefined) writeFileSync(file, lines);
  return { dir, file };
}

describe("readRunActivity", () => {
  it("says a run this computer does not carry out is not known", async () => {
    const { dir } = executorData();
    await expect(readRunActivity(dir, RUN, 7)).resolves.toEqual({ steps: [], last: 7, live: false, known: false });
  });

  it("knows a run before its first step", async () => {
    const { dir } = executorData("");
    await expect(readRunActivity(dir, RUN, 0)).resolves.toEqual({ steps: [], last: 0, live: true, known: true });
  });

  it("reads from the start, then only what came after", async () => {
    const { dir, file } = executorData(step(1) + step(2));
    const first = await readRunActivity(dir, RUN, 0);
    expect(first.steps.map((s) => s.seq)).toEqual([1, 2]);
    expect(first.steps[0]).toMatchObject({ run_id: RUN, step_type: "assistant_message", payload: { content: "step 1" } });
    expect(first).toMatchObject({ last: 2, live: true, known: true });

    await expect(readRunActivity(dir, RUN, 2)).resolves.toEqual({ steps: [], last: 2, live: true, known: true });
    appendFileSync(file, step(3));
    const next = await readRunActivity(dir, RUN, 2);
    expect(next.steps.map((s) => s.seq)).toEqual([3]);
    expect(next.last).toBe(3);
  });

  it("leaves out a line the executor is still writing", async () => {
    const { dir, file } = executorData(step(1) + step(2).slice(0, 40));
    const cut = await readRunActivity(dir, RUN, 0);
    expect(cut.steps.map((s) => s.seq)).toEqual([1]);
    expect(cut.last).toBe(1);
    writeFileSync(file, step(1) + step(2));
    expect((await readRunActivity(dir, RUN, 1)).steps.map((s) => s.seq)).toEqual([2]);
  });

  it("is over once the session's end has been read, and live again when the run goes on", async () => {
    const end = `${JSON.stringify({ seq: 2, ended: "completed", at: "2026-12-01T10:01:00Z" })}\n`;
    const { dir, file } = executorData(step(1) + end);
    const done = await readRunActivity(dir, RUN, 0);
    expect(done.steps.map((s) => s.seq)).toEqual([1]);
    expect(done).toMatchObject({ last: 2, live: false, known: true });
    appendFileSync(file, step(3));
    await expect(readRunActivity(dir, RUN, 2)).resolves.toMatchObject({ last: 3, live: true });
  });

  it("hands over at most a page a call and stays live until the rest is read", async () => {
    let lines = "";
    for (let seq = 1; seq <= RUN_ACTIVITY_PAGE + 20; seq++) lines += step(seq);
    lines += `${JSON.stringify({ seq: RUN_ACTIVITY_PAGE + 21, ended: "failed" })}\n`;
    const { dir } = executorData(lines);
    const first = await readRunActivity(dir, RUN, 0);
    expect(first.steps).toHaveLength(RUN_ACTIVITY_PAGE);
    expect(first).toMatchObject({ last: RUN_ACTIVITY_PAGE, live: true });
    const rest = await readRunActivity(dir, RUN, first.last);
    expect(rest.steps).toHaveLength(20);
    expect(rest).toMatchObject({ last: RUN_ACTIVITY_PAGE + 21, live: false });
  });

  it("starts over when the file is a newer one than the page has read", async () => {
    const { dir } = executorData(step(1) + step(2));
    const again = await readRunActivity(dir, RUN, 40);
    expect(again.steps.map((s) => s.seq)).toEqual([1, 2]);
    expect(again.last).toBe(2);
  });

  it("skips what is not a step", async () => {
    const bad = `not json\n[1]\n${JSON.stringify({ seq: 2, id: 5, run_id: RUN, step_type: "x", created_at: "t" })}\n`;
    const list = `${JSON.stringify({ seq: 3, id: "i", run_id: RUN, step_type: "x", payload: [1], created_at: "t" })}\n`;
    const { dir } = executorData(step(1) + bad + list);
    const page = await readRunActivity(dir, RUN, 0);
    expect(page.steps.map((s) => s.seq)).toEqual([1, 3]);
    expect(page.steps[1].payload).toBeNull();
  });

  it("refuses anything but a run id, and reads nothing outside the runs' directory", async () => {
    const { dir } = executorData(step(1));
    writeFileSync(path.join(dir, `secret${RUN_ACTIVITY_SUFFIX}`), step(1));
    for (const id of ["", "..", "../secret", `../${RUN}`, `${RUN}/../x`, RUN.toUpperCase(), `${RUN}\0`, "/etc/passwd"]) {
      await expect(readRunActivity(dir, id, 0)).rejects.toThrow("not a run id");
    }
  });

  it("does not follow a link put where a run's file would be", async () => {
    const { dir, file } = executorData();
    const elsewhere = path.join(dir, "elsewhere");
    writeFileSync(elsewhere, step(1));
    symlinkSync(elsewhere, file);
    await expect(readRunActivity(dir, RUN, 0)).resolves.toMatchObject({ steps: [], known: false });
  });

  it("names the directory and the file the executor writes", () => {
    const boardruns = path.resolve(__dirname, "../../../../server/internal/platform/executor/boardruns");
    if (!existsSync(boardruns)) return;
    expect(readFileSync(path.join(boardruns, "held.go"), "utf8")).toContain(`filepath.Join(dataDir, "${BOARD_RUNS_DIR}")`);
    expect(readFileSync(path.join(boardruns, "activity.go"), "utf8")).toContain(`activitySuffix = "${RUN_ACTIVITY_SUFFIX}"`);
  });
});
