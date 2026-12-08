"use client";

import { cn } from "@/lib/utils/cn";
import { PROVIDER_MARK } from "@/lib/agent-cost/format";
import { providerLabel } from "@/lib/usage/format";
import type { Currency } from "@/lib/money";

/** A provider's small mark (initials on its colour). Decorative: the name is always shown beside it. */
export function ProviderMark({ provider, className }: { provider: string; className?: string }) {
  const mark = PROVIDER_MARK[provider?.toLowerCase()] ?? {
    text: (providerLabel(provider || "?").charAt(0) || "?").toUpperCase(),
    className: "bg-muted text-muted-foreground",
  };
  return (
    <span
      aria-hidden
      className={cn(
        "inline-flex h-4 min-w-4 shrink-0 items-center justify-center rounded px-0.5 text-[9px] font-bold leading-none",
        mark.className,
        className
      )}
    >
      {mark.text}
    </span>
  );
}

/** £ / $ switch, the same choice as the Usage tab's. */
export function CurrencyToggle({ currency, onChange }: { currency: Currency; onChange: (c: Currency) => void }) {
  return (
    <div role="group" aria-label="Currency" className="inline-flex rounded-md border border-border p-0.5 text-xs">
      {(["GBP", "USD"] as Currency[]).map((c) => (
        <button
          key={c}
          type="button"
          aria-pressed={currency === c}
          onClick={() => onChange(c)}
          className={cn(
            "rounded px-2 py-0.5 font-medium",
            currency === c ? "bg-primary text-primary-foreground" : "text-muted-foreground hover:text-foreground"
          )}
        >
          {c === "GBP" ? "£" : "$"}
          <span className="sr-only">{c === "GBP" ? " pounds" : " dollars"}</span>
        </button>
      ))}
    </div>
  );
}

/** A tiny line of cost per day; no axes, for a glance. */
export function Sparkline({ points, label, className }: { points: number[]; label: string; className?: string }) {
  const w = 120;
  const h = 28;
  if (points.length === 0) return null;
  const max = Math.max(...points, 0);
  const step = points.length > 1 ? w / (points.length - 1) : 0;
  const y = (v: number) => (max > 0 ? h - 2 - (v / max) * (h - 4) : h - 2);
  const d = points.map((v, i) => `${i === 0 ? "M" : "L"}${(i * step).toFixed(1)},${y(v).toFixed(1)}`).join(" ");
  const area = `${d} L${((points.length - 1) * step).toFixed(1)},${h} L0,${h} Z`;
  return (
    <svg viewBox={`0 0 ${w} ${h}`} className={cn("h-7 w-28", className)} role="img" aria-label={label} preserveAspectRatio="none">
      <path d={area} className="fill-primary/10" />
      <path d={d} className="fill-none stroke-primary" strokeWidth={1.5} vectorEffect="non-scaling-stroke" />
    </svg>
  );
}
