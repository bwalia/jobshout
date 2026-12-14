import { cn } from "@/lib/utils/cn";

/** A Home card: white surface, 15px corners, a title row and a body. */
export function HomeCard({
  title,
  titleId,
  action,
  children,
  className,
}: {
  title: string;
  titleId?: string;
  action?: React.ReactNode;
  children: React.ReactNode;
  className?: string;
}) {
  const id = titleId ?? `home-card-${title.toLowerCase().replace(/[^a-z0-9]+/g, "-")}`;
  return (
    <section
      aria-labelledby={id}
      className={cn("flex flex-col rounded-card border border-border bg-card shadow-card", className)}
    >
      <header className="flex min-h-12 items-center justify-between gap-3 border-b border-border-soft px-5 py-2.5">
        <h2 id={id} className="font-display text-base font-semibold">
          {title}
        </h2>
        {action}
      </header>
      <div className="min-h-0 flex-1 p-5">{children}</div>
    </section>
  );
}

export function Skeleton({ className }: { className?: string }) {
  return <div className={cn("animate-pulse rounded-lg bg-secondary", className)} />;
}

/** Task status → pill label and colours (both themes via tokens). */
export const STATUS_PILL: Record<string, { label: string; cls: string }> = {
  backlog: { label: "Backlog", cls: "bg-secondary text-muted-foreground" },
  todo: { label: "To do", cls: "bg-secondary text-muted-foreground" },
  in_progress: { label: "In progress", cls: "bg-progress-pill text-progress-pill-foreground" },
  stalled: { label: "Stalled", cls: "bg-signal-warn/10 text-signal-warn" },
  review: { label: "Review", cls: "bg-primary-tint text-primary" },
  done: { label: "Done", cls: "bg-done-pill text-done-pill-foreground" },
};

export function StatusPill({ status, className }: { status: string; className?: string }) {
  const p = STATUS_PILL[status] ?? {
    label: status.replace(/_/g, " ").replace(/^\w/, (c) => c.toUpperCase()),
    cls: "bg-secondary text-muted-foreground",
  };
  return (
    <span
      className={cn(
        "inline-flex shrink-0 items-center rounded-full px-2.5 py-0.5 text-xs font-semibold",
        p.cls,
        className
      )}
    >
      {p.label}
    </span>
  );
}

export function initials(name: string): string {
  return name
    .split(" ")
    .filter(Boolean)
    .slice(0, 2)
    .map((p) => p[0].toUpperCase())
    .join("");
}

export function relativeTime(iso: string): string {
  const diff = Date.now() - new Date(iso).getTime();
  const mins = Math.floor(diff / 60_000);
  if (mins < 1) return "just now";
  if (mins < 60) return `${mins}m ago`;
  const hours = Math.floor(mins / 60);
  if (hours < 24) return `${hours}h ago`;
  const days = Math.floor(hours / 24);
  if (days < 30) return `${days}d ago`;
  return new Date(iso).toLocaleDateString();
}
