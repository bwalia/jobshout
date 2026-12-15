import type { ReactNode } from "react";

/** Small upper-case section heading, matching the rest of the Insights UI. */
export function SidebarHeading({ children, id }: { children: ReactNode; id?: string }) {
  return (
    <h2 id={id} className="mb-2 text-xs font-semibold uppercase tracking-[0.16em] text-mute">
      {children}
    </h2>
  );
}

/** Pill count badge. */
export function CountBadge({ count, active = false }: { count: number; active?: boolean }) {
  return (
    <span
      className={`ml-auto inline-flex min-w-[1.75rem] shrink-0 items-center justify-center rounded-pill border px-2 py-0.5 text-[11px] font-semibold tabular-nums leading-none ${
        active ? "border-shout/40 bg-shout/10 text-shout" : "border-line bg-raised text-mute"
      }`}
    >
      <span className="sr-only">(</span>
      {count}
      <span className="sr-only">{count === 1 ? " post)" : " posts)"}</span>
    </span>
  );
}

/** A sidebar row link: 44px touch target, accent when active. */
export function rowLinkClass(active = false): string {
  return `flex min-h-11 min-w-0 flex-1 items-center gap-2 rounded-lg px-2 text-sm transition-colors duration-200 lg:min-h-9 ${
    active ? "font-semibold text-shout" : "text-body hover:bg-raised hover:text-ink"
  }`;
}
