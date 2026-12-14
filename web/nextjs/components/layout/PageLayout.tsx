import { cn } from "@/lib/utils/cn";

/**
 * One page frame: title, a line of description, the page's own actions on
 * the right, then the content. Pages start at the same left edge — none is
 * a centred column. `width="readable"` caps long text and forms at a
 * comfortable measure (Settings, Help); lists and dashboards use the full
 * width. Padding comes from the shell, not from here.
 */
export function PageLayout({
  title,
  description,
  actions,
  width = "full",
  className,
  children,
}: {
  title: React.ReactNode;
  description?: React.ReactNode;
  actions?: React.ReactNode;
  width?: "full" | "readable";
  className?: string;
  children: React.ReactNode;
}) {
  return (
    <div className={cn("space-y-6", width === "readable" && "max-w-3xl", className)}>
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <h1 className="text-2xl font-bold tracking-tight">{title}</h1>
          {description && <p className="mt-1 text-sm text-muted-foreground">{description}</p>}
        </div>
        {actions && <div className="flex shrink-0 flex-wrap items-center gap-2">{actions}</div>}
      </header>
      {children}
    </div>
  );
}
