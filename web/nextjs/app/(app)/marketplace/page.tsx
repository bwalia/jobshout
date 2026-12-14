"use client";

import { useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { agentHref } from "@/lib/agents/links";
import { ADMIN_INFRA, categoryOf } from "@/lib/agents/categories";
import { useOrganization } from "@/lib/hooks/useOrganization";
import { agentKeys } from "@/lib/hooks/useAgents";
import { MarketplaceCard } from "@/components/marketplace/MarketplaceCard";
import { CategoryFilter } from "@/components/marketplace/CategoryFilter";
import { ImportAgentDialog } from "@/components/marketplace/ImportAgentDialog";
import {
  getMarketplaceAgents,
  importMarketplaceAgent,
  type MarketplaceAgent,
} from "@/lib/api/marketplace";


// Skeleton card shown while the agent list is loading
function AgentCardSkeleton() {
  return (
    <div className="flex flex-col rounded-xl border border-border bg-card p-5 shadow-sm animate-pulse">
      <div className="flex items-start justify-between">
        <div className="h-12 w-12 rounded-full bg-muted" />
        <div className="h-5 w-20 rounded-full bg-muted" />
      </div>
      <div className="mt-3 space-y-2">
        <div className="h-4 w-3/4 rounded bg-muted" />
        <div className="h-3 w-1/2 rounded bg-muted" />
      </div>
      <div className="mt-2 space-y-1.5 flex-1">
        <div className="h-3 w-full rounded bg-muted" />
        <div className="h-3 w-full rounded bg-muted" />
        <div className="h-3 w-2/3 rounded bg-muted" />
      </div>
      <div className="mt-4 h-3 w-1/3 rounded bg-muted" />
      <div className="mt-4 h-9 w-full rounded-md bg-muted" />
    </div>
  );
}

export default function MarketplacePage() {
  const [activeCategory, setActiveCategory] = useState("All");
  const [searchQuery, setSearchQuery] = useState("");
  // The agent pending import confirmation; null when the dialog is closed
  const [pendingImport, setPendingImport] = useState<MarketplaceAgent | null>(null);
  const router = useRouter();
  const queryClient = useQueryClient();

  const {
    data: listed = [],
    isLoading,
    isError,
    error,
    refetch,
  } = useQuery({
    queryKey: ["marketplace-agents"],
    queryFn: () => getMarketplaceAgents(),
  });

  const importMutation = useMutation({
    mutationFn: (agentId: string) => importMarketplaceAgent(agentId),
    onSuccess: (data) => {
      // The new agent must show up in every agent list without a reload, and
      // be one click away rather than something to go and find.
      queryClient.invalidateQueries({ queryKey: agentKeys.lists() });
      queryClient.invalidateQueries({ queryKey: ["marketplace-agents"] });
      toast.success(
        data.existing
          ? `"${pendingImport?.name}" is already on your team.`
          : `A copy of "${pendingImport?.name}" has been added to your team.`,
        { action: { label: "Open agent", onClick: () => router.push(agentHref(data.id)) } }
      );
      setPendingImport(null);
    },
    onError: (err: unknown) => {
      const message =
        err instanceof Error ? err.message : "Something went wrong. Please try again.";
      toast.error(`Import failed: ${message}`);
    },
  });

  // The organisation may hide the Admin / Infra agents (Settings).
  const { data: org } = useOrganization();
  const hideAdmin = Boolean(org?.settings?.hide_admin_agents);
  const agents = useMemo(
    () => listed.filter((a) => !hideAdmin || categoryOf(a).name !== ADMIN_INFRA.name),
    [listed, hideAdmin]
  );

  // Chips come from what is listed (busiest first), not a fixed list that
  // named categories nothing belonged to.
  const categories = useMemo(() => {
    const counts = new Map<string, number>();
    for (const a of agents) {
      const name = categoryOf(a).name;
      counts.set(name, (counts.get(name) ?? 0) + 1);
    }
    const names = Array.from(counts.keys()).sort(
      (x, y) => (x === "Other" ? 1 : y === "Other" ? -1 : counts.get(y)! - counts.get(x)! || x.localeCompare(y))
    );
    return ["All", ...names];
  }, [agents]);
  const category = categories.includes(activeCategory) ? activeCategory : "All";

  // Client-side filtering applied on top of the live data
  const filteredAgents = agents.filter((agent) => {
    const matchesCategory = category === "All" || categoryOf(agent).name === category;
    const searchLower = searchQuery.toLowerCase();
    const matchesSearch =
      searchQuery === "" ||
      [agent.name, agent.role, agent.model_name, agent.description].some((f) =>
        (f ?? "").toLowerCase().includes(searchLower)
      );
    return matchesCategory && matchesSearch;
  });

  function handleImportRequest(agentId: string): void {
    const agent = agents.find((a) => a.id === agentId) ?? null;
    setPendingImport(agent);
  }

  function handleImportConfirm(): void {
    if (!pendingImport) return;
    importMutation.mutate(pendingImport.id);
  }

  function handleImportCancel(): void {
    // Prevent closing while the import request is in-flight
    if (importMutation.isPending) return;
    setPendingImport(null);
  }

  return (
    <div className="space-y-8">
      {/* Hero section */}
      <div className="rounded-xl border border-border bg-gradient-to-br from-primary/10 to-accent/10 px-8 py-10">
        <h1 className="text-3xl font-bold tracking-tight">
          AI Agent Marketplace
        </h1>
        <p className="mt-2 max-w-xl text-muted-foreground">
          Agents to add to your team: the built-in specialists and any shared by the community.
        </p>

        {/* Search bar */}
        <div className="mt-6 max-w-md">
          <div className="relative">
            <svg
              className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground"
              xmlns="http://www.w3.org/2000/svg"
              fill="none"
              viewBox="0 0 24 24"
              stroke="currentColor"
              strokeWidth={2}
            >
              <path
                strokeLinecap="round"
                strokeLinejoin="round"
                d="M21 21l-4.35-4.35M17 11A6 6 0 1 1 5 11a6 6 0 0 1 12 0z"
              />
            </svg>
            <input
              type="search"
              placeholder="Search agents by name, model, or description..."
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              className="flex h-10 w-full rounded-md border border-input bg-background pl-9 pr-3 py-2 text-sm ring-offset-background placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            />
          </div>
        </div>
      </div>

      {/* Category filter */}
      <CategoryFilter
        categories={categories}
        activeCategory={category}
        onCategoryChange={setActiveCategory}
      />

      {/* Error state */}
      {isError && (
        <div className="flex flex-col items-center justify-center rounded-xl border border-destructive/40 bg-destructive/10 py-12 text-center">
          <p className="text-base font-medium text-destructive">
            Failed to load marketplace agents
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {error instanceof Error ? error.message : "An unexpected error occurred."}
          </p>
          <button
            type="button"
            onClick={() => refetch()}
            className="mt-4 inline-flex h-9 items-center justify-center rounded-md bg-primary px-4 text-sm font-medium text-primary-foreground transition-colors hover:bg-primary/90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            Try again
          </button>
        </div>
      )}

      {/* Results count — only shown when data is available */}
      {!isLoading && !isError && (
        <p className="text-sm text-muted-foreground">
          Showing{" "}
          <span className="font-medium text-foreground">{filteredAgents.length}</span>{" "}
          agent{filteredAgents.length !== 1 ? "s" : ""}
          {category !== "All" && (
            <> in <span className="font-medium text-foreground">{category}</span></>
          )}
          {searchQuery && (
            <> matching &ldquo;<span className="font-medium text-foreground">{searchQuery}</span>&rdquo;</>
          )}
        </p>
      )}

      {/* Loading skeletons */}
      {isLoading && (
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
          {Array.from({ length: 8 }).map((_, i) => (
            <AgentCardSkeleton key={i} />
          ))}
        </div>
      )}

      {/* Agent grid */}
      {!isLoading && !isError && filteredAgents.length > 0 && (
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
          {filteredAgents.map((agent) => (
            <MarketplaceCard
              key={agent.id}
              agent={agent}
              onImport={handleImportRequest}
            />
          ))}
        </div>
      )}

      {/* Empty state */}
      {!isLoading && !isError && filteredAgents.length === 0 && (
        <div className="flex flex-col items-center justify-center rounded-xl border border-dashed border-border py-20 text-center">
          {agents.length > 0 ? (
            <>
              <p className="text-lg font-medium">No agents match</p>
              <button
                type="button"
                onClick={() => {
                  setSearchQuery("");
                  setActiveCategory("All");
                }}
                className="mt-4 inline-flex items-center gap-1.5 rounded-md border border-border px-4 py-2 text-sm font-medium hover:bg-muted"
              >
                Clear search and filters
              </button>
            </>
          ) : (
            <>
              <p className="text-lg font-medium">The marketplace is empty</p>
              <p className="mt-1 text-sm text-muted-foreground">
                No shared agents yet. Build your own, or import an agent package.
              </p>
              <div className="mt-4 flex gap-2">
                <Link href="/panel/agents?new=1" className="inline-flex items-center gap-1.5 rounded-md bg-primary px-4 py-2 text-sm font-medium text-primary-foreground hover:opacity-90">
                  Create an agent
                </Link>
                <Link href="/panel/agents?import=1" className="inline-flex items-center gap-1.5 rounded-md border border-border px-4 py-2 text-sm font-medium hover:bg-muted">
                  Import agent
                </Link>
              </div>
            </>
          )}
        </div>
      )}

      {/* Import confirmation dialog */}
      {pendingImport && (
        <ImportAgentDialog
          agentName={pendingImport.name}
          agentModelProvider={pendingImport.model_provider}
          agentModelName={pendingImport.model_name}
          agentCategory={categoryOf(pendingImport).name}
          isCopy={Boolean(pendingImport.builtin)}
          agentDescription={pendingImport.description}
          isImporting={importMutation.isPending}
          onConfirm={handleImportConfirm}
          onCancel={handleImportCancel}
        />
      )}
    </div>
  );
}
