"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import * as Popover from "@radix-ui/react-popover";
import { Bell, Bot, ChevronDown, History, ListPlus, MessageSquare, Play, Plus } from "lucide-react";
import { NEW_TASK_HREF } from "@/lib/nav";
import { ago } from "@/lib/jobs";
import { useAgents } from "@/lib/hooks/useAgents";
import { useChatSessions } from "@/lib/hooks/useChat";
import { sessionTitle } from "@/lib/types/chat";
import { useRunFailures } from "@/lib/hooks/useRunFailures";
import { useUiStore } from "@/lib/store/ui-store";
import { runsHubHref, taskResultHref } from "@/lib/run-links";
import { cn } from "@/lib/utils/cn";

const iconButton =
  "relative flex h-10 w-10 shrink-0 items-center justify-center rounded-button text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring";

const menuItem =
  "flex min-h-10 cursor-pointer items-center gap-2.5 rounded-md px-3 py-2 text-sm font-medium outline-none data-[highlighted]:bg-primary-tint data-[highlighted]:text-primary";

function relative(at: string): string {
  const mins = Math.round((Date.now() - Date.parse(at)) / 60000);
  if (Number.isNaN(mins)) return "";
  if (mins < 60) return `${Math.max(mins, 1)}m ago`;
  const h = Math.round(mins / 60);
  return h < 24 ? `${h}h ago` : `${Math.round(h / 24)}d ago`;
}

/** The bell: runs that failed and still need attention (the same list as Home's "Needs attention"). */
export function NotificationsButton() {
  const { failures } = useRunFailures();
  const n = failures.length;
  const label = n > 0 ? `Notifications: ${n} failed run${n === 1 ? "" : "s"}` : "Notifications";
  return (
    <Popover.Root>
      <Popover.Trigger asChild>
        <button type="button" className={iconButton} aria-label={label} title={label}>
          <Bell className="h-[18px] w-[18px]" aria-hidden />
          {n > 0 && (
            <span
              aria-hidden
              className="absolute right-1.5 top-1.5 inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-destructive px-1 text-[0.625rem] font-bold leading-none text-destructive-foreground"
            >
              {n > 9 ? "9+" : n}
            </span>
          )}
        </button>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          align="end"
          sideOffset={6}
          className="z-[60] w-80 rounded-card border border-border bg-popover p-2 text-popover-foreground shadow-card-hover"
        >
          <p className="px-2 pb-1.5 pt-1 text-sm font-semibold">Notifications</p>
          {n === 0 ? (
            <p className="px-2 pb-2 text-sm text-muted-foreground">Nothing needs your attention.</p>
          ) : (
            <ul className="max-h-80 overflow-y-auto">
              {failures.slice(0, 6).map((f) => (
                <li key={f.key}>
                  <Popover.Close asChild>
                    <Link
                      href={f.taskId ? taskResultHref(f.taskId, f.runId) : runsHubHref({ failed: true })}
                      className="block rounded-md px-2 py-2 hover:bg-secondary"
                    >
                      <span className="block truncate text-sm font-medium">{f.title}</span>
                      <span className="block truncate text-xs text-destructive">
                        {f.error} · {relative(f.at)}
                      </span>
                    </Link>
                  </Popover.Close>
                </li>
              ))}
            </ul>
          )}
          <Popover.Close asChild>
            <Link
              href={runsHubHref({ failed: true })}
              className="mt-1 block rounded-md px-2 py-2 text-sm font-medium text-primary hover:bg-secondary"
            >
              All failed runs →
            </Link>
          </Popover.Close>
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}

/** "+ New ▾": new chat, agent or task. */
export function NewMenu() {
  const router = useRouter();
  return (
    <DropdownMenu.Root>
      <DropdownMenu.Trigger asChild>
        <button
          type="button"
          className="inline-flex h-10 shrink-0 items-center gap-1.5 rounded-button border border-border bg-card px-3 text-sm font-semibold text-foreground hover:bg-secondary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          aria-label="New: chat, agent or task"
        >
          <Plus className="h-4 w-4" aria-hidden />
          <span className="hidden sm:inline">New</span>
          <ChevronDown className="hidden h-3.5 w-3.5 text-muted-foreground sm:block" aria-hidden />
        </button>
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content
          align="end"
          sideOffset={6}
          className="z-[60] min-w-[12rem] rounded-xl border border-border bg-popover p-1 text-popover-foreground shadow-card-hover"
        >
          <DropdownMenu.Item className={menuItem} onSelect={() => router.push("/chat")}>
            <MessageSquare className="h-4 w-4 text-muted-foreground" aria-hidden /> New chat
          </DropdownMenu.Item>
          <DropdownMenu.Item className={menuItem} onSelect={() => router.push("/panel/agents?new=1")}>
            <Bot className="h-4 w-4 text-muted-foreground" aria-hidden /> New agent
          </DropdownMenu.Item>
          <DropdownMenu.Item className={menuItem} onSelect={() => router.push(NEW_TASK_HREF)}>
            <ListPlus className="h-4 w-4 text-muted-foreground" aria-hidden /> New task
          </DropdownMenu.Item>
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  );
}

/** The one primary action on every screen. */
export function RunTaskButton({ className }: { className?: string }) {
  const openRunDialog = useUiStore((s) => s.openRunDialog);
  return (
    <button
      type="button"
      onClick={() => openRunDialog()}
      className={cn(
        "inline-flex h-10 shrink-0 items-center gap-1.5 rounded-button bg-primary px-3.5 text-sm font-semibold text-primary-foreground hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2",
        className
      )}
      title="Run a task (⌘K, then Run an agent)"
    >
      <Play className="h-3.5 w-3.5 fill-current" aria-hidden />
      Run a task
    </button>
  );
}

const outlineButton =
  "inline-flex h-10 shrink-0 items-center gap-1.5 rounded-button border border-border bg-card px-3 text-sm font-semibold text-foreground hover:bg-secondary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring";

/** Chat's "+ New chat": a fresh conversation, nothing else to choose. */
export function NewChatButton() {
  const router = useRouter();
  return (
    <button
      type="button"
      onClick={() => router.push("/chat")}
      className="inline-flex h-10 shrink-0 items-center gap-1.5 rounded-button bg-[#1f3550] px-3.5 text-sm font-semibold text-white hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 dark:bg-primary dark:text-primary-foreground"
      aria-label="New chat"
    >
      <Plus className="h-4 w-4" aria-hidden />
      <span className="hidden sm:inline">New chat</span>
    </button>
  );
}

/** Chat's "Recent chats": every past conversation, newest first. */
export function RecentChatsButton() {
  const sessionsQuery = useChatSessions();
  const agentsQuery = useAgents({ per_page: 100 });
  const sessions = [...(sessionsQuery.data?.data ?? [])].sort(
    (a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at)
  );
  const names = new Map((agentsQuery.data?.data ?? []).map((a) => [a.id, a.name]));
  return (
    <Popover.Root>
      <Popover.Trigger asChild>
        <button type="button" className={outlineButton} aria-label="Recent chats">
          <History className="h-4 w-4 text-muted-foreground" aria-hidden />
          <span className="hidden sm:inline">Recent chats</span>
        </button>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          align="end"
          sideOffset={6}
          className="z-[60] w-[22rem] max-w-[calc(100vw-1.5rem)] rounded-card border border-border bg-popover p-2 text-popover-foreground shadow-card-hover"
        >
          <p className="px-2 pb-1.5 pt-1 text-sm font-semibold">Recent chats</p>
          {sessionsQuery.isLoading ? (
            <p className="px-2 pb-2 text-sm text-muted-foreground">Loading…</p>
          ) : sessions.length === 0 ? (
            <p className="px-2 pb-2 text-sm text-muted-foreground">No conversations yet.</p>
          ) : (
            <ul className="max-h-96 overflow-y-auto">
              {sessions.map((s) => (
                <li key={s.id}>
                  <Popover.Close asChild>
                    <Link
                      href={`/chat?session=${s.id}`}
                      className="block rounded-md px-2 py-2 hover:bg-secondary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                    >
                      <span className="block truncate text-sm font-medium">{sessionTitle(s)}</span>
                      <span className="block truncate text-xs text-[#4b5563] dark:text-muted-foreground">
                        {(s.agent_id && names.get(s.agent_id)) || "JobShout"} · {ago(s.updated_at)}
                      </span>
                    </Link>
                  </Popover.Close>
                </li>
              ))}
            </ul>
          )}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
