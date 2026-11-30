/* global console, process */
import { readFileSync, writeFileSync } from "node:fs";
import path from "node:path";
import { pathToFileURL } from "node:url";

/**
 * Writes the minimum macOS into an update feed (`latest-mac.yml`), or with
 * `--check` fails when it is not there.
 *
 * electron-updater compares the feed's `minimumSystemVersion` with
 * `os.release()`, which on macOS is the Darwin version: macOS 13 is Darwin
 * 22.0.0. Written as "13.0" it would be lower than every Mac's and stop nobody.
 */

/** electron-builder.yml's `mac.minimumSystemVersion`. */
export function minimumMacOS(config) {
  const version = /^ {2}minimumSystemVersion: "(\d+)\.0"$/m.exec(config)?.[1];
  if (!version) throw new Error("electron-builder.yml has no mac.minimumSystemVersion of the form \"13.0\"");
  return Number(version);
}

/** The Darwin release a macOS release runs on. macOS went from 15 to 26, Darwin did not skip. */
export function darwinVersion(macOS) {
  return `${macOS >= 26 ? macOS - 1 : macOS + 9}.0.0`;
}

export function withMinimumSystemVersion(feed, darwin) {
  if (!/^version: /m.test(feed) || !/^files:$/m.test(feed)) throw new Error("not an update feed");
  const rest = feed.replace(/^minimumSystemVersion: .*\n/gm, "");
  return `${rest.replace(/\n*$/, "\n")}minimumSystemVersion: ${darwin}\n`;
}

const invoked = process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href;
if (invoked) {
  const check = process.argv[2] === "--check";
  const file = process.argv[check ? 3 : 2];
  if (!file) {
    console.error("usage: mac-update-feed.mjs [--check] <latest-mac.yml>");
    process.exit(2);
  }
  const config = readFileSync(path.resolve(import.meta.dirname, "../electron-builder.yml"), "utf8");
  const feed = readFileSync(file, "utf8");
  const wanted = withMinimumSystemVersion(feed, darwinVersion(minimumMacOS(config)));
  if (check && feed !== wanted) {
    console.error(`${file} does not carry the minimum macOS version`);
    process.exit(1);
  }
  if (!check) writeFileSync(file, wanted);
  console.log(wanted);
}
