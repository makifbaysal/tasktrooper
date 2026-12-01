import { useCallback, useEffect, useRef, useState } from "react";
import type { SessionStep } from "@/api";
import { usePolling } from "@/hooks/usePolling";
import { mergeSteps } from "@/lib/activityFeed";
import { desktopRunActivity } from "@/lib/desktop-bridge";

const POLL_MS = 1500;

/**
 * The steps of a board run this computer carries out, read from the desktop
 * shell: they are kept on this computer only, so the server has none. `known`
 * stays false for a run that is somebody else's, in a browser and in a shell
 * that cannot read them. `running` is the run row's word; a run that ended is
 * read until this computer has handed over what it wrote.
 */
export function useLocalRunActivity(runId: string | null, enabled: boolean, running = true) {
  const [steps, setSteps] = useState<SessionStep[]>([]);
  const [known, setKnown] = useState(false);
  const [live, setLive] = useState(false);
  const [loading, setLoading] = useState(false);

  const activeRun = useRef<string | null>(null);
  const inflight = useRef<string | null>(null);
  const stepsRef = useRef<SessionStep[]>([]);
  const lastSeq = useRef(0);

  const fetchData = useCallback(async () => {
    const read = desktopRunActivity();
    if (!runId || !read || inflight.current === runId) return;
    inflight.current = runId;
    try {
      const page = await read({ runId, afterSeq: lastSeq.current });
      if (activeRun.current !== runId) return;
      // A run that is settled loses its file: what was read of it stays.
      if (page.known) {
        lastSeq.current = page.last;
        const merged = mergeSteps(stepsRef.current, page.steps);
        if (merged !== stepsRef.current) {
          stepsRef.current = merged;
          setSteps(merged);
        }
        setKnown(true);
      }
      setLive(page.known && page.live);
    } catch {
      if (activeRun.current === runId) setLive(false);
    } finally {
      if (inflight.current === runId) inflight.current = null;
      if (activeRun.current === runId) setLoading(false);
    }
  }, [runId]);

  const readable = enabled && !!runId && !!desktopRunActivity();
  useEffect(() => {
    activeRun.current = runId;
    inflight.current = null;
    stepsRef.current = [];
    lastSeq.current = 0;
    setSteps([]);
    setKnown(false);
    setLive(false);
    if (!readable) {
      setLoading(false);
      return;
    }
    setLoading(true);
    void fetchData();
  }, [runId, readable, fetchData]);

  usePolling(fetchData, POLL_MS, readable && (running || live), { leading: false });

  return { steps, known, isLive: enabled && known && live, loading };
}
