"use client";

import Link from "next/link";
import { cn } from "@/lib/utils/cn";
import { usePathname } from "next/navigation";
import { activeNavItem } from "@/lib/nav";
import { useBreadcrumbStore, type Crumb } from "@/lib/store/breadcrumb-store";

/**
 * Where you are: the nav item that owns this page, then whatever the page adds
 * (an agent's name, a project, a tab). The last crumb is the current page.
 */
export function Breadcrumbs() {
  const pathname = usePathname();
  const trail = useBreadcrumbStore((s) => s.trail);
  const item = activeNavItem(pathname);

  const root: Crumb | null = pathname.startsWith("/chat")
    ? { label: "Chat", href: "/chat" }
    : item
      ? { label: item.crumb ?? item.label, href: item.href }
      : null;
  const page = [...(root ? [root] : []), ...trail];
  if (page.length === 0) return null;
  // Home is the root of every trail, so Home itself is not repeated.
  const home: Crumb = { label: "Home", href: "/panel/dashboard" };
  const crumbs: Crumb[] = page[0]?.href === home.href ? page : [home, ...page];

  return (
    <nav aria-label="Breadcrumb" className="min-w-0 flex-1">
      <ol className="flex min-w-0 items-center gap-1.5 text-sm">
        {crumbs.map((c, i) => {
          const last = i === crumbs.length - 1;
          return (
            <li key={`${c.label}-${i}`} className={cn("flex min-w-0 items-center gap-1.5", i === 0 && crumbs.length > 1 && "hidden sm:flex")}>
              {i > 0 && <span aria-hidden className={cn("shrink-0 text-muted-foreground/70", i === 1 && "hidden sm:inline")}>/</span>}
              {last || !c.href ? (
                <span
                  aria-current={last ? "page" : undefined}
                  className={last ? "truncate font-semibold text-foreground" : "truncate text-muted-foreground"}
                >
                  {c.label}
                </span>
              ) : (
                <Link
                  href={c.href}
                  className="truncate rounded text-muted-foreground hover:text-foreground hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                >
                  {c.label}
                </Link>
              )}
            </li>
          );
        })}
      </ol>
    </nav>
  );
}
