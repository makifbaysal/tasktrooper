import { CircleCheck, CircleHelp, TriangleAlert } from "lucide-react";
import type { ComponentConformance } from "@/api";
import { Badge } from "@/components/ui/badge";
import { useI18n } from "@/hooks/useI18n";

/** Whether there is arriving data for the convention to say anything about. */
export function hasConformance(c: ComponentConformance | null | undefined): c is ComponentConformance {
  return c?.status === "conformant" || c?.status === "nonconformant" || c?.status === "unknown";
}

/** Which version of the OpenTelemetry convention a component's data follows,
 * and each attribute it lacks by name. */
export function ConformanceSummary({ conformance: c }: { conformance: ComponentConformance }) {
  const { t } = useI18n();
  const o = (key: string, params?: Record<string, string | number>) => t(`operations.observability.conformance.${key}`, params);
  const found = c.version_found;
  const unknown = c.unknown ?? [];
  const problems = [
    ...(c.missing ?? []).map((name) => o("missing", { name })),
    ...(c.invalid ?? []).map((name) => o("invalid", { name })),
    ...(c.outdated && found !== null ? [o("upgrade", { found, version: c.version })] : []),
  ];
  return (
    <div className="space-y-1.5 text-caption">
      <p className="flex flex-wrap items-center gap-1.5">
        <span className="text-muted-foreground">{o("title")}</span>
        <Badge variant={c.outdated || found === null ? "warning" : c.conformant ? "success" : "secondary"} className="px-2 py-0 text-micro">
          {found === null ? o("noVersion") : c.outdated ? o("outdated", { found }) : o("version", { version: found })}
        </Badge>
      </p>
      {problems.length > 0 && (
        <ul className="space-y-1" aria-label={o("title")}>
          {problems.map((p) => (
            <li key={p} className="flex items-start gap-1.5">
              <TriangleAlert className="mt-0.5 h-3.5 w-3.5 shrink-0 text-warning" aria-hidden />
              <span>{p}</span>
            </li>
          ))}
        </ul>
      )}
      {c.conformant && !c.outdated && (
        <p className="flex items-center gap-1.5 text-muted-foreground">
          <CircleCheck className="h-3.5 w-3.5 text-success" aria-hidden />
          {o("conformant")}
        </p>
      )}
      {(unknown.length > 0 || c.status === "unknown") && (
        <p className="flex items-center gap-1.5 text-muted-foreground">
          <CircleHelp className="h-3.5 w-3.5" aria-hidden />
          {unknown.length > 0 ? o("unknown", { names: unknown.join(", ") }) : o("unknownAll")}
        </p>
      )}
    </div>
  );
}
