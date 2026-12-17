import Link from "next/link";
import { archiveHref, weekLabel, type ArchiveWeek } from "@/lib/blog-archive";
import { CountBadge, SidebarHeading, rowLinkClass } from "./parts";

/** The newest Monday-start weeks that have posts, each linking to its week archive. */
export function RecentWeeks({ weeks, activeWeek }: { weeks: ArchiveWeek[]; activeWeek?: string }) {
  if (!weeks.length) return null;
  return (
    <nav aria-label="Recent weeks">
      <SidebarHeading>Recent weeks</SidebarHeading>
      <ul className="space-y-0.5">
        {weeks.map((w) => {
          const active = w.start === activeWeek;
          return (
            <li key={w.start}>
              <Link
                href={archiveHref({ week: w.start })}
                aria-current={active ? "page" : undefined}
                className={rowLinkClass(active)}
              >
                <span className="truncate">{weekLabel(w.start)}</span>
                <CountBadge count={w.count} active={active} />
              </Link>
            </li>
          );
        })}
      </ul>
    </nav>
  );
}
