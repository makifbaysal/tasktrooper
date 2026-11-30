import { mkdtempSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { beforeEach, describe, expect, it } from "vitest";
import { ReflectionConsentStore } from "./reflection-consent.js";

const me = { tenant_id: "t1", member_uid: "u1" };
let dir: string;
let store: ReflectionConsentStore;

beforeEach(() => {
  dir = mkdtempSync(path.join(tmpdir(), "tt-consent-"));
  store = new ReflectionConsentStore(dir);
});

describe("ReflectionConsentStore", () => {
  it("has accepted nothing until somebody did, and nothing after they withdrew", () => {
    expect(store.accepted(me)).toBe(false);
    store.accept(me, me);
    expect(new ReflectionConsentStore(dir).accepted(me)).toBe(true);
    if (process.platform !== "win32") expect(statSync(path.join(dir, "reflection-consent.json")).mode & 0o777).toBe(0o600);
    store.withdraw();
    store.withdraw();
    expect(store.accepted(me)).toBe(false);
  });

  it("stands for one company and one person", () => {
    store.accept(me, me);
    expect(store.accepted({ ...me, member_uid: "u2" })).toBe(false);
    expect(store.accepted({ ...me, tenant_id: "t2" })).toBe(false);
    expect(store.accepted(null)).toBe(false);
  });

  it("takes nobody's yes for somebody else's", () => {
    for (const now of [null, { ...me, member_uid: "u2" }, { ...me, tenant_id: "t2" }]) {
      expect(() => store.accept(me, now)).toThrow(/paired anew/);
      if (now) expect(store.accepted(now)).toBe(false);
      expect(store.accepted(me)).toBe(false);
    }
  });

  it("takes a file it cannot read for no", () => {
    for (const text of ["", "null", "[]", "{}", "true"]) {
      writeFileSync(path.join(dir, "reflection-consent.json"), text);
      expect(store.accepted(me)).toBe(false);
    }
  });
});
