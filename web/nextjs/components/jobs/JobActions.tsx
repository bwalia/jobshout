"use client";

import { useState, type ReactNode } from "react";
import Link from "next/link";
import * as Dialog from "@radix-ui/react-dialog";
import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { EllipsisVertical, ExternalLink, Loader2, Pause, Play, RotateCcw, Square, Trash2 } from "lucide-react";
import { jobResultLink } from "@/lib/jobs";
import type { Job, JobAction } from "@/lib/types/job";
import { cn } from "@/lib/utils/cn";

const ACTIONS: Record<JobAction, { label: string; icon: ReactNode; danger?: boolean; primary?: boolean }> = {
  pause: { label: "Pause", icon: <Pause className="h-4 w-4" />, primary: true },
  resume: { label: "Resume", icon: <Play className="h-4 w-4" />, primary: true },
  retry: { label: "Retry", icon: <RotateCcw className="h-4 w-4" />, primary: true },
  stop: { label: "Stop", icon: <Square className="h-4 w-4" />, danger: true },
  delete: { label: "Delete", icon: <Trash2 className="h-4 w-4" />, danger: true },
};

const CONFIRM: Partial<Record<JobAction, { title: string; body: string; cta: string }>> = {
  stop: {
    title: "Stop this task?",
    body: "It stops now and can't carry on from where it was. Are you sure? This can't be undone.",
    cta: "Stop task",
  },
  delete: {
    title: "Delete this task?",
    body: "It is removed from your Tasks list. If it is still working it is stopped first. Are you sure? This can't be undone.",
    cta: "Delete task",
  },
};

const BTN =
  "inline-flex min-h-11 items-center justify-center gap-1.5 rounded-lg border px-3 text-sm font-medium transition-colors " +
  "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:pointer-events-none disabled:opacity-50";

/**
 * The buttons for one task: which ones show is the server's call
 * (job.actions). Text + icon, 44px tall. On phones the first action and View
 * stay visible and the rest go in a ⋮ menu. Stop and Delete ask first.
 */
export function JobActions({
  job,
  pending,
  onAction,
  compact = false,
  className,
}: {
  job: Job;
  pending: boolean;
  onAction: (job: Job, action: JobAction) => void;
  /** Phones: primary action + ⋮. */
  compact?: boolean;
  className?: string;
}) {
  const [confirming, setConfirming] = useState<JobAction | null>(null);
  const result = job.status === "completed" ? jobResultLink(job) : null;
  const actions = job.actions ?? [];
  const primary = actions.filter((a) => ACTIONS[a].primary);
  const secondary = actions.filter((a) => !ACTIONS[a].primary);

  const request = (a: JobAction) => (CONFIRM[a] ? setConfirming(a) : onAction(job, a));
  const confirm = confirming ? CONFIRM[confirming] : undefined;

  const button = (a: JobAction) => {
    const meta = ACTIONS[a];
    return (
      <button
        key={a}
        type="button"
        disabled={pending}
        onClick={() => request(a)}
        aria-label={`${meta.label}: ${job.title}`}
        className={cn(
          BTN,
          meta.danger
            ? "border-border text-foreground hover:border-destructive/40 hover:bg-destructive/10 hover:text-destructive"
            : "border-border bg-secondary/60 text-foreground hover:bg-secondary"
        )}
      >
        {meta.icon}
        {meta.label}
      </button>
    );
  };

  const view = result ? (
    result.external ? (
      <a
        href={result.href}
        target="_blank"
        rel="noopener noreferrer"
        className={cn(BTN, "border-primary/30 bg-primary/10 text-primary hover:bg-primary/15")}
      >
        <ExternalLink className="h-4 w-4" />
        {result.label}
      </a>
    ) : (
      <Link href={result.href} className={cn(BTN, "border-primary/30 bg-primary/10 text-primary hover:bg-primary/15")}>
        <ExternalLink className="h-4 w-4" />
        {result.label}
      </Link>
    )
  ) : null;

  const menuItems = compact ? [...primary.slice(1), ...secondary] : [];
  const inline = compact ? primary.slice(0, 1) : actions;

  return (
    <div
      className={cn("flex flex-wrap items-center gap-2", className)}
      // Rows open the details panel on click; the buttons must not.
      onClick={(e) => e.stopPropagation()}
    >
      {pending && <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" aria-label="Working…" role="status" />}
      {view}
      {inline.map(button)}

      {menuItems.length > 0 && (
        <DropdownMenu.Root>
          <DropdownMenu.Trigger asChild>
            <button
              type="button"
              disabled={pending}
              aria-label={`More actions for ${job.title}`}
              className={cn(BTN, "w-11 border-border px-0 text-muted-foreground hover:bg-secondary hover:text-foreground")}
            >
              <EllipsisVertical className="h-4 w-4" />
            </button>
          </DropdownMenu.Trigger>
          <DropdownMenu.Portal>
            <DropdownMenu.Content
              align="end"
              sideOffset={4}
              className="z-[60] min-w-[10rem] rounded-lg border border-border bg-popover p-1 text-sm text-popover-foreground shadow-md"
            >
              {menuItems.map((a) => (
                <DropdownMenu.Item
                  key={a}
                  onSelect={() => request(a)}
                  className={cn(
                    "flex min-h-11 cursor-pointer items-center gap-2 rounded-md px-3 outline-none data-[highlighted]:bg-secondary",
                    ACTIONS[a].danger && "text-destructive"
                  )}
                >
                  {ACTIONS[a].icon}
                  {ACTIONS[a].label}
                </DropdownMenu.Item>
              ))}
            </DropdownMenu.Content>
          </DropdownMenu.Portal>
        </DropdownMenu.Root>
      )}

      <ConfirmDialog
        open={confirming !== null}
        title={confirm?.title ?? ""}
        subject={job.title}
        body={confirm?.body ?? ""}
        cta={confirm?.cta ?? ""}
        onCancel={() => setConfirming(null)}
        onConfirm={() => {
          if (confirming) onAction(job, confirming);
          setConfirming(null);
        }}
      />
    </div>
  );
}

export function ConfirmDialog({
  open,
  title,
  subject,
  body,
  cta,
  onCancel,
  onConfirm,
}: {
  open: boolean;
  title: string;
  subject?: string;
  body: string;
  cta: string;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  return (
    <Dialog.Root open={open} onOpenChange={(o) => !o && onCancel()}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-[70] bg-black/50" />
        <Dialog.Content
          onClick={(e) => e.stopPropagation()}
          className="fixed left-1/2 top-1/2 z-[70] w-[calc(100vw-2rem)] max-w-sm -translate-x-1/2 -translate-y-1/2 rounded-xl border border-border bg-background p-5 shadow-lg focus:outline-none"
        >
          <Dialog.Title className="text-base font-semibold">{title}</Dialog.Title>
          <Dialog.Description className="mt-1 text-sm text-muted-foreground">
            {subject && (
              <>
                <span className="font-medium text-foreground">{subject}</span>
                <br />
              </>
            )}
            {body}
          </Dialog.Description>
          <div className="mt-5 flex justify-end gap-2">
            <Dialog.Close className={cn(BTN, "border-border text-muted-foreground hover:bg-secondary hover:text-foreground")}>
              Cancel
            </Dialog.Close>
            <button
              type="button"
              onClick={onConfirm}
              className={cn(BTN, "border-destructive bg-destructive font-semibold text-destructive-foreground hover:opacity-90")}
            >
              {cta}
            </button>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
