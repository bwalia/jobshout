import type { LucideIcon } from "lucide-react";
import {
  Activity,
  Archive,
  BarChart3,
  Bot,
  Clock,
  Cpu,
  FolderKanban,
  Goal,
  CircleHelp,
  History,
  Home,
  Kanban,
  MessageSquare,
  Network,
  Phone,
  Puzzle,
  Settings,
  Store,
  Workflow,
} from "lucide-react";

/**
 * The sidebar, as data. Adding a page is one line here: the sidebar, the
 * breadcrumbs and the command palette all read this config.
 */

/** A failure count: when above zero the sidebar shows it in red. */
export type NavBadge = "failed-runs" | "failed-agents";

/** A plain count the sidebar shows on an item when nothing has failed. */
/** "jobs-running" is described as "N running" to screen readers. */
export type NavCount = "jobs-running" | "agents-total";

export interface NavItem {
  id: string;
  label: string;
  href: string;
  icon: LucideIcon;
  /**
   * Path prefixes (no query) that make this item active, so nested routes
   * such as /panel/agents/123 highlight "All agents". Defaults to [href].
   */
  match?: string[];
  /** The breadcrumb's name for the page, when it differs from the nav label. */
  crumb?: string;
  /** Words the command palette also matches on. */
  keywords?: string[];
  /** Failures, shown in red in place of the count. */
  badge?: NavBadge;
  count?: NavCount;
  /** Shown only once the server has said this person can use it. */
  needs?: "phone";
}

export interface NavSection {
  id: string;
  label: string;
  items: NavItem[];
}

export const NAV_HOME: NavItem = {
  id: "dashboard",
  label: "Home",
  href: "/panel/dashboard",
  icon: Home,
  match: ["/panel/dashboard", "/dashboard", "/metrics"],
  keywords: ["dashboard", "overview"],
};

export const NAV_SECTIONS: NavSection[] = [
  {
    id: "work",
    label: "Work",
    items: [
      NAV_HOME,
      {
        id: "chat",
        label: "Chat",
        href: "/chat",
        icon: MessageSquare,
        match: ["/chat"],
        keywords: ["ask ai", "assistant", "conversation", "new chat"],
      },
      {
        id: "phone",
        label: "Phone",
        href: "/panel/phone",
        icon: Phone,
        match: ["/panel/phone"],
        keywords: ["call", "calls", "ring", "dial", "voice"],
        needs: "phone",
      },
      {
        id: "projects",
        label: "Projects",
        href: "/panel/projects",
        icon: FolderKanban,
        match: ["/panel/projects", "/projects"],
        keywords: ["board", "kanban", "task board"],
      },
      {
        id: "tasks",
        // Jobs: what agents ran for you (the jobs table). Project tasks live on
        // the board under Projects; the two used to share the name "Tasks".
        label: "Jobs",
        href: "/panel/tasks",
        icon: Kanban,
        match: ["/panel/tasks", "/tasks"],
        keywords: ["tasks", "running", "progress", "pause", "stop", "activity"],
        count: "jobs-running",
      },
      {
        id: "runs",
        label: "Runs",
        href: "/panel/runs",
        icon: Activity,
        match: ["/panel/runs"],
        keywords: ["results", "history", "test runs", "executions", "failed", "throughput"],
        // Failed runs: the same number the Runs page shows under "Show
        // failures only". Running work is counted on Jobs.
        badge: "failed-runs",
      },
      {
        id: "sprints",
        label: "Sprints",
        href: "/panel/sprints",
        icon: Goal,
        match: ["/panel/sprints", "/sprints"],
      },
      {
        id: "outputs",
        label: "Outputs",
        href: "/panel/artifacts",
        icon: Archive,
        match: ["/panel/artifacts", "/articles", "/artifacts"],
        keywords: ["artifacts", "articles", "images"],
      },
    ],
  },
  {
    id: "agents",
    label: "Agents",
    items: [
      {
        id: "agents",
        label: "All agents",
        href: "/panel/agents",
        crumb: "Agents",
        icon: Bot,
        // /panel/task-manager is a legacy redirect into an agent Workspace;
        // keep it active so old bookmarks still highlight All agents.
        match: ["/panel/agents", "/panel/task-manager", "/agents"],
        keywords: ["agents", "specialists", "run agent", "workspace"],
        badge: "failed-agents",
        count: "agents-total",
      },
      {
        id: "org-builder",
        label: "Org chart",
        href: "/panel/org-builder",
        icon: Network,
        match: ["/panel/org-builder", "/org-builder"],
        keywords: ["org builder", "hierarchy"],
      },
      {
        id: "plugins-skills",
        label: "Skills & plugins",
        href: "/panel/plugins-skills",
        icon: Puzzle,
        match: ["/panel/plugins-skills", "/plugins", "/skills"],
      },
      {
        id: "marketplace",
        label: "Marketplace",
        href: "/panel/marketplace",
        icon: Store,
        match: ["/panel/marketplace", "/marketplace"],
      },
    ],
  },
  {
    id: "automation",
    label: "Automation",
    items: [
      {
        id: "workflows",
        label: "Workflows",
        href: "/panel/workflows",
        icon: Workflow,
        match: ["/panel/workflows", "/workflows"],
      },
      {
        id: "scheduler",
        label: "Schedules",
        href: "/panel/scheduler",
        icon: Clock,
        match: ["/panel/scheduler", "/scheduler"],
        keywords: ["scheduler", "cron"],
      },
    ],
  },
];

/** LLM context sessions, not chats. Search-only (⌘K): too technical for the
 *  sidebar, where it was mistaken for chat history. */
export const NAV_SESSIONS: NavItem = {
  id: "sessions",
  label: "Model sessions",
  href: "/panel/sessions",
  icon: History,
  match: ["/panel/sessions", "/sessions"],
  keywords: ["sessions", "context", "snapshots"],
};

/** Pinned to the bottom of the sidebar, so they never scroll away. */
export const NAV_BOTTOM: NavItem[] = [
  {
    id: "usage",
    label: "Usage",
    href: "/panel/usage",
    icon: BarChart3,
    match: ["/panel/usage"],
    keywords: ["cost", "costs", "tokens", "observability", "spend", "analytics"],
  },
  {
    id: "llm-providers",
    label: "Models & providers",
    href: "/panel/llm-providers",
    icon: Cpu,
    match: ["/panel/llm-providers", "/panel/llm-benchmarks", "/llm-providers"],
    keywords: ["llm", "providers", "ollama", "gemini", "benchmarks"],
  },
  {
    id: "settings",
    label: "Settings",
    href: "/panel/settings",
    icon: Settings,
    match: ["/panel/settings", "/settings"],
  },
  {
    id: "help",
    label: "Help",
    href: "/help",
    icon: CircleHelp,
    keywords: ["how to", "guide", "text size", "bigger text", "accessibility"],
  },
];

/** Every item, in sidebar order. */
export const ALL_NAV_ITEMS: NavItem[] = [
  ...NAV_SECTIONS.flatMap((s) => s.items),
  NAV_SESSIONS,
  ...NAV_BOTTOM,
];

function matches(prefix: string, pathname: string): boolean {
  return pathname === prefix || pathname.startsWith(`${prefix}/`);
}

/** The nav item that owns pathname: the longest matching prefix wins. */
export function activeNavItem(pathname: string): NavItem | null {
  let best: NavItem | null = null;
  let bestLen = -1;
  for (const item of ALL_NAV_ITEMS) {
    for (const prefix of item.match ?? [item.href]) {
      if (matches(prefix, pathname) && prefix.length > bestLen) {
        best = item;
        bestLen = prefix.length;
      }
    }
  }
  return best;
}

/** The section an item belongs to, if any. */
export function sectionOf(itemId: string): NavSection | null {
  return NAV_SECTIONS.find((s) => s.items.some((i) => i.id === itemId)) ?? null;
}

/** Where the sidebar's "New task" button goes. */
export const NEW_TASK_HREF = "/panel/projects?board=1&new=1";
