import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
// @ts-expect-error -- a build script, plain JS with no declarations
import { darwinVersion, minimumMacOS, withMinimumSystemVersion } from "../../../scripts/mac-update-feed.mjs";

/**
 * Read by electron-updater's own code rather than a copy of it: what matters is
 * that the client already installed on an old Mac refuses the update.
 */
const require = createRequire(import.meta.url);
const os = require("node:os") as { release(): string };
const { parseUpdateInfo } = require("electron-updater/out/providers/Provider.js") as {
  parseUpdateInfo(raw: string, file: string, url: URL): { minimumSystemVersion?: string };
};
const { AppUpdater } = require("electron-updater/out/AppUpdater.js") as {
  AppUpdater: { prototype: { checkIfUpdateSupported(info: unknown): boolean } };
};

const FEED = `version: 9.9.9
files:
  - url: TaskTrooper-9.9.9-universal-mac.zip
    sha512: abc
    size: 1
path: TaskTrooper-9.9.9-universal-mac.zip
sha512: abc
releaseDate: '2026-11-30T20:39:55.774Z'
`;

const config = readFileSync(path.resolve(import.meta.dirname, "../../../electron-builder.yml"), "utf8");

function accepts(darwin: string, feed: string): boolean {
  vi.spyOn(os, "release").mockReturnValue(darwin);
  const info = parseUpdateInfo(feed, "latest-mac.yml", new URL("https://example.com/latest-mac.yml"));
  const logger = { info: () => undefined, warn: (m: string) => expect.fail(m) };
  return AppUpdater.prototype.checkIfUpdateSupported.call({ _logger: logger }, info);
}

afterEach(() => vi.restoreAllMocks());

describe("the macOS update feed", () => {
  const feed: string = withMinimumSystemVersion(FEED, darwinVersion(minimumMacOS(config)));

  it.each([
    ["macOS 11", "20.6.0", false],
    ["macOS 12", "21.6.0", false],
    ["macOS 13", "22.0.0", true],
    ["macOS 15", "24.6.0", true],
    ["macOS 26", "25.6.0", true],
  ])("%s (Darwin %s) is offered the update: %s", (_name, darwin, offered) => {
    expect(accepts(darwin, feed)).toBe(offered);
  });

  it("is what makes the difference: without it macOS 12 would update", () => {
    expect(accepts("21.6.0", FEED)).toBe(true);
  });

  it("names Darwin versions, not macOS ones", () => {
    expect([12, 13, 15, 26, 27].map((v) => darwinVersion(v))).toEqual(["21.0.0", "22.0.0", "24.0.0", "25.0.0", "26.0.0"]);
  });

  it("is written once however often it runs, and only into a feed", () => {
    expect(withMinimumSystemVersion(feed, "22.0.0")).toBe(feed);
    expect(() => withMinimumSystemVersion("", "22.0.0")).toThrow();
  });
});
