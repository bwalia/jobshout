"use client";

import { isNewAgent } from "@/lib/hooks/useAgentUsage";
import Link from "next/link";
import { MoreHorizontal, Star } from "lucide-react";
import { providerName } from "@/components/agent/ModelPicker";
import type { AgentCategory } from "@/lib/agents/categories";
import { agentHref, askInChatHref } from "@/lib/agents/links";
import type { AgentRunStats } from "@/lib/hooks/useRunFailures";
import type { Agent } from "@/lib/types/agent";
import { cn } from "@/lib/utils/cn";

export function isLive(agent: Agent): boolean {
  return agent.status === "active" || agent.status === "idle";
}

/** The model badge text, or "" when the agent uses the platform default. */
export function modelBadge(agent: Agent): string {
  if (agent.model_provider === "auto") return "Automatic model";
  if (!agent.model_provider && !agent.model_name) return "";
  return [providerName(agent.model_provider ?? ""), agent.model_name || "provider default"]
    .filter(Boolean)
    .join(" · ");
}

export function relativeTime(at: string): string {
  const mins = Math.round((Date.now() - Date.parse(at)) / 60000);
  if (Number.isNaN(mins)) return "";
  if (mins < 1) return "just now";
  if (mins < 60) return `${mins}m ago`;
  const hours = Math.round(mins / 60);
  if (hours < 24) return `${hours}h ago`;
  const days = Math.round(hours / 24);
  if (days < 30) return `${days}d ago`;
  return `${Math.round(days / 30)}mo ago`;
}

export interface AgentCardProps {
  agent: Agent;
  category: AgentCategory;
  stats?: AgentRunStats;
  /** Where the name goes: the Workspace for specialists, else the profile. */
  href: string;
  pinned: boolean;
  onTogglePin: () => void;
  onRun: () => void;
  layout: "card" | "row";
}

const badge = "inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium";
const secondaryText = "text-[#4b5563] dark:text-muted-foreground";

function Badges({ agent, stats }: { agent: Agent; stats?: AgentRunStats }) {
  const live = isLive(agent);
  const model = modelBadge(agent);
  const last = stats?.last;
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      {!live && (
        <span className={cn(badge, "bg-slate-200 text-slate-800 dark:bg-muted dark:text-foreground")}>
          {agent.status === "paused" ? "Paused" : "Offline"}
        </span>
      )}
      {model && (
        <Link
          href={agentHref(agent.id, "models")}
          title="Change model"
          className={cn(badge, "max-w-full truncate bg-[#eef2f7] text-[#1f3550] hover:underline dark:bg-primary-tint dark:text-primary")}
        >
          {model}
        </Link>
      )}
      {stats && stats.failed > 0 && (
        <span className={cn(badge, "bg-red-100 text-red-800 dark:bg-destructive/15 dark:text-destructive")}>
          ⚠ {stats.failed} failed run{stats.failed === 1 ? "" : "s"}
        </span>
      )}
      {last ? (
        <span className={cn("text-xs", secondaryText)}>
          {last.status === "running" ? "Running now" : `Used ${relativeTime(last.at)}`}
        </span>
      ) : live && isNewAgent(agent) ? (
        <span className={cn(badge, "bg-emerald-100 text-emerald-800 dark:bg-status-done/15 dark:text-status-done")}>
          ✨ New — try it
        </span>
      ) : null}
    </div>
  );
}

function Actions({ agent, stats, onRun, compact }: { agent: Agent; stats?: AgentRunStats; onRun: () => void; compact?: boolean }) {
  const live = isLive(agent);
  const neverRun = !stats?.last;
  const btn = "inline-flex h-9 items-center justify-center gap-1 rounded-lg px-3 text-sm font-semibold focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring";
  return (
    <div className={cn("flex items-center gap-2", !compact && "w-full")}>
      <button
        type="button"
        onClick={onRun}
        disabled={!live}
        title={live ? undefined : "This agent is not live, so it can't run"}
        className={cn(
          btn,
          !compact && "flex-1",
          "bg-[#1f3550] text-white hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-50 dark:bg-primary dark:text-primary-foreground"
        )}
      >
        {neverRun ? "▶ Try it" : "▶ Run"}
      </button>
      <Link
        href={askInChatHref(agent.name)}
        className={cn(btn, "border border-[#e4e2dc] bg-white text-[#1f3550] hover:bg-[#f6f5f1] dark:border-border dark:bg-card dark:text-foreground dark:hover:bg-muted")}
      >
        💬 Chat
      </Link>
      <Link
        href={agentHref(agent.id, "workspace")}
        aria-label={`Open ${agent.name} Workspace`}
        title="Open Workspace"
        className={cn(btn, "w-9 px-0 border border-[#e4e2dc] bg-white text-[#1f3550] hover:bg-[#f6f5f1] dark:border-border dark:bg-card dark:text-foreground dark:hover:bg-muted")}
      >
        <MoreHorizontal className="h-4 w-4" aria-hidden />
      </Link>
    </div>
  );
}

export function AgentCard({ agent, category, stats, href, pinned, onTogglePin, onRun, layout }: AgentCardProps) {
  const showRole = agent.role.trim() && agent.role.trim().toLowerCase() !== agent.name.trim().toLowerCase();
  const description = agent.description?.trim() || agent.role;

  const star = (
    <button
      type="button"
      onClick={onTogglePin}
      aria-pressed={pinned}
      aria-label={pinned ? `Unpin ${agent.name}` : `Pin ${agent.name}`}
      title={pinned ? "Unpin" : "Pin to the top"}
      className="shrink-0 rounded-md p-1 text-[#4b5563] hover:bg-[#f6f5f1] hover:text-amber-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring dark:text-muted-foreground dark:hover:bg-muted"
    >
      <Star className={cn("h-4 w-4", pinned && "fill-amber-400 text-amber-500")} aria-hidden />
    </button>
  );

  const identity = (
    <div className="flex min-w-0 items-center gap-3">
      <span
        aria-hidden
        className={cn("flex h-10 w-10 shrink-0 items-center justify-center rounded-xl text-xl", category.tile)}
      >
        {category.emoji}
      </span>
      <div className="min-w-0">
        <Link
          href={href}
          className="block truncate font-semibold text-foreground hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          {agent.name}
        </Link>
        <p className={cn("truncate text-xs", secondaryText)}>
          {category.name}
          {showRole ? ` · ${agent.role}` : ""}
        </p>
      </div>
    </div>
  );

  const shell =
    "border border-[#e4e2dc] bg-white transition-[border-color,box-shadow] hover:border-[#1f3550]/60 hover:shadow-[0_6px_20px_rgba(31,53,80,0.10)] dark:border-border dark:bg-card dark:hover:border-primary/60";

  if (layout === "row") {
    return (
      // Phone: stacked. Tablet: name and buttons, then description and
      // badges. Desktop: one line — name | description | badges | buttons.
      <li
        className={cn(
          shell,
          "grid items-center gap-x-4 gap-y-2 rounded-[14px] px-4 py-3",
          "md:grid-cols-[minmax(0,1fr)_auto] xl:grid-cols-[260px_minmax(0,1fr)_240px_auto]"
        )}
      >
        <div className="flex min-w-0 items-center gap-1 md:order-1 xl:order-none">
          {star}
          {identity}
        </div>
        <p className={cn("line-clamp-2 text-sm md:order-3 xl:order-none", secondaryText)}>{description}</p>
        <div className="md:order-4 md:flex md:justify-end xl:order-none">
          <Badges agent={agent} stats={stats} />
        </div>
        <div className="md:order-2 md:justify-self-end xl:order-none">
          <Actions agent={agent} stats={stats} onRun={onRun} compact />
        </div>
      </li>
    );
  }

  return (
    <li className={cn(shell, "flex flex-col gap-3 rounded-[14px] p-[18px]")}>
      <div className="flex items-start justify-between gap-2">
        {identity}
        {star}
      </div>
      <p className={cn("line-clamp-2 min-h-[2.5rem] text-sm", secondaryText)}>{description}</p>
      <Badges agent={agent} stats={stats} />
      <div className="mt-auto pt-1">
        <Actions agent={agent} stats={stats} onRun={onRun} />
      </div>
    </li>
  );
}
