"use client";

import { useState } from "react";
import { useMutation, useQueryClient, type QueryKey } from "@tanstack/react-query";
import { toast } from "sonner";
import { controlTask, deleteTask } from "@/lib/api/tasks";
import { apiErrorMessage } from "@/lib/api/client";
import { taskKeys } from "@/lib/hooks/useTasks";
import type { Task, TaskControl } from "@/lib/types/project";
import type { PaginatedResponse } from "@/lib/types/common";

/** How a task looks the moment an action succeeds, before the server confirms. */
function optimistic(task: Task, action: TaskControl): Task {
  switch (action) {
    case "pause":
      return { ...task, last_run_control: "pause", controls: ["stop", "delete"] };
    case "resume":
      return { ...task, last_run_status: "queued", last_run_control: null, controls: ["stop", "delete"] };
    case "stop":
      return task.last_run_status
        ? { ...task, last_run_status: "stopped", last_run_control: null, controls: ["delete"] }
        : { ...task, status: "todo", controls: ["delete"] };
    case "retry":
      return { ...task, status: "in_progress", controls: ["delete"] };
    case "cancel":
      return { ...task, status: "todo", controls: ["delete"] };
    default:
      return task;
  }
}

const DONE: Record<TaskControl, string> = {
  pause: "Pausing — the agent stops at its next step.",
  resume: "Resumed from where it paused.",
  stop: "Task stopped.",
  delete: "Task deleted.",
  retry: "Running the agent again.",
  cancel: "Moved back to To do.",
};

const FAILED: Record<TaskControl, string> = {
  pause: "Couldn't pause the task",
  resume: "Couldn't resume the task",
  stop: "Couldn't stop the task",
  delete: "Couldn't delete the task",
  retry: "Couldn't retry the task",
  cancel: "Couldn't cancel the task",
};

type ListData = PaginatedResponse<Task>;
type Snapshot = [QueryKey, unknown][];

function isList(data: unknown): data is ListData {
  return Boolean(data && typeof data === "object" && Array.isArray((data as ListData).data));
}

/**
 * Pause / resume / stop / delete for a task. The task changes in every cached
 * list at once and changes back if the server refuses; `pending` names the
 * task ids with a request in flight so their buttons can show a spinner.
 */
export function useTaskControls() {
  const queryClient = useQueryClient();
  const [pending, setPending] = useState<Set<string>>(() => new Set());

  const mark = (id: string, on: boolean) =>
    setPending((prev) => {
      const next = new Set(prev);
      if (on) next.add(id);
      else next.delete(id);
      return next;
    });

  const mutation = useMutation<Task | null, unknown, { task: Task; action: TaskControl }, Snapshot>({
    mutationFn: async ({ task, action }) => {
      if (action === "delete") {
        await deleteTask(task.id);
        return null;
      }
      return controlTask(task.id, action);
    },
    onMutate: async ({ task, action }) => {
      mark(task.id, true);
      await queryClient.cancelQueries({ queryKey: taskKeys.all });
      const snapshot = queryClient.getQueriesData({ queryKey: taskKeys.all });
      queryClient.setQueriesData({ queryKey: taskKeys.all }, (old: unknown) => {
        if (!isList(old)) return old;
        if (action === "delete") {
          return { ...old, data: old.data.filter((t) => t.id !== task.id), total: Math.max(0, (old.total ?? 1) - 1) };
        }
        return { ...old, data: old.data.map((t) => (t.id === task.id ? optimistic(t, action) : t)) };
      });
      return snapshot;
    },
    onError: (err, { task, action }, snapshot) => {
      for (const [key, data] of snapshot ?? []) queryClient.setQueryData(key, data);
      toast.error(`${FAILED[action]}: ${apiErrorMessage(err, "please try again")}`);
      mark(task.id, false);
    },
    onSuccess: (updated, { task, action }) => {
      if (updated) {
        // The server's answer is the truth: its status and its controls.
        queryClient.setQueriesData({ queryKey: taskKeys.all }, (old: unknown) =>
          isList(old) ? { ...old, data: old.data.map((t) => (t.id === updated.id ? { ...t, ...updated } : t)) } : old
        );
        queryClient.setQueryData(taskKeys.detail(updated.id), updated);
      } else {
        queryClient.removeQueries({ queryKey: taskKeys.detail(task.id) });
      }
      toast.success(DONE[action]);
      mark(task.id, false);
    },
    onSettled: () => {
      queryClient.invalidateQueries({ queryKey: taskKeys.all });
    },
  });

  return {
    run: (task: Task, action: TaskControl) => mutation.mutate({ task, action }),
    isPending: (id: string) => pending.has(id),
  };
}
