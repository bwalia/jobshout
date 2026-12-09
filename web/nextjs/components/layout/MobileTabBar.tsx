"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { Bot, Home, Kanban, MessageSquare, Play } from "lucide-react";
import { activeNavItem } from "@/lib/nav";
import { useUiStore } from "@/lib/store/ui-store";
import { cn } from "@/lib/utils/cn";

const TABS = [
  { id: "dashboard", label: "Home", href: "/panel/dashboard", icon: Home },
  { id: "tasks", label: "Tasks", href: "/panel/tasks", icon: Kanban },
  { id: "agents", label: "Agents", href: "/panel/agents", icon: Bot },
  { id: "chat", label: "Chats", href: "/chat", icon: MessageSquare },
] as const;

/** Phones only (below 768px): the four places people go most, and Run a task in the middle. */
export function MobileTabBar() {
  const pathname = usePathname();
  const openRunDialog = useUiStore((s) => s.openRunDialog);
  const activeId = pathname.startsWith("/chat") ? "chat" : activeNavItem(pathname)?.id;

  const tab = (t: (typeof TABS)[number]) => {
    const active = activeId === t.id;
    const Icon = t.icon;
    return (
      <Link
        key={t.id}
        href={t.href}
        aria-current={active ? "page" : undefined}
        className={cn(
          "flex min-h-[52px] flex-1 flex-col items-center justify-center gap-0.5 text-[0.75rem] font-medium",
          active ? "text-primary" : "text-muted-foreground hover:text-foreground"
        )}
      >
        <Icon className="h-5 w-5" aria-hidden />
        {t.label}
      </Link>
    );
  };

  return (
    <nav
      aria-label="Quick links"
      className="fixed inset-x-0 bottom-0 z-30 flex items-stretch border-t border-border bg-card pb-[env(safe-area-inset-bottom)] md:hidden"
    >
      {tab(TABS[0])}
      {tab(TABS[1])}
      <div className="flex flex-1 items-center justify-center">
        <button
          type="button"
          onClick={() => openRunDialog()}
          aria-label="Run a task"
          className="-mt-5 flex h-14 w-14 items-center justify-center rounded-full bg-primary text-primary-foreground shadow-card-hover ring-4 ring-background focus-visible:outline-none focus-visible:ring-ring"
        >
          <Play className="h-5 w-5 fill-current" aria-hidden />
        </button>
      </div>
      {tab(TABS[2])}
      {tab(TABS[3])}
    </nav>
  );
}
