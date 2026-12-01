import { Check, ChevronDown } from "lucide-react";
import type { ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { useI18n } from "@/hooks/useI18n";
import { cn } from "@/lib/utils";

export interface MoreTabItem<T extends string> {
  value: T;
  label: string;
  badge?: ReactNode;
}

interface RepositoryMoreTabsProps<T extends string> {
  items: readonly MoreTabItem<T>[];
  /** The open tab; when it is one of `items` the trigger names it and reads as the active tab. */
  active: string;
  onSelect: (value: T) => void;
  /** What still asks for attention inside the menu, carried onto the closed trigger. */
  badge?: ReactNode;
}

/** The repository page's secondary tabs, behind one "More" trigger at the end of the tab row. */
export function RepositoryMoreTabs<T extends string>({ items, active, onSelect, badge }: RepositoryMoreTabsProps<T>) {
  const { t } = useI18n();
  const current = items.find((item) => item.value === active);
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="ghost"
          aria-current={current ? "page" : undefined}
          className={cn(
            "-mb-px h-auto gap-1.5 rounded-none border-b-2 px-4 py-2.5 hover:bg-transparent active:scale-100 active:bg-transparent",
            current
              ? "border-primary text-primary hover:text-primary"
              : "border-transparent text-muted-foreground hover:border-border hover:text-foreground",
          )}
        >
          {current ? t("repositoryPage.tabs.moreActive", { tab: current.label }) : t("repositoryPage.tabs.more")}
          {badge}
          <ChevronDown aria-hidden />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" sideOffset={4} className="min-w-[12rem]">
        {items.map((item) => (
          <DropdownMenuItem key={item.value} onSelect={() => onSelect(item.value)} className="gap-2">
            <span className="flex-1">{item.label}</span>
            {item.badge}
            <Check className={cn("h-4 w-4 text-primary", item.value !== active && "invisible")} aria-hidden />
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
