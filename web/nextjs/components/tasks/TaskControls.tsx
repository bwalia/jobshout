"use client";

import { useState, type ReactNode } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import * as Tooltip from "@radix-ui/react-tooltip";
import { EllipsisVertical, Loader2, Pause, Play, RotateCcw, Square, Trash2, Undo2 } from "lucide-react";
import type { Task, TaskControl } from "@/lib/types/project";
import { cn } from "@/lib/utils/cn";

const ACTIONS: Record<TaskControl, { label: string; hint: string; icon: ReactNode; danger?: boolean }> = {
  pause: {
    label: "Pause",
    hint: "Pause — the agent saves its progress and stops at its next step",
    icon: <Pause className="h-3.5 w-3.5" />,
  },
  resume: {
    label: "Resume",
    hint: "Resume from where it paused",
    icon: <Play className="h-3.5 w-3.5" />,
  },
  stop: {
    label: "Stop",
    hint: "Stop the agent for good",
    icon: <Square className="h-3.5 w-3.5" />,
    danger: true,
  },
  retry: {
    label: "Retry",
    hint: "Run the agent again with the same input",
    icon: <RotateCcw className="h-3.5 w-3.5" />,
  },
  cancel: {
    label: "Cancel",
    hint: "Give up on this run and move the task back to To do",
    icon: <Undo2 className="h-3.5 w-3.5" />,
  },
  delete: {
    label: "Delete",
    hint: "Delete the task",
    icon: <Trash2 className="h-3.5 w-3.5" />,
    danger: true,
  },
};

const CONFIRM: Partial<Record<TaskControl, { title: string; body: string; cta: string }>> = {
  stop: {
    title: "Stop this task?",
    body: "The agent stops now and can't pick up where it left off. Are you sure? This can't be undone.",
    cta: "Stop task",
  },
  delete: {
    title: "Delete this task?",
    body: "The task and its run history are removed. If the agent is still working it is stopped first. Are you sure? This can't be undone.",
    cta: "Delete task",
  },
};

/**
 * The Pause / Resume / Stop / Delete buttons for one task. Which ones show is
 * the server's call (task.controls). Icon buttons with tooltips from md up; a
 * ⋮ menu on phones. Stop and Delete ask first.
 */
export function TaskControls({
  task,
  pending,
  onAction,
  className,
}: {
  task: Task;
  pending: boolean;
  onAction: (task: Task, action: TaskControl) => void;
  className?: string;
}) {
  const [confirming, setConfirming] = useState<TaskControl | null>(null);
  const controls = task.controls ?? [];
  if (controls.length === 0) return null;

  const request = (action: TaskControl) => {
    if (CONFIRM[action]) setConfirming(action);
    else onAction(task, action);
  };
  const confirm = confirming ? CONFIRM[confirming] : undefined;

  return (
    // Rows and cards open the task on click; the controls must not.
    <div className={cn("flex items-center", className)} onClick={(e) => e.stopPropagation()}>
      {pending && (
        <Loader2 className="mr-1 h-3.5 w-3.5 animate-spin text-muted-foreground" aria-label="Working…" role="status" />
      )}

      <Tooltip.Provider delayDuration={200}>
        <div className="hidden items-center gap-0.5 md:flex">
          {controls.map((action) => {
            const a = ACTIONS[action];
            return (
              <Tooltip.Root key={action}>
                <Tooltip.Trigger asChild>
                  <button
                    type="button"
                    disabled={pending}
                    onClick={() => request(action)}
                    aria-label={`${a.label}: ${task.title}`}
                    className={cn(
                      "inline-flex h-7 w-7 items-center justify-center rounded-md text-muted-foreground transition-colors",
                      "hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                      "disabled:pointer-events-none disabled:opacity-40",
                      a.danger && "hover:bg-destructive/10 hover:text-destructive"
                    )}
                  >
                    {a.icon}
                  </button>
                </Tooltip.Trigger>
                <Tooltip.Portal>
                  <Tooltip.Content
                    side="top"
                    sideOffset={6}
                    className="z-[60] max-w-xs rounded-md border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground shadow-md"
                  >
                    {a.hint}
                    <Tooltip.Arrow className="fill-popover" />
                  </Tooltip.Content>
                </Tooltip.Portal>
              </Tooltip.Root>
            );
          })}
        </div>
      </Tooltip.Provider>

      <DropdownMenu.Root>
        <DropdownMenu.Trigger asChild>
          <button
            type="button"
            disabled={pending}
            aria-label={`Actions for ${task.title}`}
            className="inline-flex h-8 w-8 items-center justify-center rounded-md text-muted-foreground hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-40 md:hidden"
          >
            <EllipsisVertical className="h-4 w-4" />
          </button>
        </DropdownMenu.Trigger>
        <DropdownMenu.Portal>
          <DropdownMenu.Content
            align="end"
            sideOffset={4}
            className="z-[60] min-w-[9rem] rounded-md border border-border bg-popover p-1 text-sm text-popover-foreground shadow-md"
          >
            {controls.map((action) => {
              const a = ACTIONS[action];
              return (
                <DropdownMenu.Item
                  key={action}
                  onSelect={() => request(action)}
                  className={cn(
                    "flex cursor-pointer items-center gap-2 rounded px-2 py-2 outline-none data-[highlighted]:bg-secondary",
                    a.danger && "text-destructive"
                  )}
                >
                  {a.icon}
                  {a.label}
                </DropdownMenu.Item>
              );
            })}
          </DropdownMenu.Content>
        </DropdownMenu.Portal>
      </DropdownMenu.Root>

      <Dialog.Root open={confirming !== null} onOpenChange={(open) => !open && setConfirming(null)}>
        <Dialog.Portal>
          <Dialog.Overlay className="fixed inset-0 z-50 bg-black/50" />
          <Dialog.Content
            onClick={(e) => e.stopPropagation()}
            className="fixed left-1/2 top-1/2 z-50 w-[calc(100vw-2rem)] max-w-sm -translate-x-1/2 -translate-y-1/2 rounded-lg border border-border bg-background p-5 shadow-lg focus:outline-none"
          >
            <Dialog.Title className="text-base font-semibold">{confirm?.title}</Dialog.Title>
            <Dialog.Description className="mt-1 text-sm text-muted-foreground">
              <span className="font-medium text-foreground">{task.title}</span>
              <br />
              {confirm?.body}
            </Dialog.Description>
            <div className="mt-5 flex justify-end gap-2">
              <Dialog.Close className="rounded-md px-3 py-1.5 text-sm font-medium text-muted-foreground hover:bg-secondary hover:text-foreground">
                Cancel
              </Dialog.Close>
              <button
                type="button"
                onClick={() => {
                  if (confirming) onAction(task, confirming);
                  setConfirming(null);
                }}
                className="rounded-md bg-destructive px-3 py-1.5 text-sm font-semibold text-destructive-foreground hover:opacity-90"
              >
                {confirm?.cta}
              </button>
            </div>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
    </div>
  );
}
