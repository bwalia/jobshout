"use client";

import type { ReactNode } from "react";
import { Loader2 } from "lucide-react";
import { cn } from "@/lib/utils/cn";

const buttonBase =
  "inline-flex items-center justify-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-medium transition-opacity focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50";
export const buttonPrimary = cn(buttonBase, "bg-primary text-primary-foreground hover:opacity-90");
export const buttonSecondary = cn(buttonBase, "border border-border bg-card text-foreground transition-colors hover:bg-muted");
export const buttonDanger = cn(buttonBase, "text-destructive hover:bg-destructive/10");
export const inputClass =
  "rounded-md border border-input bg-background px-3 py-2 text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50";

export function Card({ title, hint, action, children }: { title: string; hint?: ReactNode; action?: ReactNode; children: ReactNode }) {
  return (
    <section aria-label={title} className="rounded-xl border border-border bg-card p-4 shadow-card">
      <div className="mb-3 flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0">
          <h3 className="text-sm font-semibold text-foreground">{title}</h3>
          {hint ? <p className="mt-1 max-w-prose text-xs text-muted-foreground">{hint}</p> : null}
        </div>
        {action}
      </div>
      {children}
    </section>
  );
}

export function Field({ label, hint, className, children }: { label: string; hint?: string; className?: string; children: ReactNode }) {
  return (
    <label className={cn("block text-xs font-medium text-foreground", className)}>
      <span className="mb-1 block">{label}</span>
      {children}
      {hint ? <span className="mt-1 block font-normal text-muted-foreground">{hint}</span> : null}
    </label>
  );
}

export function Tick({ label, hint, checked, onChange, disabled }: {
  label: string;
  hint?: string;
  checked: boolean;
  onChange: (v: boolean) => void;
  disabled?: boolean;
}) {
  return (
    <label className="flex items-start gap-2 text-sm text-foreground">
      <input
        type="checkbox"
        className="mt-1 h-4 w-4 accent-primary"
        checked={checked}
        disabled={disabled}
        onChange={(e) => onChange(e.target.checked)}
      />
      <span>
        {label}
        {hint ? <span className="block text-xs text-muted-foreground">{hint}</span> : null}
      </span>
    </label>
  );
}

type Tone = "good" | "warn" | "bad" | "quiet";
const TONES: Record<Tone, string> = {
  good: "bg-done-pill text-done-pill-foreground",
  warn: "bg-progress-pill text-progress-pill-foreground",
  bad: "bg-destructive/10 text-destructive",
  quiet: "bg-muted text-muted-foreground",
};

export function Badge({ tone, children }: { tone: Tone; children: ReactNode }) {
  return (
    <span className={cn("inline-flex shrink-0 items-center gap-1 rounded-full px-2 py-0.5 text-2xs font-medium", TONES[tone])}>
      {children}
    </span>
  );
}

export function SaveRow({ dirty, busy, disabled, label = "Save" }: { dirty: boolean; busy: boolean; disabled?: boolean; label?: string }) {
  return (
    <div className="mt-4 flex items-center gap-3">
      <button type="submit" className={buttonPrimary} disabled={!dirty || busy || disabled}>
        {busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}
        {label}
      </button>
      {dirty ? <span className="text-xs text-muted-foreground">Unsaved changes</span> : null}
    </div>
  );
}

export function Empty({ children }: { children: ReactNode }) {
  return <p className="rounded-lg border border-dashed border-border p-6 text-center text-sm text-muted-foreground">{children}</p>;
}

/** Loading, failed, or the thing itself. */
export function Loaded({ query, children }: { query: { isLoading: boolean; isError: boolean; refetch: () => unknown }; children: ReactNode }) {
  if (query.isLoading) return <Loader2 aria-label="Loading" className="h-5 w-5 animate-spin text-muted-foreground" />;
  if (query.isError)
    return (
      <p role="alert" className="text-sm text-destructive">
        This could not be loaded.{" "}
        <button type="button" className="font-medium underline" onClick={() => void query.refetch()}>
          Try again
        </button>
      </p>
    );
  return <>{children}</>;
}

/** A call's time, on the business's own clock. */
export function when(iso: string, timezone: string): string {
  return new Date(iso).toLocaleString("en-GB", {
    timeZone: timezone, weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit",
  });
}

export function duration(s: number): string {
  return s < 60 ? `${s} sec` : `${Math.floor(s / 60)} min ${s % 60} sec`;
}
