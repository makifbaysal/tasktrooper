import { useEffect, useRef } from "react";
import { api, type ComponentConformance, type DeployEnvironment } from "@/api";
import { OBSERVABILITY_READINESS_POLL_MS } from "@/hooks/useObservabilityReadiness";
import { useKeyedRead, type KeyedRead } from "@/hooks/useOpsSignals";

/** How one component's arriving data stands against the OpenTelemetry
 * convention. Conformant data with signals left unbound is bound, once per
 * component and environment; `onBound` runs when something was. */
export function useComponentConformance(
  componentId: string,
  env: DeployEnvironment,
  enabled: boolean,
  onBound?: () => void,
): KeyedRead<ComponentConformance> {
  const key = `operations.conformance.${componentId}.${env}`;
  const read = useKeyedRead(key, () => api.getComponentConformance(componentId, env), enabled, OBSERVABILITY_READINESS_POLL_MS);
  const { data, update } = read;
  const asked = useRef("");
  const bound = useRef(onBound);
  bound.current = onBound;
  const bindable = enabled && data?.conformant === true && (data.bindable ?? []).length > 0;

  useEffect(() => {
    if (!bindable || asked.current === key) return;
    asked.current = key;
    // A failed bind leaves the signals unbound, which the page already shows.
    api.bindConformantComponent(componentId, env).then(
      (next) => {
        update(() => next);
        if ((next.bound_signals ?? []).length > 0) bound.current?.();
      },
      () => undefined,
    );
  }, [bindable, componentId, env, key, update]);

  return read;
}
