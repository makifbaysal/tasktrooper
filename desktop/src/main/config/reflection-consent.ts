import { chmodSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import path from "node:path";

/**
 * Whether the person at this computer let their company run reflection on it,
 * account mode only: a company's own setting can name this computer, and this
 * is what decides. It stands for one pairing's company and person, so another
 * account on the same computer has accepted nothing.
 */

const FILE = "reflection-consent.json";

export interface ReflectionPairing {
  tenant_id: string;
  member_uid: string;
}

export class ReflectionConsentStore {
  readonly #dir: string;

  constructor(dir: string) {
    this.#dir = dir;
  }

  #path(): string {
    return path.join(this.#dir, FILE);
  }

  accepted(pairing: ReflectionPairing | null): boolean {
    if (!pairing) return false;
    try {
      const o = JSON.parse(readFileSync(this.#path(), "utf8")) as Partial<ReflectionPairing> | null;
      return o?.tenant_id === pairing.tenant_id && o.member_uid === pairing.member_uid;
    } catch {
      return false;
    }
  }

  /** `asked` is who the dialog asked; another pairing by now has accepted nothing. */
  accept(asked: ReflectionPairing, now: ReflectionPairing | null): void {
    const { tenant_id, member_uid } = asked;
    if (now?.tenant_id !== tenant_id || now.member_uid !== member_uid) throw new Error("This computer was paired anew.");
    mkdirSync(this.#dir, { recursive: true });
    writeFileSync(this.#path(), JSON.stringify({ tenant_id, member_uid }), { mode: 0o600 });
    chmodSync(this.#path(), 0o600);
  }

  withdraw(): void {
    rmSync(this.#path(), { force: true });
  }
}
