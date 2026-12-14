import type { Agent } from "@/lib/types/agent";

/**
 * Agent categories for the Agents page. Read from the agent when it carries
 * one; otherwise guessed from keywords in its name and role, so every agent —
 * seeded or user-made — lands somewhere without a list of agents kept here.
 */
export interface AgentCategory {
  name: string;
  emoji: string;
  /** Icon tile background, light and dark. */
  tile: string;
}

const OTHER: AgentCategory = {
  name: "Other",
  emoji: "🤖",
  tile: "bg-slate-100 dark:bg-slate-500/20",
};

// First match wins, in this order. Keywords match at the start of a word, so
// "test" finds "Tester" and "testing" but not "latest".
const RULES: { category: AgentCategory; keywords: string[] }[] = [
  {
    category: { name: "Content", emoji: "✍️", tile: "bg-amber-100 dark:bg-amber-500/20" },
    keywords: ["writer", "write", "article", "course", "blog", "content", "copy"],
  },
  {
    category: { name: "Marketing", emoji: "📣", tile: "bg-pink-100 dark:bg-pink-500/20" },
    keywords: ["social", "facebook", "linkedin", "seo", "ads", "marketing", "campaign", "lead"],
  },
  {
    category: { name: "HR & Careers", emoji: "🧑‍💼", tile: "bg-violet-100 dark:bg-violet-500/20" },
    keywords: ["hiring", "career", "freelance", "recruit", "job", "cv", "talent", "team", "interview", "skill", "proposal"],
  },
  {
    category: { name: "Finance", emoji: "💷", tile: "bg-emerald-100 dark:bg-emerald-500/20" },
    keywords: ["credit", "invoice", "expense", "finance", "billing", "payment"],
  },
  {
    category: { name: "Research", emoji: "🔎", tile: "bg-sky-100 dark:bg-sky-500/20" },
    keywords: ["research", "finder", "search", "analyst"],
  },
  {
    category: { name: "Media", emoji: "🎬", tile: "bg-orange-100 dark:bg-orange-500/20" },
    keywords: ["image", "video", "audio", "photo", "media"],
  },
  {
    category: { name: "Testing", emoji: "🧪", tile: "bg-lime-100 dark:bg-lime-500/20" },
    keywords: ["test", "canary", "qa"],
  },
  {
    category: { name: "Engineering", emoji: "🛠️", tile: "bg-indigo-100 dark:bg-indigo-500/20" },
    keywords: ["code", "pull request", "review", "patch", "secret", "deploy", "engineer", "developer", "devops", "linux", "waf", "security", "pentest"],
  },
  {
    category: { name: "Support", emoji: "🎧", tile: "bg-teal-100 dark:bg-teal-500/20" },
    keywords: ["support", "customer", "ticket", "helpdesk", "mail"],
  },
];

/** Declared by the platform-operations specialists (their module seeds it);
 *  never guessed. An organisation can hide it (Settings → Organisation). */
export const ADMIN_INFRA: AgentCategory = {
  name: "Admin / Infra",
  emoji: "🖥️",
  tile: "bg-zinc-200 dark:bg-zinc-500/20",
};

const BY_NAME = new Map(
  [...RULES.map((r) => r.category), ADMIN_INFRA, OTHER].map((c) => [c.name.toLowerCase(), c])
);

/** Anything with a name and role that may declare a category: an agent, or
 *  a marketplace listing. */
export type Categorisable = Pick<Agent, "name" | "role"> & {
  metadata?: Agent["metadata"];
  category?: string;
};

/** The category name set on the agent itself, if any. */
function declared(agent: Categorisable): string {
  const own = agent.category;
  const meta = agent.metadata?.category;
  const v = typeof own === "string" && own.trim() ? own : typeof meta === "string" ? meta : "";
  return v.trim();
}

function matchesWord(text: string, keyword: string): boolean {
  const k = keyword.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  return new RegExp(`(^|[^a-z0-9])${k}`, "i").test(text);
}

export function categoryOf(agent: Categorisable): AgentCategory {
  const own = declared(agent);
  if (own) {
    // A category we know keeps its icon; a new one gets the neutral tile.
    return BY_NAME.get(own.toLowerCase()) ?? { ...OTHER, name: own };
  }
  const text = `${agent.name} ${agent.role}`;
  for (const rule of RULES) {
    if (rule.keywords.some((k) => matchesWord(text, k))) return rule.category;
  }
  return OTHER;
}
