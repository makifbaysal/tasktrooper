import { existsSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { BOARD_CONFIG_DIR, forgetBoardConfig } from "./board-config.js";

describe("forgetBoardConfig", () => {
  it("deletes the copies and nothing else of the executor's", async () => {
    const dir = mkdtempSync(path.join(tmpdir(), "tt-board-config-"));
    const parts = path.join(dir, BOARD_CONFIG_DIR, "company", "parts");
    mkdirSync(parts, { recursive: true });
    writeFileSync(path.join(parts, "part"), "a skill");
    mkdirSync(path.join(dir, "board-runs"));
    writeFileSync(path.join(dir, "board-runs", "run.json"), "{}");

    await forgetBoardConfig(dir);
    expect(existsSync(path.join(dir, BOARD_CONFIG_DIR))).toBe(false);
    expect(readFileSync(path.join(dir, "board-runs", "run.json"), "utf8")).toBe("{}");
    await forgetBoardConfig(dir);
  });

  it("names the directory the executor keeps them in", () => {
    const copies = path.resolve(__dirname, "../../../../server/internal/platform/executor/boardruns/copies.go");
    if (!existsSync(copies)) return;
    expect(readFileSync(copies, "utf8")).toContain(`const CopiesDir = "${BOARD_CONFIG_DIR}"`);
  });
});
