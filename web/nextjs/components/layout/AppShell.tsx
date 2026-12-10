"use client";

import { Suspense } from "react";
import { usePathname } from "next/navigation";
import { Menu } from "lucide-react";
import { JobToasts } from "@/components/jobs/JobToasts";
import { RunAgentDialog } from "@/components/run/RunAgentDialog";
import { BetaBanner } from "./BetaBanner";
import { Breadcrumbs } from "./Breadcrumbs";
import { ChatSidebar } from "./ChatSidebar";
import { CommandPalette } from "./CommandPalette";
import { MobileTabBar } from "./MobileTabBar";
import { PanelFrame } from "./PanelFrame";
import { NewChatButton, NewMenu, NotificationsButton, RecentChatsButton, RunTaskButton } from "./TopBarActions";
import { useUiStore } from "@/lib/store/ui-store";
import { cn } from "@/lib/utils/cn";

function needsLegacyGutter(pathname: string): boolean {
  if (pathname.startsWith("/panel/")) return false;
  if (pathname === "/chat" || pathname.startsWith("/chat/")) return false;
  if (pathname.startsWith("/articles/")) return false;
  if (pathname.startsWith("/org-builder")) return false;
  if (pathname.startsWith("/workflows/") && pathname !== "/workflows") return false;
  if (pathname.includes("/knowledge")) return false;
  if (/^\/projects\/[^/]+$/.test(pathname)) return false;
  return true;
}

export function AppShell({ children }: { children: React.ReactNode }) {
  const { sidebarCollapsed, setMobileSidebarOpen } = useUiStore();
  const pathname = usePathname();
  const gutter = needsLegacyGutter(pathname);
  const ownsHeaderActions = pathname === "/panel/agents";
  // On Chat the message box is the way to run work: no Run a task, and
  // "New" only ever means a new chat.
  const onChat = pathname === "/chat";

  return (
    <div className="flex h-[100dvh] flex-col bg-background lg:h-screen">
      <Suspense fallback={null}>
        <ChatSidebar />
      </Suspense>

      <div
        className={cn(
          "flex min-h-0 flex-1 flex-col transition-[margin] duration-200",
          "lg:ml-[260px]",
          sidebarCollapsed && "lg:ml-[72px]"
        )}
      >
        <BetaBanner />
        <header className="sticky top-0 z-20 flex h-14 shrink-0 items-center gap-2 border-b border-border bg-card px-3 lg:px-6">
          {/* Below lg: opens the drawer. On desktop the burger lives in the sidebar. */}
          <button
            type="button"
            onClick={() => setMobileSidebarOpen(true)}
            className="flex h-10 w-10 shrink-0 items-center justify-center rounded-button text-muted-foreground hover:bg-secondary hover:text-foreground lg:hidden"
            aria-label="Open menu"
          >
            <Menu className="h-5 w-5" aria-hidden />
          </button>
          <Suspense fallback={null}>
            <Breadcrumbs />
          </Suspense>
          <div className="ml-auto" />
          <NotificationsButton />
          {/* The Agents page carries New agent and Run a task in its own header. */}
          {onChat && <RecentChatsButton />}
          {onChat && <NewChatButton />}
          {!ownsHeaderActions && !onChat && <NewMenu />}
          {/* One way to run any agent, from every screen. On phones it lives in the tab bar. */}
          {!ownsHeaderActions && !onChat && <RunTaskButton className="hidden md:inline-flex" />}
        </header>

        <main className="relative min-h-0 flex-1 overflow-y-auto pb-[calc(64px+env(safe-area-inset-bottom))] scrollbar-thin md:pb-0">
          <PanelFrame>
            <div className={cn("h-full min-h-0", gutter && "p-6")}>{children}</div>
          </PanelFrame>
        </main>
      </div>

      <MobileTabBar />
      <CommandPalette />
      <RunAgentDialog />
      <JobToasts />
    </div>
  );
}
