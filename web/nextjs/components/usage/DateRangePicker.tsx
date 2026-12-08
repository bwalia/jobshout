"use client";

import { CalendarRange } from "lucide-react";
import { cn } from "@/lib/utils/cn";
import { RANGE_PRESETS, rangeFromPreset, type DateRange, type RangePreset } from "@/lib/usage/format";

/** Today / 7 days / 30 days / this month / last month / custom. */
export function DateRangePicker({ value, onChange }: { value: DateRange; onChange: (r: DateRange) => void }) {
  const choose = (preset: RangePreset) => {
    if (preset === "custom") onChange({ ...value, preset: "custom" });
    else onChange(rangeFromPreset(preset));
  };
  return (
    <div className="flex flex-col gap-2">
      <div
        role="radiogroup"
        aria-label="Date range"
        className="flex flex-wrap gap-1 rounded-lg border border-border bg-card p-1"
      >
        {RANGE_PRESETS.map((p) => {
          const on = value.preset === p.id;
          return (
            <button
              key={p.id}
              type="button"
              role="radio"
              aria-checked={on}
              onClick={() => choose(p.id)}
              className={cn(
                "rounded-md px-3 py-1.5 text-sm font-medium focus:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                on ? "bg-primary text-primary-foreground" : "text-muted-foreground hover:bg-secondary hover:text-foreground"
              )}
            >
              {p.id === "custom" && <CalendarRange className="mr-1 inline h-3.5 w-3.5 align-[-2px]" aria-hidden />}
              {p.label}
            </button>
          );
        })}
      </div>
      {value.preset === "custom" && (
        <div className="flex flex-wrap items-end gap-2">
          <label className="flex flex-col gap-1 text-xs font-medium text-muted-foreground">
            From
            <input
              type="date"
              value={value.startDate}
              max={value.endDate || undefined}
              onChange={(e) => e.target.value && onChange({ ...value, startDate: e.target.value })}
              className="h-9 rounded-md border border-input bg-background px-2 text-sm text-foreground focus:outline-none focus:ring-2 focus:ring-ring"
            />
          </label>
          <label className="flex flex-col gap-1 text-xs font-medium text-muted-foreground">
            To
            <input
              type="date"
              value={value.endDate}
              min={value.startDate || undefined}
              onChange={(e) => e.target.value && onChange({ ...value, endDate: e.target.value })}
              className="h-9 rounded-md border border-input bg-background px-2 text-sm text-foreground focus:outline-none focus:ring-2 focus:ring-ring"
            />
          </label>
        </div>
      )}
    </div>
  );
}
