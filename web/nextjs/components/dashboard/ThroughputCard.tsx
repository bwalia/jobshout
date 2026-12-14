"use client";

import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { getJobThroughput } from "@/lib/api/jobs";
import { useAuthStore } from "@/lib/store/auth-store";
import { formatDateOnly } from "@/lib/dates";
import { ThroughputChart } from "@/components/dashboard/ThroughputChart";
import { cn } from "@/lib/utils/cn";

type DateRange = "7d" | "30d" | "90d";
const RANGES: { label: string; value: DateRange; days: number }[] = [
  { label: "7d", value: "7d", days: 7 },
  { label: "30d", value: "30d", days: 30 },
  { label: "90d", value: "90d", days: 90 },
];

/**
 * Runs completed per day over 7, 30 or 90 days. Lives on the Runs page and
 * counts the same jobs its list shows; the server sends a zero for every
 * quiet day, so the line dips to 0 instead of joining busy days.
 */
export function ThroughputCard({ className, height = 280 }: { className?: string; height?: number }) {
  const [range, setRange] = useState<DateRange>("7d");
  const days = RANGES.find((r) => r.value === range)?.days ?? 7;
  const role = useAuthStore((s) => s.user?.role);
  const scope = role === "admin" || role === "owner" ? ("all" as const) : ("" as const);
  const completionQuery = useQuery({
    queryKey: ["jobs", "throughput", days, scope],
    queryFn: () => getJobThroughput(days, scope),
  });
  const throughput = useMemo(
    () =>
      (completionQuery.data ?? []).map((p) => ({
        day: formatDateOnly(p.day, { month: "short", day: "numeric" }),
        tasks: p.completed,
      })),
    [completionQuery.data]
  );
  const quiet = throughput.every((p) => p.tasks === 0);

  return (
    <section
      aria-labelledby="throughput-title"
      className={cn("rounded-card border border-border bg-card shadow-card", className)}
    >
      <header className="flex items-center justify-between gap-3 border-b border-border-soft px-5 py-3">
        <h2 id="throughput-title" className="font-display text-base font-semibold">
          Run throughput
        </h2>
        <div role="group" aria-label="Period" className="flex rounded-button border border-border p-0.5">
          {RANGES.map((r) => (
            <button
              key={r.value}
              type="button"
              aria-pressed={range === r.value}
              onClick={() => setRange(r.value)}
              className={cn(
                "min-h-8 rounded-md px-2.5 text-xs font-medium transition-colors",
                range === r.value
                  ? "bg-primary-tint text-primary"
                  : "text-muted-foreground hover:text-foreground"
              )}
            >
              {r.label}
            </button>
          ))}
        </div>
      </header>
      <div className="px-5 py-3">
        {completionQuery.isLoading ? (
          <div className="animate-pulse rounded-lg bg-secondary" style={{ height }} />
        ) : completionQuery.isError ? (
          <p className="flex items-center justify-center text-sm text-muted-foreground" style={{ height }}>
            Unable to load throughput data.
          </p>
        ) : quiet ? (
          <p className="flex items-center justify-center text-sm text-muted-foreground" style={{ height }}>
            No runs completed in this period.
          </p>
        ) : (
          <ThroughputChart data={throughput} height={height} />
        )}
      </div>
    </section>
  );
}
