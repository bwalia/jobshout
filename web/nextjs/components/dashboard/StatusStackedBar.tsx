/** Tasks by status as one stacked bar and a legend with counts. */
const SEGMENTS = [
  { key: "backlog", label: "Backlog", cls: "bg-status-idle/60", always: true },
  { key: "todo", label: "To do", cls: "bg-status-todo", always: false },
  { key: "in_progress", label: "In progress", cls: "bg-progress", always: true },
  { key: "stalled", label: "Stalled", cls: "bg-signal-warn", always: false },
  { key: "review", label: "Review", cls: "bg-status-review", always: false },
  { key: "done", label: "Done", cls: "bg-done", always: true },
] as const;

export function StatusStackedBar({ counts }: { counts: Record<string, number> }) {
  const rows = SEGMENTS.map((s) => ({ ...s, value: counts[s.key] ?? 0 })).filter(
    (s) => s.always || s.value > 0
  );
  const total = rows.reduce((a, s) => a + s.value, 0);
  const summary = rows.map((s) => `${s.label} ${s.value}`).join(", ");

  return (
    <div>
      <p className="font-display text-[2rem] font-semibold leading-none tabular-nums">
        {total.toLocaleString()}
        <span className="ml-1.5 font-sans text-sm font-medium text-muted-foreground">tasks</span>
      </p>
      <div
        role="img"
        aria-label={`Tasks by status: ${summary}`}
        className="mt-4 flex h-3 w-full gap-0.5 overflow-hidden rounded-full bg-secondary"
      >
        {total > 0 &&
          rows
            .filter((s) => s.value > 0)
            .map((s) => (
              <div key={s.key} className={s.cls} style={{ width: `${(s.value / total) * 100}%` }} />
            ))}
      </div>
      <ul className="mt-5 space-y-2.5">
        {rows.map((s) => (
          <li key={s.key} className="flex items-center gap-2.5 text-sm">
            <span aria-hidden className={`h-2.5 w-2.5 shrink-0 rounded-full ${s.cls}`} />
            <span className="flex-1">{s.label}</span>
            <span className="font-semibold tabular-nums">{s.value.toLocaleString()}</span>
            <span className="w-10 text-right text-xs tabular-nums text-muted-foreground">
              {total > 0 ? `${Math.round((s.value / total) * 100)}%` : "–"}
            </span>
          </li>
        ))}
      </ul>
    </div>
  );
}
