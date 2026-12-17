"use client";

import { useEffect, useState, type MouseEvent } from "react";
import { ChevronDownIcon } from "@/components/icons";
import type { TocItem } from "@/lib/blog-archive";
import { SidebarHeading } from "./parts";

/** Which heading is in view: the last one whose top has passed the header. */
function useActiveHeading(toc: TocItem[]): string | null {
  const [active, setActive] = useState<string | null>(null);
  const key = toc.map((h) => h.id).join("\n");
  useEffect(() => {
    const els = (key ? key.split("\n") : [])
      .map((id) => document.getElementById(id))
      .filter((el): el is HTMLElement => el !== null);
    if (!els.length || typeof IntersectionObserver === "undefined") return;
    const visible = new Set<string>();
    const observer = new IntersectionObserver(
      (entries) => {
        for (const e of entries) {
          if (e.isIntersecting) visible.add(e.target.id);
          else visible.delete(e.target.id);
        }
        // The first heading in reading order that is on screen; when none
        // is, the last one above the viewport (we are inside its section).
        const onScreen = els.find((el) => visible.has(el.id));
        if (onScreen) {
          setActive(onScreen.id);
          return;
        }
        const above = els.filter((el) => el.getBoundingClientRect().top < 0);
        setActive(above.length ? above[above.length - 1].id : null);
      },
      // Ignore the sticky header at the top and the bottom half of the screen.
      { rootMargin: "-96px 0px -55% 0px" },
    );
    els.forEach((el) => observer.observe(el));
    return () => observer.disconnect();
  }, [key]);
  return active;
}

function jumpTo(e: MouseEvent<HTMLAnchorElement>, id: string, after?: () => void) {
  const el = document.getElementById(id);
  if (!el) return; // let the browser follow the plain #anchor
  e.preventDefault();
  const reduce = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  el.scrollIntoView({ behavior: reduce ? "auto" : "smooth", block: "start" });
  history.replaceState(null, "", `#${id}`);
  after?.();
}

function TocList({
  toc,
  active,
  onNavigate,
}: {
  toc: TocItem[];
  active: string | null;
  onNavigate?: () => void;
}) {
  return (
    <ul className="space-y-0.5">
      {toc.map((h) => {
        const current = h.id === active;
        return (
          <li key={h.id} className={h.level === 3 ? "pl-4" : undefined}>
            <a
              href={`#${h.id}`}
              onClick={(e) => jumpTo(e, h.id, onNavigate)}
              aria-current={current ? "true" : undefined}
              className={`flex min-h-11 items-center border-l-2 py-1.5 pl-3 pr-2 text-sm leading-snug transition-colors duration-200 lg:min-h-9 ${
                current
                  ? "border-shout font-semibold text-shout"
                  : "border-line text-mute hover:border-edge hover:text-ink"
              } ${h.level === 3 ? "text-[0.8125rem]" : ""}`}
            >
              {h.text}
            </a>
          </li>
        );
      })}
    </ul>
  );
}

/** The sidebar's "On this page" section (desktop). */
export function TableOfContents({ toc }: { toc: TocItem[] }) {
  const active = useActiveHeading(toc);
  if (toc.length < 2) return null;
  return (
    <nav aria-label="On this page">
      <SidebarHeading>On this page</SidebarHeading>
      <TocList toc={toc} active={active} />
    </nav>
  );
}

/** Collapsible "On this page" above the article body (below lg). */
export function MobileTableOfContents({ toc }: { toc: TocItem[] }) {
  const [open, setOpen] = useState(false);
  const active = useActiveHeading(toc);
  if (toc.length < 2) return null;
  return (
    <details
      open={open}
      onToggle={(e) => setOpen((e.currentTarget as HTMLDetailsElement).open)}
      className="group mt-8 rounded-card border border-line bg-surface"
    >
      <summary className="flex min-h-11 cursor-pointer list-none items-center justify-between gap-3 rounded-card px-4 py-2 text-sm font-semibold text-ink [&::-webkit-details-marker]:hidden">
        On this page
        <ChevronDownIcon className="h-4 w-4 text-mute transition-transform duration-200 group-open:rotate-180" />
      </summary>
      <nav aria-label="On this page" className="border-t border-line px-2 py-2">
        <TocList toc={toc} active={active} onNavigate={() => setOpen(false)} />
      </nav>
    </details>
  );
}
