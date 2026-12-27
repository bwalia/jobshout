"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import {
  Search,
  Pencil,
  Trash2,
  Menu,
  ChevronDown,
} from "lucide-react";
import { cn } from "@/lib/utils/cn";
import { sessionTitle, type ChatSession } from "@/lib/types/chat";
import {
  useChatSessions,
  useDeleteChatSession,
} from "@/lib/hooks/useChat";
import { useUiStore } from "@/lib/store/ui-store";
import { SidebarFooter } from "./SidebarFooter";
import { BrandLockup, BrandMark } from "@/components/brand/BrandMark";
import { SidebarCreditsCard } from "./SidebarCreditsCard";
import { panelFromPath, rememberPanelTransition } from "@/lib/panels";
import {
  NAV_BOTTOM,
  NAV_SECTIONS,
  activeNavItem,
  type NavItem,
} from "@/lib/nav";
import { usePhone } from "@/lib/phone/store";
import { useNavBadges } from "@/lib/hooks/useNavBadges";
import { useLocalState } from "@/lib/utils/local-state";

// Rows are 40px, the smallest comfortable touch target. The active item is a
// navy-tint pill with navy text, so nobody has to hunt for where they are.
function navItemClass(active: boolean, collapsed: boolean) {
  return cn(
    "flex min-h-10 w-full items-center gap-3 rounded-button px-3 py-2 text-sm leading-5 transition-colors",
    "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-1",
    collapsed && "h-10 w-10 justify-center px-0",
    active
      ? "bg-primary-tint font-semibold text-primary"
      : "font-medium text-sidebar-foreground hover:bg-sidebar-muted hover:text-foreground"
  );
}

/** How many chats the sidebar lists before "View all". */
const RECENT_CHATS = 5;

function formatCount(n: number): string {
  return n > 999 ? `${Math.floor(n / 1000)}k` : n.toLocaleString();
}

function NavLink({
  item,
  active,
  collapsed,
  failures,
  count,
  onNavigate,
}: {
  item: NavItem;
  active: boolean;
  collapsed: boolean;
  /** Red, shown in place of the count when above zero. */
  failures?: number;
  count?: number;
  onNavigate: (href: string) => void;
}) {
  const Icon = item.icon;
  const failed = (failures ?? 0) > 0;
  const shown = failed ? failures! : count;
  // The number is described, not named, so the link stays "Jobs" for
  // screen readers and tests alike.
  const descId = `nav-count-${item.id}`;
  const description = failed
    ? `${failures} failed`
    : count !== undefined
      ? `${count.toLocaleString()}${item.count === "jobs-running" ? " running" : ""}`
      : undefined;
  return (
    <Link
      href={item.href}
      title={collapsed ? item.label : undefined}
      aria-current={active ? "page" : undefined}
      aria-describedby={description ? descId : undefined}
      onClick={() => onNavigate(item.href)}
      className={cn(navItemClass(active, collapsed), "relative")}
    >
      <Icon className="h-4 w-4 shrink-0" aria-hidden />
      {!collapsed && <span className="min-w-0 flex-1 truncate">{item.label}</span>}
      {description && (
        <span id={descId} hidden>
          {description}
        </span>
      )}
      {shown !== undefined && (failed || !collapsed) && (
        <span
          aria-hidden
          className={cn(
            "inline-flex h-5 min-w-5 items-center justify-center rounded-full px-1.5 text-2xs font-semibold tabular-nums",
            failed
              ? "bg-destructive text-destructive-foreground"
              : active
                ? "bg-card text-primary"
                : "bg-secondary text-muted-foreground",
            collapsed && "absolute -right-1 -top-1"
          )}
        >
          {failed && shown > 99 ? "99+" : formatCount(shown)}
        </span>
      )}
    </Link>
  );
}

function SectionHeader({
  label,
  open,
  onToggle,
  controls,
}: {
  label: string;
  open: boolean;
  onToggle: () => void;
  controls: string;
}) {
  return (
    <button
      type="button"
      onClick={onToggle}
      aria-expanded={open}
      aria-controls={controls}
      className="mt-3 flex min-h-7 w-full items-center gap-1 rounded-md px-3 py-0.5 text-2xs font-semibold uppercase tracking-[0.08em] text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
    >
      <span className="flex-1 text-left">{label}</span>
      <ChevronDown className={cn("h-3.5 w-3.5 transition-transform", !open && "-rotate-90")} />
    </button>
  );
}

function SidebarBody({
  collapsed,
  onToggleCollapse,
  toggleLabel,
}: {
  collapsed: boolean;
  onToggleCollapse?: () => void;
  toggleLabel?: string;
}) {
  const router = useRouter();
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const activeSession = searchParams.get("session");
  const { chatTitleOverrides, setChatTitle, setCommandPaletteOpen } = useUiStore();
  const { badges, counts } = useNavBadges();
  const phoneOn = usePhone((s) => s.line !== "off");

  // Which sections are folded away, remembered per browser.
  const [closed, setClosed] = useLocalState<Record<string, boolean>>("jobshout-nav-sections", {});
  const [allChats, setAllChats] = useState(false);
  const toggle = (id: string) => setClosed((c) => ({ ...c, [id]: !c[id] }));

  const sessionsQuery = useChatSessions();
  const deleteSession = useDeleteChatSession();
  const sessions = useMemo(() => sessionsQuery.data?.data ?? [], [sessionsQuery.data]);
  const shownChats = allChats ? sessions : sessions.slice(0, RECENT_CHATS);
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const [renameDraft, setRenameDraft] = useState("");

  const activeItem = activeNavItem(pathname);
  const activePanel = panelFromPath(pathname);

  // Every section is on every page, but the menu scrolls between the search
  // and the pinned bottom items: on a laptop the Agents and Automation
  // sections sit below the fold. Keep the current page's item in view, and
  // fade the edge that has more items past it so the rest is discoverable.
  const navRef = useRef<HTMLElement>(null);
  const [more, setMore] = useState({ above: false, below: false });
  const measure = () => {
    const el = navRef.current;
    if (!el) return;
    const above = el.scrollTop > 4;
    const below = el.scrollTop + el.clientHeight < el.scrollHeight - 4;
    setMore((m) => (m.above === above && m.below === below ? m : { above, below }));
  };
  useEffect(() => {
    const el = navRef.current;
    if (!el) return;
    // Also when the menu changes height (the credits card loads after it):
    // the item that was in view can be pushed out.
    const keepCurrent = () => {
      el.querySelector<HTMLElement>('[aria-current="page"]')?.scrollIntoView({ block: "nearest" });
      measure();
    };
    keepCurrent();
    const ro = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(keepCurrent);
    ro?.observe(el);
    return () => ro?.disconnect();
  }, [pathname, collapsed, closed, sessions.length]);

  function markPanelNav(href: string) {
    rememberPanelTransition(activePanel, panelFromPath(href));
  }

  function startRename(s: ChatSession) {
    setRenamingId(s.id);
    setRenameDraft(chatTitleOverrides[s.id] ?? sessionTitle(s));
  }

  function commitRename() {
    if (renamingId && renameDraft.trim()) {
      setChatTitle(renamingId, renameDraft.trim());
    }
    setRenamingId(null);
  }

  const link = (item: NavItem) => (
    <NavLink
      key={item.id}
      item={item}
      // In a chat, the chat itself (under Chats) is the current page.
      active={activeItem?.id === item.id && !(item.id === "chat" && activeSession)}
      collapsed={collapsed}
      failures={item.badge ? badges[item.badge] : undefined}
      count={item.count ? counts[item.count] : undefined}
      onNavigate={markPanelNav}
    />
  );

  return (
    <aside
      id="app-sidebar"
      className={cn(
        "flex h-full flex-col overflow-x-hidden border-r border-sidebar-border bg-sidebar transition-[width] duration-200 ease-out",
        collapsed ? "w-[72px]" : "w-[260px]"
      )}
    >
      <div className={cn("flex shrink-0 flex-col gap-2 px-3 pb-2 pt-3", collapsed && "items-center")}>
        <div className={cn("flex items-center gap-1", collapsed ? "flex-col" : "justify-between")}>
          <Link
            href="/panel/dashboard"
            title="JobShout home"
            aria-label="JobShout home"
            onClick={() => markPanelNav("/panel/dashboard")}
            className={cn(
              "flex h-10 shrink-0 items-center rounded-button text-foreground hover:bg-sidebar-muted",
              collapsed ? "w-10 justify-center" : "px-1.5"
            )}
          >
            {collapsed ? <BrandMark size={26} /> : <BrandLockup />}
          </Link>
          {onToggleCollapse && (
            <button
              type="button"
              onClick={onToggleCollapse}
              className="flex h-10 w-10 shrink-0 items-center justify-center rounded-button text-sidebar-foreground transition-colors hover:bg-sidebar-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              aria-label={toggleLabel}
              aria-expanded={!collapsed}
              aria-controls="app-sidebar"
              title={toggleLabel}
            >
              <Menu className="h-5 w-5" aria-hidden />
            </button>
          )}
        </div>
        {!collapsed ? (
          <button
            type="button"
            onClick={() => setCommandPaletteOpen(true)}
            className="flex h-10 w-full items-center gap-2 rounded-button border border-sidebar-border bg-background/60 px-3 text-sm text-muted-foreground hover:border-input hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            aria-label="Search pages, agents, projects and tasks"
          >
            <Search className="h-4 w-4 shrink-0" aria-hidden />
            <span className="flex-1 truncate text-left">Search</span>
            <kbd className="rounded border border-sidebar-border bg-card px-1.5 font-mono text-2xs">⌘K</kbd>
          </button>
        ) : (
          <button
            type="button"
            onClick={() => setCommandPaletteOpen(true)}
            title="Search (⌘K)"
            aria-label="Search"
            className="flex h-10 w-10 items-center justify-center rounded-button text-sidebar-foreground hover:bg-sidebar-muted hover:text-foreground"
          >
            <Search className="h-5 w-5" aria-hidden />
          </button>
        )}
      </div>

      <div className="relative mt-1.5 flex min-h-0 flex-1 flex-col">
      <nav
        ref={navRef}
        onScroll={measure}
        aria-label="Main"
        className={cn(
          "flex min-h-0 flex-1 flex-col gap-px overflow-y-auto px-2 pb-2 scrollbar-thin",
          collapsed && "items-center"
        )}
      >
        {NAV_SECTIONS.map((section) => {
          const open = collapsed || !closed[section.id];
          const listId = `nav-section-${section.id}`;
          return (
            <div key={section.id} className={cn("flex flex-col gap-0.5", collapsed && "items-center")}>
              {collapsed ? (
                <div className="my-1.5 h-px w-8 bg-sidebar-border" aria-hidden />
              ) : (
                <SectionHeader
                  label={section.label}
                  open={open}
                  onToggle={() => toggle(section.id)}
                  controls={listId}
                />
              )}
              {open && (
                <div id={listId} className={cn("flex flex-col gap-0.5", collapsed && "items-center")}>
                  {section.items.filter((i) => !i.needs || phoneOn).map(link)}
                </div>
              )}
            </div>
          );
        })}

        {!collapsed && (
          <div className="flex flex-col gap-0.5">
            <SectionHeader
              label="Chats"
              open={!closed.chats}
              onToggle={() => toggle("chats")}
              controls="nav-section-chats"
            />
            {!closed.chats && (
              <div id="nav-section-chats" className="flex flex-col gap-0.5">
                {sessions.length === 0 && (
                  <p className="px-3 py-1.5 text-sm text-muted-foreground">No chats yet</p>
                )}
                <ul className="space-y-0.5">
                  {shownChats.map((s) => {
                    const active = pathname.startsWith("/chat") && activeSession === s.id;
                    const title = chatTitleOverrides[s.id] ?? sessionTitle(s);
                    return (
                      <li key={s.id} className="group relative">
                        {renamingId === s.id ? (
                          <input
                            autoFocus
                            value={renameDraft}
                            onChange={(e) => setRenameDraft(e.target.value)}
                            onBlur={commitRename}
                            onKeyDown={(e) => {
                              if (e.key === "Enter") commitRename();
                              if (e.key === "Escape") setRenamingId(null);
                            }}
                            aria-label="Chat name"
                            className="w-full rounded-md border border-ring bg-background px-2 py-1.5 text-sm outline-none"
                          />
                        ) : (
                          <Link
                            href={`/chat?session=${s.id}`}
                            aria-current={active ? "page" : undefined}
                            className={cn(
                              "block w-full truncate rounded-md px-3 py-1.5 pr-14 text-sm font-medium transition-colors",
                              "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                              active
                                ? "bg-sidebar-muted text-foreground"
                                : "text-sidebar-foreground hover:bg-sidebar-muted/70 hover:text-foreground"
                            )}
                          >
                            {title}
                          </Link>
                        )}
                        {renamingId !== s.id && (
                          <div
                            className={cn(
                              "absolute right-1 top-1/2 flex -translate-y-1/2 items-center gap-0.5",
                              !active &&
                                "opacity-0 group-hover:opacity-100 group-focus-within:opacity-100 focus-within:opacity-100"
                            )}
                          >
                            <button
                              type="button"
                              aria-label={`Rename ${title}`}
                              onClick={(e) => {
                                e.stopPropagation();
                                startRename(s);
                              }}
                              className="rounded p-1 text-muted-foreground hover:bg-background hover:text-foreground"
                            >
                              <Pencil className="h-3 w-3" />
                            </button>
                            <button
                              type="button"
                              aria-label={`Delete ${title}`}
                              onClick={(e) => {
                                e.stopPropagation();
                                if (confirm("Delete this chat permanently?")) {
                                  deleteSession.mutate(s.id, {
                                    onSuccess: () => {
                                      if (activeSession === s.id) router.push("/chat");
                                    },
                                  });
                                }
                              }}
                              className="rounded p-1 text-muted-foreground hover:bg-background hover:text-destructive"
                            >
                              <Trash2 className="h-3 w-3" />
                            </button>
                          </div>
                        )}
                      </li>
                    );
                  })}
                </ul>
                {sessions.length > RECENT_CHATS && (
                  <button
                    type="button"
                    onClick={() => setAllChats((v) => !v)}
                    className="rounded-md px-3 py-1 text-left text-sm font-medium text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    {allChats ? "Show fewer" : `View all ${sessions.length} chats`}
                  </button>
                )}
              </div>
            )}
          </div>
        )}
      </nav>
        {more.above && (
          <div aria-hidden className="pointer-events-none absolute inset-x-0 top-0 h-6 bg-gradient-to-b from-sidebar to-transparent" />
        )}
        {more.below && (
          <div
            aria-hidden
            data-testid="nav-more-below"
            className="pointer-events-none absolute inset-x-0 bottom-0 h-8 bg-gradient-to-t from-sidebar to-transparent"
          />
        )}
      </div>

      <div className={cn("flex shrink-0 flex-col gap-px border-t border-sidebar-border px-2 py-1.5", collapsed && "items-center")}>
        {NAV_BOTTOM.map(link)}
      </div>
      {!collapsed && <SidebarCreditsCard />}
      <SidebarFooter collapsed={collapsed} />
    </aside>
  );
}

export function ChatSidebar() {
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const {
    sidebarCollapsed,
    toggleSidebar,
    mobileSidebarOpen,
    setMobileSidebarOpen,
  } = useUiStore();

  useEffect(() => {
    setMobileSidebarOpen(false);
  }, [pathname, searchParams, setMobileSidebarOpen]);

  // Ctrl/Cmd+B toggles the sidebar (desktop) like most editors; never while
  // typing, where it means "bold".
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.shiftKey || e.altKey || e.key.toLowerCase() !== "b") return;
      const el = e.target as HTMLElement | null;
      if (el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName))) return;
      e.preventDefault();
      if (window.matchMedia("(min-width: 1024px)").matches) toggleSidebar();
      else setMobileSidebarOpen(!useUiStore.getState().mobileSidebarOpen);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [toggleSidebar, setMobileSidebarOpen]);

  // The mobile drawer closes on Escape and stops the page behind it scrolling.
  useEffect(() => {
    if (!mobileSidebarOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setMobileSidebarOpen(false);
    };
    window.addEventListener("keydown", onKey);
    const prev = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => {
      window.removeEventListener("keydown", onKey);
      document.body.style.overflow = prev;
    };
  }, [mobileSidebarOpen, setMobileSidebarOpen]);

  return (
    <>
      <div className="fixed left-0 top-0 z-30 hidden h-screen lg:block">
        <SidebarBody
          collapsed={sidebarCollapsed}
          onToggleCollapse={toggleSidebar}
          toggleLabel={sidebarCollapsed ? "Expand menu (Ctrl+B)" : "Collapse menu (Ctrl+B)"}
        />
      </div>

      {mobileSidebarOpen && (
        <div className="fixed inset-0 z-40 lg:hidden">
          <button
            type="button"
            className="absolute inset-0 bg-black/40"
            aria-label="Close sidebar"
            onClick={() => setMobileSidebarOpen(false)}
          />
          <div className="absolute left-0 top-0 h-full shadow-card-hover">
            <SidebarBody
              collapsed={false}
              onToggleCollapse={() => setMobileSidebarOpen(false)}
              toggleLabel="Close menu"
            />
          </div>
        </div>
      )}
    </>
  );
}
