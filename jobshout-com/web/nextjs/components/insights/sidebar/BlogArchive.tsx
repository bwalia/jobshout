"use client";

import Link from "next/link";
import { useId, useState } from "react";
import { ChevronDownIcon } from "@/components/icons";
import {
  archiveHref,
  monthLabel,
  monthName,
  weekLabel,
  type ArchiveTree,
} from "@/lib/blog-archive";
import { CountBadge, SidebarHeading, rowLinkClass } from "./parts";

export type ArchiveActive = { year?: number; month?: number; week?: string };

/**
 * This week / this month, then years (newest first) that expand to their
 * months. Every label is a real link to the archive; only the chevron
 * toggles. Collapsed months stay in the HTML (hidden), so crawlers see them.
 */
export function BlogArchive({
  tree,
  active = {},
  expandYear,
  current = "page",
}: {
  tree: ArchiveTree;
  active?: ArchiveActive;
  /** "page" on an archive listing; "true" when marking the article's own month. */
  current?: "page" | "true";
  /** The year open by default — the current article's year. */
  expandYear?: number;
}) {
  const base = useId();
  const [open, setOpen] = useState<Set<number>>(
    () => new Set(expandYear ? [expandYear] : tree.years.length ? [tree.years[0].year] : []),
  );
  const toggle = (year: number) =>
    setOpen((prev) => {
      const next = new Set(prev);
      if (next.has(year)) next.delete(year);
      else next.add(year);
      return next;
    });

  const { thisWeek, thisMonth } = tree;
  const weekActive = active.week === thisWeek.start;
  const monthActive = active.year === thisMonth.year && active.month === thisMonth.month && !active.week;

  return (
    <nav aria-label="Blog archive">
      <SidebarHeading>Blog archive</SidebarHeading>
      <ul className="space-y-0.5">
        <li>
          <p className="px-2 pt-1 text-[11px] font-medium uppercase tracking-[0.12em] text-mute">This week</p>
          {thisWeek.count ? (
            <Link
              href={archiveHref({ week: thisWeek.start })}
              aria-current={weekActive ? current : undefined}
              className={rowLinkClass(weekActive)}
            >
              <span className="truncate">{weekLabel(thisWeek.start)}</span>
              <CountBadge count={thisWeek.count} active={weekActive} />
            </Link>
          ) : (
            <span className="flex min-h-9 items-center gap-2 px-2 text-sm text-mute">
              <span className="truncate">{weekLabel(thisWeek.start)}</span>
              <CountBadge count={0} />
            </span>
          )}
        </li>
        <li>
          <p className="px-2 pt-2 text-[11px] font-medium uppercase tracking-[0.12em] text-mute">This month</p>
          {thisMonth.count ? (
            <Link
              href={archiveHref({ year: thisMonth.year, month: thisMonth.month })}
              aria-current={monthActive ? current : undefined}
              className={rowLinkClass(monthActive)}
            >
              <span className="truncate">{monthLabel(thisMonth.year, thisMonth.month)}</span>
              <CountBadge count={thisMonth.count} active={monthActive} />
            </Link>
          ) : (
            <span className="flex min-h-9 items-center gap-2 px-2 text-sm text-mute">
              <span className="truncate">{monthLabel(thisMonth.year, thisMonth.month)}</span>
              <CountBadge count={0} />
            </span>
          )}
        </li>
      </ul>

      {tree.years.length ? (
        <ul className="mt-3 space-y-0.5 border-t border-line pt-3">
          {tree.years.map((y) => {
            const expanded = open.has(y.year);
            const listId = `${base}-y${y.year}`;
            const yearActive = active.year === y.year && !active.month && !active.week;
            return (
              <li key={y.year}>
                <div className="flex items-center gap-1">
                  <button
                    type="button"
                    onClick={() => toggle(y.year)}
                    aria-expanded={expanded}
                    aria-controls={listId}
                    aria-label={`${expanded ? "Collapse" : "Expand"} ${y.year}`}
                    className="flex h-11 w-11 shrink-0 items-center justify-center rounded-lg text-mute transition-colors duration-200 hover:bg-raised hover:text-ink lg:h-9 lg:w-9"
                  >
                    <ChevronDownIcon
                      className={`h-4 w-4 transition-transform duration-200 motion-reduce:transition-none ${expanded ? "" : "-rotate-90"}`}
                    />
                  </button>
                  <Link
                    href={archiveHref({ year: y.year })}
                    aria-current={yearActive ? current : undefined}
                    className={rowLinkClass(yearActive)}
                  >
                    <span className="font-semibold">{y.year}</span>
                    <CountBadge count={y.count} active={yearActive} />
                  </Link>
                </div>
                <ul id={listId} hidden={!expanded} className="ml-11 space-y-0.5 lg:ml-9">
                  {y.months.map((m) => {
                    const monthIsActive = active.year === y.year && active.month === m.month && !active.week;
                    return (
                      <li key={m.month}>
                        <Link
                          href={archiveHref({ year: y.year, month: m.month })}
                          aria-current={monthIsActive ? current : undefined}
                          className={rowLinkClass(monthIsActive)}
                        >
                          <span className="truncate">{monthName(m.month)}</span>
                          <CountBadge count={m.count} active={monthIsActive} />
                        </Link>
                      </li>
                    );
                  })}
                </ul>
              </li>
            );
          })}
        </ul>
      ) : null}
    </nav>
  );
}
