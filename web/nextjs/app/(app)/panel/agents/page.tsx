"use client";

import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { AlertTriangle, Bot, Download, LayoutGrid, List, Loader2, MessageSquare, Plus, Search } from "lucide-react";
import { CreateAgentDialog } from "@/components/agent/CreateAgentDialog";
import { ImportAgentPackageDialog } from "@/components/agent/ImportAgentPackageDialog";
import { AgentCard, modelBadge } from "@/components/agents/AgentCard";
import { ADMIN_INFRA, categoryOf, type AgentCategory } from "@/lib/agents/categories";
import { useOrganization } from "@/lib/hooks/useOrganization";
import { agentHref } from "@/lib/agents/links";
import { hasAgentClient } from "@/lib/agents/specialist";
import { useAgents } from "@/lib/hooks/useAgents";
import { usePinnedAgents } from "@/lib/hooks/usePinnedAgents";
import { useRunFailures } from "@/lib/hooks/useRunFailures";
import { useAgentUsage, withLastUse } from "@/lib/hooks/useAgentUsage";
import { useUiStore } from "@/lib/store/ui-store";
import type { Agent } from "@/lib/types/agent";
import { cn } from "@/lib/utils/cn";

type SortKey = "recent" | "name" | "failures";
type View = "cards" | "list";

const VIEW_KEY = "jobshout.agents-view";

const secondaryBtn =
  "inline-flex h-10 items-center gap-1.5 rounded-lg border border-[#e4e2dc] bg-white px-3.5 text-sm font-medium text-[#1f3550] hover:bg-[#f6f5f1] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring dark:border-border dark:bg-card dark:text-foreground dark:hover:bg-muted";
const primaryBtn =
  "inline-flex h-10 items-center gap-1.5 rounded-lg bg-[#1f3550] px-3.5 text-sm font-semibold text-white hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 dark:bg-primary dark:text-primary-foreground";

// Four columns at most, never narrower than 280px: 4 on desktop, 2 on a
// tablet, 1 on a phone.
const GRID =
  "grid gap-4 [grid-template-columns:repeat(auto-fill,minmax(max(280px,calc((100%_-_3rem)/4)),1fr))]";

/**
 * Agents: every agent as a card (or a compact row), built from the agents
 * data alone. Categories are detected, never listed per agent; Run, Chat and
 * the Workspace are one click from each card.
 */
function profileHref(agent: Agent): string {
  // Specialists with a Workspace client open there so work starts in ≤2 clicks.
  return hasAgentClient(agent.metadata?.builtin)
    ? agentHref(agent.id, "workspace")
    : agentHref(agent.id);
}

export default function AgentsPage() {
  const router = useRouter();
  const { data, isLoading, isError, refetch } = useAgents({ per_page: 100 });
  const { byAgent: sampled } = useRunFailures();
  const used = useAgentUsage();
  // Failures as sampled before; last use from every job the user started.
  const byAgent = useMemo(() => {
    const m = new Map(sampled);
    used.forEach((u, id) => {
      const s = withLastUse(m.get(id), u);
      if (s) m.set(id, s);
    });
    return m;
  }, [sampled, used]);
  const { pinned, toggle } = usePinnedAgents();
  const openRunDialog = useUiStore((s) => s.openRunDialog);
  const [query, setQuery] = useState("");
  const [category, setCategory] = useState("All");
  const [sort, setSort] = useState<SortKey>("recent");
  const [view, setView] = useState<View>("cards");
  const [createOpen, setCreateOpen] = useState(false);
  const [importOpen, setImportOpen] = useState(false);

  // ?new=1 (the palette's "New agent") and ?import=1 open their dialogs.
  // Read once from the location rather than useSearchParams, which on this
  // static route would need a Suspense boundary that can remount the page
  // (and an open dialog) while it hydrates.
  useEffect(() => {
    const q = new URLSearchParams(window.location.search);
    if (q.get("new") === "1") setCreateOpen(true);
    if (q.get("import") === "1") setImportOpen(true);
    try {
      if (window.localStorage.getItem(VIEW_KEY) === "list") setView("list");
    } catch {
      // No storage: cards, the default.
    }
  }, []);

  function chooseView(v: View) {
    setView(v);
    try {
      window.localStorage.setItem(VIEW_KEY, v);
    } catch {
      // Private mode: the choice lasts until the page closes.
    }
  }

  // An organisation can hide the Admin / Infra specialists (Settings).
  const { data: org } = useOrganization();
  const hideAdmin = Boolean(org?.settings?.hide_admin_agents);
  const all = useMemo(
    () => (data?.data ?? []).filter((a) => !hideAdmin || categoryOf(a).name !== ADMIN_INFRA.name),
    [data, hideAdmin]
  );
  const categories = useMemo(() => {
    const m = new Map<string, AgentCategory>();
    for (const a of all) m.set(a.id, categoryOf(a));
    return m;
  }, [all]);

  // Chips: every category present, most agents first, Other last.
  const chips = useMemo(() => {
    const counts = new Map<string, number>();
    for (const c of Array.from(categories.values())) counts.set(c.name, (counts.get(c.name) ?? 0) + 1);
    const list = Array.from(counts.entries()).sort((a, b) => {
      if (a[0] === "Other") return 1;
      if (b[0] === "Other") return -1;
      return b[1] - a[1] || a[0].localeCompare(b[0]);
    });
    return [["All", all.length] as [string, number], ...list];
  }, [categories, all.length]);

  // A chip that no longer exists (its last agent deleted) falls back to All.
  const activeCategory = chips.some(([name]) => name === category) ? category : "All";

  const visible = useMemo(() => {
    const q = query.trim().toLowerCase();
    const filtered = all.filter((a) => {
      const cat = categories.get(a.id)?.name ?? "Other";
      if (activeCategory !== "All" && cat !== activeCategory) return false;
      if (!q) return true;
      return [a.name, a.role, a.description ?? "", cat, modelBadge(a), a.model_name ?? "", a.model_provider ?? ""]
        .join(" ")
        .toLowerCase()
        .includes(q);
    });
    const lastAt = (a: Agent) => byAgent.get(a.id)?.last?.at ?? "";
    return filtered.sort((a, b) => {
      if (sort === "failures") {
        const d = (byAgent.get(b.id)?.failed ?? 0) - (byAgent.get(a.id)?.failed ?? 0);
        if (d) return d;
      } else if (sort === "recent") {
        const d = lastAt(b).localeCompare(lastAt(a));
        if (d) return d;
      }
      return a.name.localeCompare(b.name);
    });
  }, [all, categories, activeCategory, query, sort, byAgent]);

  const pinnedAgents = visible.filter((a) => pinned.has(a.id));
  const rest = visible.filter((a) => !pinned.has(a.id));
  const filtering = query.trim() !== "" || activeCategory !== "All";

  function clearFilters() {
    setQuery("");
    setCategory("All");
  }

  function section(title: string, agents: Agent[]) {
    if (agents.length === 0) return null;
    return (
      <section aria-label={title} className="space-y-3">
        <h2 className="text-sm font-semibold text-[#1f2937] dark:text-foreground">{title}</h2>
        <ul className={view === "cards" ? GRID : "space-y-2"}>
          {agents.map((a) => (
            <AgentCard
              key={a.id}
              agent={a}
              category={categories.get(a.id) ?? categoryOf(a)}
              stats={byAgent.get(a.id)}
              href={profileHref(a)}
              pinned={pinned.has(a.id)}
              onTogglePin={() => toggle(a.id)}
              onRun={() => openRunDialog(a.id)}
              layout={view === "cards" ? "card" : "row"}
            />
          ))}
        </ul>
      </section>
    );
  }

  return (
    <div className="min-h-full space-y-5 bg-[#f6f5f1] p-4 sm:p-6 dark:bg-background">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h1 className="text-2xl">Agents</h1>
          <p className="mt-1 text-sm text-[#4b5563] dark:text-muted-foreground">
            Pick an agent and press Run to give it a task, or Chat to ask it questions.
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <button type="button" onClick={() => setImportOpen(true)} className={secondaryBtn}>
            <Download className="h-4 w-4" aria-hidden /> Import
          </button>
          <button type="button" onClick={() => setCreateOpen(true)} className={primaryBtn}>
            <Plus className="h-4 w-4" aria-hidden /> New agent
          </button>
        </div>
      </div>

      <div className="space-y-3">
        <div className="flex flex-wrap items-center gap-3">
          <label className="relative min-w-[240px] flex-1 sm:max-w-md">
            <span className="sr-only">Search agents</span>
            <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-[#4b5563] dark:text-muted-foreground" aria-hidden />
            <input
              type="search"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder='Search agents, e.g. "invoices" or "blog post"'
              className="h-10 w-full rounded-lg border border-[#e4e2dc] bg-white pl-9 pr-3 text-sm placeholder:text-[#6b7280] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring dark:border-input dark:bg-background"
            />
          </label>
          <span className="text-sm text-[#4b5563] dark:text-muted-foreground" aria-live="polite">
            {visible.length} of {all.length} agents
          </span>
          <div className="ml-auto flex items-center gap-2">
            <label className="flex items-center gap-2 text-sm text-[#4b5563] dark:text-muted-foreground">
              Sort
              <select
                value={sort}
                onChange={(e) => setSort(e.target.value as SortKey)}
                className="h-10 rounded-lg border border-[#e4e2dc] bg-white px-2 text-sm text-foreground dark:border-input dark:bg-background"
              >
                <option value="recent">Recently used</option>
                <option value="name">Name A–Z</option>
                <option value="failures">Most failures</option>
              </select>
            </label>
            <div role="group" aria-label="View" className="flex rounded-lg border border-[#e4e2dc] bg-white p-0.5 dark:border-border dark:bg-card">
              {(
                [
                  ["cards", "Cards", LayoutGrid],
                  ["list", "List", List],
                ] as const
              ).map(([v, label, Icon]) => (
                <button
                  key={v}
                  type="button"
                  onClick={() => chooseView(v)}
                  aria-pressed={view === v}
                  className={cn(
                    "inline-flex h-8 items-center gap-1.5 rounded-md px-2.5 text-sm font-medium",
                    view === v
                      ? "bg-[#1f3550] text-white dark:bg-primary dark:text-primary-foreground"
                      : "text-[#4b5563] hover:bg-[#f6f5f1] dark:text-muted-foreground dark:hover:bg-muted"
                  )}
                >
                  <Icon className="h-4 w-4" aria-hidden /> {label}
                </button>
              ))}
            </div>
          </div>
        </div>

        {all.length > 0 && (
          <div role="group" aria-label="Categories" className="flex flex-wrap gap-2">
            {chips.map(([name, count]) => (
              <button
                key={name}
                type="button"
                onClick={() => setCategory(name)}
                aria-pressed={activeCategory === name}
                className={cn(
                  "inline-flex h-8 items-center gap-1.5 rounded-full border px-3 text-sm font-medium",
                  activeCategory === name
                    ? "border-[#1f3550] bg-[#1f3550] text-white dark:border-primary dark:bg-primary dark:text-primary-foreground"
                    : "border-[#e4e2dc] bg-white text-[#374151] hover:border-[#1f3550]/50 dark:border-border dark:bg-card dark:text-foreground"
                )}
              >
                {name}
                <span className={activeCategory === name ? "opacity-80" : "text-[#4b5563] dark:text-muted-foreground"}>{count}</span>
              </button>
            ))}
          </div>
        )}
      </div>

      {isLoading ? (
        <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
      ) : isError ? (
        <div className="rounded-[14px] border border-destructive/40 bg-destructive/5 p-10 text-center">
          <AlertTriangle className="mx-auto mb-2 h-6 w-6 text-destructive" />
          <p className="text-sm font-medium text-foreground">Couldn&apos;t load agents.</p>
          <p className="mt-1 text-sm text-[#4b5563] dark:text-muted-foreground">
            Try again, or ask in Chat while we sort this out.
          </p>
          <div className="mt-4 flex flex-wrap items-center justify-center gap-2">
            <button type="button" onClick={() => void refetch()} className={primaryBtn}>
              Try again
            </button>
            <Link href="/chat" className={secondaryBtn}>
              <MessageSquare className="h-4 w-4" aria-hidden /> Open Chat
            </Link>
            <button type="button" onClick={() => setCreateOpen(true)} className={secondaryBtn}>
              <Plus className="h-4 w-4" aria-hidden /> New agent
            </button>
          </div>
        </div>
      ) : all.length === 0 ? (
        <div className="rounded-[14px] border border-dashed border-[#e4e2dc] bg-white p-10 text-center dark:border-border dark:bg-card">
          <Bot className="mx-auto mb-2 h-6 w-6 text-[#4b5563] dark:text-muted-foreground" />
          <p className="text-sm text-[#4b5563] dark:text-muted-foreground">
            No agents yet. Create one, or ask Chat to help you get started.
          </p>
          <div className="mt-4 flex flex-wrap items-center justify-center gap-2">
            <button type="button" onClick={() => setCreateOpen(true)} className={primaryBtn}>
              <Plus className="h-4 w-4" aria-hidden /> New agent
            </button>
            <Link href="/chat" className={secondaryBtn}>
              <MessageSquare className="h-4 w-4" aria-hidden /> Ask in Chat
            </Link>
          </div>
        </div>
      ) : visible.length === 0 ? (
        <div className="rounded-[14px] border border-dashed border-[#e4e2dc] bg-white p-10 text-center dark:border-border dark:bg-card">
          <p className="text-base font-medium text-foreground">No agents match that.</p>
          <p className="mt-1 text-sm text-[#4b5563] dark:text-muted-foreground">
            Try another word, or pick a different category.
          </p>
          {filtering && (
            <button
              type="button"
              onClick={clearFilters}
              className="mt-3 text-sm font-semibold text-[#1f3550] underline underline-offset-2 hover:no-underline dark:text-primary"
            >
              Clear filters
            </button>
          )}
        </div>
      ) : (
        <div className="space-y-6">
          {section("⭐ Pinned", pinnedAgents)}
          {section("All agents", rest)}
        </div>
      )}

      <CreateAgentDialog open={createOpen} onClose={() => setCreateOpen(false)} />
      <ImportAgentPackageDialog
        open={importOpen}
        onClose={() => setImportOpen(false)}
        onImported={(id) => router.push(agentHref(id))}
      />
    </div>
  );
}
