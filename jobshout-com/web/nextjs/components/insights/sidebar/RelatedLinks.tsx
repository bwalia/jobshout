import Link from "next/link";
import { ArrowRightIcon } from "@/components/icons";
import { dayLabel, type ArchivePost, type SitePage } from "@/lib/blog-archive";
import { KIND_META, isInsightKind } from "@/lib/insights";
import { SidebarHeading } from "./parts";

/** Posts (and a few site pages) related to the current article; hidden when nothing is. */
export function RelatedLinks({ posts, pages }: { posts: ArchivePost[]; pages: SitePage[] }) {
  if (!posts.length && !pages.length) return null;
  return (
    <nav aria-label="Related links">
      <SidebarHeading>Related</SidebarHeading>
      {posts.length ? (
        <ul className="space-y-1">
          {posts.map((p) => (
            <li key={p.slug}>
              <Link
                href={`/insights/${p.slug}`}
                className="group flex min-h-11 flex-col justify-center rounded-lg px-2 py-2 transition-colors duration-200 hover:bg-raised"
              >
                <span className="line-clamp-2 text-sm font-medium leading-snug text-ink group-hover:text-shout">
                  {p.title}
                </span>
                <span className="mt-1 text-xs text-mute">
                  {isInsightKind(p.kind) ? `${KIND_META[p.kind].label} · ` : ""}
                  <time dateTime={p.published_at}>{dayLabel(p.published_at)}</time>
                </span>
              </Link>
            </li>
          ))}
        </ul>
      ) : null}
      {pages.length ? (
        <ul className={`space-y-0.5 ${posts.length ? "mt-2 border-t border-line pt-2" : ""}`}>
          {pages.map((p) => (
            <li key={p.href}>
              <Link
                href={p.href}
                className="flex min-h-11 items-center justify-between gap-2 rounded-lg px-2 text-sm font-medium text-body transition-colors duration-200 hover:bg-raised hover:text-ink lg:min-h-9"
              >
                {p.label}
                <ArrowRightIcon className="h-4 w-4 shrink-0 text-mute" />
              </Link>
            </li>
          ))}
        </ul>
      ) : null}
    </nav>
  );
}
