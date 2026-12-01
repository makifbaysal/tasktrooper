import { CheckCircle2, Circle, CircleHelp, Lock, MinusCircle } from "lucide-react";
import type { ReadinessStatus } from "@/api";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { useI18n } from "@/hooks/useI18n";
import { cn } from "@/lib/utils";

export interface ReadinessRowAction {
  label: string;
  onClick: () => void;
  busy?: boolean;
  disabled?: boolean;
}

interface ReadinessStepRowProps {
  status: ReadinessStatus;
  title: string;
  /** Shown only on a step that waits for the person; a settled step is one line. */
  why?: string;
  detail?: string;
  action?: ReadinessRowAction;
  taskLink?: ReadinessRowAction;
  onSkip?: () => void;
  onUnskip?: () => void;
}

function StatusGlyph({ status, className }: { status: ReadinessStatus; className: string }) {
  const { t } = useI18n();
  const label = t(`readiness.status.${status}`);
  const common = { "aria-label": label, role: "img" } as const;
  switch (status) {
    case "done":
      return <CheckCircle2 className={cn(className, "text-success")} {...common} />;
    case "running":
      return (
        <span {...common}>
          <Spinner size="md" className={cn(className, "text-primary")} />
        </span>
      );
    case "blocked":
      return <Lock className={cn(className, "text-muted-foreground")} {...common} />;
    case "skipped":
      return <MinusCircle className={cn(className, "text-muted-foreground")} {...common} />;
    case "unknown":
      return <CircleHelp className={cn(className, "text-muted-foreground")} {...common} />;
    default:
      return <Circle className={cn(className, "text-foreground")} {...common} />;
  }
}

/**
 * One step of the setup checklist. With `why` it is a step that waits for the
 * person: what, why, what was found, and what they can do. Without it, one
 * quiet line for a step that is done, under way or skipped.
 */
export function ReadinessStepRow({ status, title, why, detail, action, taskLink, onSkip, onUnskip }: ReadinessStepRowProps) {
  const { t } = useI18n();
  const compact = why === undefined;
  return (
    <li className={cn("flex gap-3", compact ? "items-center py-1.5" : "items-start py-3")} data-status={status}>
      <div className={cn("shrink-0", !compact && "mt-0.5")}>
        <StatusGlyph status={status} className={compact ? "h-4 w-4" : "h-5 w-5"} />
      </div>
      {compact ? (
        <p className="min-w-0 flex-1 truncate text-caption text-muted-foreground">
          <span className={cn(status === "running" && "font-medium text-foreground")}>{title}</span>
          {detail && <span> · {detail}</span>}
        </p>
      ) : (
        <div className="min-w-0 flex-1">
          <p className="text-body font-medium">{title}</p>
          <p className="text-caption text-muted-foreground">{why}</p>
          {detail && <p className="mt-0.5 text-caption text-foreground">{detail}</p>}
        </div>
      )}
      <div className="flex shrink-0 items-center gap-1.5">
        {taskLink && (
          <Button size="sm" variant="outline" onClick={taskLink.onClick}>
            {taskLink.label}
          </Button>
        )}
        {action && (
          <Button size="sm" onClick={action.onClick} disabled={action.disabled || action.busy}>
            {action.busy && <Spinner size="sm" className="text-current" />}
            {action.label}
          </Button>
        )}
        {onSkip && (
          <Button size="sm" variant="ghost" onClick={onSkip}>
            {t("readiness.skip")}
          </Button>
        )}
        {onUnskip && (
          <Button size="sm" variant="ghost" onClick={onUnskip}>
            {t("readiness.unskip")}
          </Button>
        )}
      </div>
    </li>
  );
}
