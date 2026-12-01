let stated: boolean | null = null;

/** Set once at startup by an edition whose board runs are carried out on its members' own computers. */
export function setRunsOnMemberComputers(on: boolean | null): void {
  stated = on;
}

/**
 * Whether a board run is carried out on a member's own computer, where its
 * steps stay. The desktop shell's account mode says so itself.
 */
export function runsOnMemberComputers(): boolean {
  return stated ?? window.__tasktrooperDesktop?.mode === "account";
}
