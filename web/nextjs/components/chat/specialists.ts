"use client";

import { useMemo } from "react";
import { categoryOf, type AgentCategory } from "@/lib/agents/categories";
import { useAgents } from "@/lib/hooks/useAgents";
import { useAgentSchemas } from "@/lib/hooks/useAgentSchemas";
import { useRunFailures } from "@/lib/hooks/useRunFailures";
import type { Agent } from "@/lib/types/agent";

/**
 * The Chat page's view of the roster: every agent with its category, the
 * example tasks its own module declares (GET /agent-schemas `examples`), and
 * when it was last used. Nothing here names an agent.
 */
export interface Specialist {
  agent: Agent;
  category: AgentCategory;
  examples: string[];
  /** ISO time of the agent's most recent run, if any. */
  lastUsedAt?: string;
}

/** Matches the Agents page query, so the two share one cache entry. */
const AGENTS_QUERY = { per_page: 100 } as const;

export function useSpecialists() {
  const agentsQuery = useAgents(AGENTS_QUERY);
  const schemasQuery = useAgentSchemas();
  const { byAgent } = useRunFailures();

  const specialists = useMemo<Specialist[]>(() => {
    const examplesByBuiltin = new Map(
      (schemasQuery.data ?? []).map((s) => [s.builtin, (s.examples ?? []).filter(Boolean)])
    );
    const list = (agentsQuery.data?.data ?? []).map((agent) => {
      const builtin = typeof agent.metadata?.builtin === "string" ? agent.metadata.builtin : "";
      return {
        agent,
        category: categoryOf(agent),
        examples: examplesByBuiltin.get(builtin) ?? [],
        lastUsedAt: byAgent.get(agent.id)?.last?.at,
      };
    });
    // Most recently used first; then the ones with something to try; then by name.
    return list.sort((a, b) => {
      const ta = a.lastUsedAt ? Date.parse(a.lastUsedAt) : 0;
      const tb = b.lastUsedAt ? Date.parse(b.lastUsedAt) : 0;
      if (ta !== tb) return tb - ta;
      const ea = a.examples.length > 0 ? 1 : 0;
      const eb = b.examples.length > 0 ? 1 : 0;
      if (ea !== eb) return eb - ea;
      return a.agent.name.localeCompare(b.agent.name);
    });
  }, [agentsQuery.data, schemasQuery.data, byAgent]);

  return {
    specialists,
    total: agentsQuery.data?.total ?? specialists.length,
    isLoading: agentsQuery.isLoading,
  };
}

/** "used today", "used yesterday", "used 3 days ago" — only within a week. */
export function usedLabel(at: string | undefined, now = Date.now()): string {
  if (!at) return "";
  const t = Date.parse(at);
  if (Number.isNaN(t)) return "";
  const day = (d: number) => new Date(d).setHours(0, 0, 0, 0);
  const days = Math.round((day(now) - day(t)) / 86_400_000);
  if (days <= 0) return "used today";
  if (days === 1) return "used yesterday";
  if (days < 7) return `used ${days} days ago`;
  return "";
}

/** What the box suggests: the specialist's own example, or a plain prompt. */
export function placeholderFor(selected: Specialist | null, starters: Specialist[]): string {
  if (selected) {
    return selected.examples[0] ?? `What should ${selected.agent.name} do?`;
  }
  const ex = starters.flatMap((s) => s.examples.slice(0, 1)).slice(0, 2);
  if (ex.length === 2) return `Describe a job, e.g. “${ex[0]}” or “${ex[1]}”`;
  if (ex.length === 1) return `Describe a job, e.g. “${ex[0]}”`;
  return "Describe a job in plain English";
}

/** The message sent when a specialist is picked in the box. */
export function addressTo(selected: Specialist | null, text: string): string {
  const t = text.trim();
  if (!selected || !t) return t;
  const name = selected.agent.name;
  // Already addressed ("Ask Team Builder to …"): leave it alone.
  if (t.toLowerCase().includes(name.toLowerCase())) return t;
  return `Ask ${name}: ${t}`;
}
