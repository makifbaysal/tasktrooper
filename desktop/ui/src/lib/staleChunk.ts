const KEY = "tt.staleChunk.reloads";
const WINDOW_MS = 5 * 60_000;
const MAX_RELOADS = 3;
const RETRY_DELAY_MS = 2_000;

// Chromium, Safari, Firefox and Vite's stylesheet preload, in that order.
const CHUNK_ERROR =
  /failed to fetch dynamically imported module|importing a module script failed|error loading dynamically imported module|unable to preload css/i;

export const pageReload = { now: () => window.location.reload() };

/**
 * A page opened before a new version went out asks for chunks the server no
 * longer has; only a load of the new index names the ones it does have. True
 * when that load is on its way. The first is immediate, the next ones wait for
 * a rollout to settle, and after a few the error is shown: it is not a version
 * that just changed.
 */
export function reloadForStaleChunk(error: unknown, now = Date.now()): boolean {
  if (!(error instanceof Error) || !CHUNK_ERROR.test(error.message)) return false;
  if (navigator.onLine === false) return false;
  try {
    const past = (JSON.parse(window.sessionStorage.getItem(KEY) ?? "[]") as number[]).filter((at) => now - at < WINDOW_MS);
    if (past.length >= MAX_RELOADS) return false;
    window.sessionStorage.setItem(KEY, JSON.stringify([...past, now]));
    window.setTimeout(pageReload.now, past.length === 0 ? 0 : RETRY_DELAY_MS);
    return true;
  } catch {
    // Without storage nothing would stop a reload loop.
    return false;
  }
}
