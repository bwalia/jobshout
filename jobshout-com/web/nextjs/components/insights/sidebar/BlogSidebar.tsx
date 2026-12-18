import Link from "next/link";
import type { ReactNode } from "react";
import { ArrowRightIcon } from "@/components/icons";
import {
  ARCHIVE_BASE,
  buildArchiveTree,
  recentWeeks,
  type ArchivePost,
  type SitePage,
  type TocItem,
} from "@/lib/blog-archive";
import { BlogArchive, type ArchiveActive } from "./BlogArchive";
import { RecentWeeks } from "./RecentWeeks";
import { RelatedLinks } from "./RelatedLinks";
import { TableOfContents } from "./TableOfContents";

/**
 * The Insights sidebar: On this page, Blog archive, Recent weeks, the full
 * archive link and Related links, in that order, divided by hairlines.
 * Sticky and independently scrollable on desktop; stacks below the content
 * under lg (the page also shows the TOC above the article there).
 */
export function BlogSidebar({
  posts,
  toc = [],
  related = [],
  sitePages = [],
  active = {},
  expandYear,
  current = "page",
  children,
}: {
  posts: ArchivePost[];
  toc?: TocItem[];
  related?: ArchivePost[];
  sitePages?: SitePage[];
  active?: ArchiveActive;
  expandYear?: number;
  current?: "page" | "true";
  /** Anything after the standard sections (e.g. the newsletter signup). */
  children?: ReactNode;
}) {
  const tree = buildArchiveTree(posts);
  const weeks = recentWeeks(posts, 4);
  const sections: ReactNode[] = [];
  if (toc.length >= 2) {
    sections.push(
      <div key="toc" className="hidden lg:block">
        <TableOfContents toc={toc} />
      </div>,
    );
  }
  if (posts.length) {
    sections.push(
      <BlogArchive key="archive" tree={tree} active={active} expandYear={expandYear} current={current} />,
      <RecentWeeks key="weeks" weeks={weeks} activeWeek={active.week} />,
    );
  }
  sections.push(
    <Link
      key="full"
      href={ARCHIVE_BASE}
      className="flex min-h-11 items-center justify-between gap-2 rounded-lg px-2 text-sm font-semibold text-ink transition-colors duration-200 hover:bg-raised hover:text-shout"
    >
      View full archive
      <ArrowRightIcon className="h-4 w-4 shrink-0" />
    </Link>,
  );
  if (related.length || sitePages.length) {
    sections.push(<RelatedLinks key="related" posts={related} pages={sitePages} />);
  }

  return (
    <aside
      aria-label="Blog sidebar"
      className="min-w-0 lg:sticky lg:top-24 lg:max-h-[calc(100vh-7rem)] lg:self-start lg:overflow-y-auto lg:overscroll-contain lg:pb-4 lg:pr-1"
    >
      <div className="divide-y divide-line [&>*]:py-5 [&>*:first-child]:pt-0">
        {sections}
        {children ? <div>{children}</div> : null}
      </div>
    </aside>
  );
}
