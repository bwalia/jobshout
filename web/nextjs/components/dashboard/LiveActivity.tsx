import Link from "next/link";
import type { Task } from "@/lib/types/project";
import { Skeleton, StatusPill, initials, relativeTime } from "./HomeCard";

/** The latest task updates: who, what, when and where it stands. */
export function LiveActivity({
  tasks,
  agentNames,
  loading,
}: {
  tasks: Task[];
  agentNames: Map<string, string>;
  loading: boolean;
}) {
  if (loading) {
    return (
      <div className="space-y-2">
        {Array.from({ length: 5 }).map((_, i) => (
          <Skeleton key={i} className="h-14" />
        ))}
      </div>
    );
  }
  if (tasks.length === 0) {
    return (
      <div className="flex h-40 flex-col items-center justify-center gap-2 text-center">
        <p className="text-sm text-muted-foreground">No activity yet.</p>
        <Link href="/panel/projects" className="text-sm font-medium text-primary hover:underline">
          Create a project to get started
        </Link>
      </div>
    );
  }
  return (
    <ul className="-mx-2 divide-y divide-border-soft">
      {tasks.map((task) => {
        const agent = task.assigned_agent_id ? agentNames.get(task.assigned_agent_id) : undefined;
        return (
          <li key={task.id}>
            <Link
              href={`/panel/tasks?task=${task.id}`}
              className="flex min-h-14 items-center gap-3 rounded-lg px-2 py-2.5 transition-colors hover:bg-secondary/60"
            >
              <span
                aria-hidden
                className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-primary-tint font-display text-xs font-bold text-primary"
              >
                {agent ? initials(agent) : "—"}
              </span>
              <span className="min-w-0 flex-1">
                <span className="block truncate text-sm font-medium">{task.title}</span>
                <span className="block truncate text-xs text-muted-foreground">
                  {agent ?? "Unassigned"} · {relativeTime(task.updated_at)}
                </span>
              </span>
              <StatusPill status={task.status} />
            </Link>
          </li>
        );
      })}
    </ul>
  );
}
