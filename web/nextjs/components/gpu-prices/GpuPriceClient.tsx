"use client";

import { useState } from "react";
import { useParams } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Loader2 } from "lucide-react";
import { toast } from "sonner";
import { Badge, Card, Empty, Loaded, buttonDanger, buttonPrimary, buttonSecondary, inputClass } from "@/components/receptionist/ui";
import { apiErrorMessage } from "@/lib/api/client";
import * as api from "@/lib/api/gpu-prices";
import type { GpuChange, GpuImpact, GpuItem, GpuOutcome, GpuSource } from "@/lib/api/gpu-prices";
import { useCreateScheduledTask, useScheduledTasks, useUpdateScheduledTask } from "@/lib/hooks/useScheduler";
import { useAuthStore } from "@/lib/store/auth-store";
import { cn } from "@/lib/utils/cn";

const keys = { all: ["gpu-prices"] as const };

const gbp = new Intl.NumberFormat("en-GB", { style: "currency", currency: "GBP" });
const money = (minor: number | null | undefined) => (minor == null ? "–" : gbp.format(minor / 100).replace(/\.00$/, ""));
const pct = (n: number | null | undefined) => (n == null ? "–" : `${n > 0 ? "+" : ""}${n.toFixed(1)}%`);
const day = (iso: string) =>
  new Date(iso).toLocaleString("en-GB", { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });

const OUTCOMES: Record<GpuOutcome, { label: string; tone: "good" | "warn" | "bad" | "quiet" }> = {
  propose: { label: "New price suggested", tone: "good" },
  unchanged: { label: "Price is right", tone: "quiet" },
  below_cost: { label: "Would be below cost", tone: "bad" },
  insufficient_data: { label: "Not enough market prices", tone: "warn" },
  unreliable_data: { label: "Market prices unreliable", tone: "warn" },
  quote_only: { label: "Quote only", tone: "quiet" },
  supplier_priced: { label: "Priced from supplier", tone: "quiet" },
  already_rejected: { label: "Rejected before", tone: "quiet" },
};

const DECIDED: Record<string, { label: string; tone: "good" | "warn" | "bad" | "quiet" }> = {
  approved: { label: "Approved", tone: "good" },
  rejected: { label: "Rejected", tone: "quiet" },
  superseded: { label: "Out of date", tone: "quiet" },
  blocked_below_cost: { label: "Blocked: below cost", tone: "bad" },
};

function Sources({ sources }: { sources: GpuSource[] | null }) {
  if (!sources?.length) return <p>No retailer pages are being watched for this GPU.</p>;
  return (
    <ul className="space-y-1">
      {sources.map((s) => (
        <li key={s.url} className={cn("tabular-nums", !s.used && "text-muted-foreground")}>
          <a href={s.url} target="_blank" rel="noreferrer" className="underline underline-offset-2">
            {s.name}
          </a>{" "}
          {money(s.price_ex_vat_minor)}
          {s.used ? "" : ` · not used: ${s.excluded_reason ?? "unusable"}`}
        </li>
      ))}
    </ul>
  );
}

function Impact({ impact }: { impact: GpuImpact[] | null }) {
  if (!impact?.length) return null;
  return (
    <div>
      <p className="font-medium text-foreground">Workstations and servers this changes (starting price)</p>
      <ul className="mt-1 space-y-1 tabular-nums">
        {impact.map((i) => (
          <li key={i.product_uuid}>
            {i.name}: {money(i.from_price_minor)} → {money(i.new_from_price_minor)}
          </li>
        ))}
      </ul>
    </div>
  );
}

function Pending({ c, mayDecide }: { c: GpuChange; mayDecide: boolean }) {
  const qc = useQueryClient();
  const [note, setNote] = useState("");
  const decide = useMutation({
    mutationFn: api.decide,
    onSuccess: (_, v) =>
      toast.success(v.approve ? `${c.product_name} is now ${money(c.new_price_minor)} in the shop` : "Rejected. The price stays."),
    onError: (e) => toast.error(apiErrorMessage(e, "That did not go through")),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.all }),
  });
  return (
    <li className="space-y-3 rounded-lg border border-border p-4 text-xs text-muted-foreground">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h4 className="text-sm font-semibold text-foreground">{c.product_name}</h4>
        <p className="text-sm tabular-nums text-foreground">
          {money(c.old_price_minor)} → <strong>{money(c.new_price_minor)}</strong> ({pct(c.change_pct)})
        </p>
      </div>
      <p className="text-sm">{c.reason}</p>
      {(c.details.alerts ?? []).map((a) => (
        <p key={a.code + a.message} className="text-progress-pill-foreground">
          {a.message}
        </p>
      ))}
      <Sources sources={c.details.sources} />
      <Impact impact={c.details.impact} />
      {mayDecide ? (
        <div className="flex flex-wrap items-center gap-2">
          <input
            className={cn(inputClass, "min-w-48 flex-1 py-1.5 text-xs")}
            placeholder="Note (optional)"
            aria-label={`Note about ${c.product_name}`}
            maxLength={500}
            value={note}
            onChange={(e) => setNote(e.target.value)}
          />
          <button type="button" className={buttonDanger} disabled={decide.isPending}
            onClick={() => decide.mutate({ id: c.uuid, approve: false, note })}>
            Reject
          </button>
          <button type="button" className={buttonPrimary} disabled={decide.isPending}
            onClick={() => decide.mutate({ id: c.uuid, approve: true, note })}>
            {decide.isPending ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}
            Approve {money(c.new_price_minor)}
          </button>
        </div>
      ) : (
        <p>A workspace admin can approve or reject this.</p>
      )}
    </li>
  );
}

function History({ product }: { product: string }) {
  const q = useQuery({ queryKey: [...keys.all, "history", product], queryFn: () => api.getHistory(product) });
  return (
    <Loaded query={q}>
      <table className="w-full max-w-md text-left tabular-nums">
        <thead>
          <tr className="text-foreground">
            <th className="py-1 font-medium">Checked</th>
            <th className="py-1 text-right font-medium">Our price</th>
            <th className="py-1 text-right font-medium">Market median</th>
          </tr>
        </thead>
        <tbody>
          {(q.data ?? []).map((p) => (
            <tr key={p.at}>
              <td className="py-1">{day(p.at)}</td>
              <td className="py-1 text-right">{money(p.current_price_minor)}</td>
              <td className="py-1 text-right">{money(p.median_minor)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </Loaded>
  );
}

function Row({ item }: { item: GpuItem }) {
  const [open, setOpen] = useState(false);
  const o = OUTCOMES[item.outcome] ?? { label: item.outcome, tone: "quiet" as const };
  const quote = item.outcome === "quote_only";
  return (
    <>
      <tr className="border-t border-border align-top text-sm">
        <td className="py-2 pr-3">
          <button type="button" aria-expanded={open} className="text-left font-medium text-foreground hover:underline" onClick={() => setOpen(!open)}>
            {item.name}
          </button>
        </td>
        <td className="py-2 pr-3 text-right tabular-nums">{quote ? "–" : money(item.current_price_minor)}</td>
        <td className="py-2 pr-3 text-right tabular-nums">{money(item.median_minor)}</td>
        <td className="py-2 pr-3 text-right tabular-nums">{quote ? "–" : pct(item.market_diff_pct)}</td>
        <td className="py-2 pr-3 text-right tabular-nums">{money(item.target_minor)}</td>
        <td className="py-2 pr-3 text-right tabular-nums">{pct(item.change_pct)}</td>
        <td className="py-2">
          <Badge tone={o.tone}>{o.label}</Badge>
        </td>
      </tr>
      {open ? (
        <tr>
          <td colSpan={7} className="space-y-3 pb-4 text-xs text-muted-foreground">
            <p className="text-sm">{item.reason}</p>
            {(item.alerts ?? []).map((a) => (
              <p key={a.code + a.message}>{a.message}</p>
            ))}
            <Sources sources={item.sources} />
            <Impact impact={item.impact} />
            <History product={item.product_uuid} />
          </td>
        </tr>
      ) : null}
    </>
  );
}

function Schedule({ agentId }: { agentId: string }) {
  const tasks = useScheduledTasks({ per_page: 100 });
  const create = useCreateScheduledTask();
  const update = useUpdateScheduledTask();
  const task = tasks.data?.data?.find((t) => t.agent_id === agentId && t.task_type === "agent");
  const on = task?.status === "active";
  const busy = tasks.isLoading || create.isPending || update.isPending;
  const toggle = () => {
    if (task) return update.mutate({ id: task.id, payload: { status: on ? "paused" : "active" } });
    create.mutate({
      name: "Daily GPU price check",
      task_type: "agent",
      agent_id: agentId,
      input_prompt: "Check the shop's GPU prices against the market and send suggestions for approval.",
      input_json: { mode: "propose" },
      schedule_type: "cron",
      cron_expression: "0 9 * * *",
    });
  };
  return (
    <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
      {on ? <span>Runs on a schedule{task?.next_run_at ? `, next ${day(task.next_run_at)}` : ""}</span> : <span>Only runs when you ask</span>}
      <button type="button" className={buttonSecondary} disabled={busy || tasks.isError} onClick={toggle}>
        {on ? "Pause" : "Check every day"}
      </button>
    </div>
  );
}

/** GPU prices against the market, and the changes waiting for a person. */
export function GpuPriceClient() {
  const { id = "" } = useParams<{ id?: string }>();
  const role = useAuthStore((s) => s.user?.role);
  const mayDecide = role === "admin" || role === "owner";
  const qc = useQueryClient();
  const latest = useQuery({ queryKey: [...keys.all, "latest"], queryFn: api.getLatest });
  const runs = useQuery({ queryKey: [...keys.all, "runs"], queryFn: api.listRuns });
  const changes = useQuery({ queryKey: [...keys.all, "changes"], queryFn: api.listChanges, retry: false });
  const start = useMutation({
    mutationFn: api.startRun,
    onSuccess: () => toast.success("Prices checked"),
    onError: (e) => toast.error(apiErrorMessage(e, "The price check failed")),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.all }),
  });

  const run = latest.data;
  const items = run?.report?.items ?? [];
  const priced = items.filter((i) => i.outcome !== "quote_only");
  const quoted = items.filter((i) => i.outcome === "quote_only");
  const attention = priced.filter((i) => ["below_cost", "insufficient_data", "unreliable_data"].includes(i.outcome));
  const pending = (changes.data ?? []).filter((c) => c.status === "pending");
  const decided = (changes.data ?? []).filter((c) => c.status !== "pending");
  const lastFailed = runs.data?.[0]?.status === "failed" ? runs.data[0] : null;

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="max-w-prose text-sm text-muted-foreground">
          {run ? `Last checked ${day(run.created_at)}. ` : ""}Suggested price is the UK market median + 10%, ex VAT, never below cost. The shop
          only changes when you approve.
        </p>
        <div className="flex flex-wrap items-center gap-3">
          <Schedule agentId={id} />
          <button type="button" className={buttonPrimary} disabled={start.isPending} onClick={() => start.mutate()}>
            {start.isPending ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}
            Check now
          </button>
        </div>
      </div>
      {lastFailed ? (
        <p role="alert" className="text-sm text-destructive">
          The check on {day(lastFailed.created_at)} failed: {lastFailed.error}
        </p>
      ) : null}

      <Card title={`Waiting for approval (${pending.length})`}>
        {changes.isError ? (
          <p role="alert" className="text-sm text-destructive">{apiErrorMessage(changes.error, "The suggestions could not be loaded")}</p>
        ) : (
          <Loaded query={changes}>
            {pending.length ? (
              <ul className="space-y-3">
                {pending.map((c) => (
                  <Pending key={c.uuid} c={c} mayDecide={mayDecide} />
                ))}
              </ul>
            ) : (
              <Empty>No price changes are waiting.</Empty>
            )}
          </Loaded>
        )}
      </Card>

      {attention.length ? (
        <Card title={`Needs attention (${attention.length})`} hint="These keep their current price until the market data is good enough.">
          <ul className="space-y-2 text-sm text-muted-foreground">
            {attention.map((i) => (
              <li key={i.product_uuid}>
                <span className="font-medium text-foreground">{i.name}</span>: {i.reason}
              </li>
            ))}
          </ul>
        </Card>
      ) : null}

      <Card title="GPU prices" hint="Ex VAT. Open a GPU for the retailers behind its price and past checks.">
        <Loaded query={latest}>
          {priced.length ? (
            <div className="overflow-x-auto">
              <table className="w-full min-w-[44rem] text-left">
                <thead className="text-xs text-muted-foreground">
                  <tr>
                    <th className="pb-2 pr-3 font-medium">GPU</th>
                    <th className="pb-2 pr-3 text-right font-medium">Our price</th>
                    <th className="pb-2 pr-3 text-right font-medium">Market median</th>
                    <th className="pb-2 pr-3 text-right font-medium">Against market</th>
                    <th className="pb-2 pr-3 text-right font-medium">Suggested</th>
                    <th className="pb-2 pr-3 text-right font-medium">Change</th>
                    <th className="pb-2 font-medium">Result</th>
                  </tr>
                </thead>
                <tbody>
                  {priced.map((i) => (
                    <Row key={i.product_uuid} item={i} />
                  ))}
                </tbody>
              </table>
            </div>
          ) : (
            <Empty>No check has run yet. Choose Check now to compare every GPU with the market.</Empty>
          )}
          {quoted.length ? (
            <details className="mt-3 text-xs text-muted-foreground">
              <summary className="cursor-pointer">{quoted.length} quote-only GPUs, never priced by this agent</summary>
              <p className="mt-2">{quoted.map((i) => i.name).join(", ")}</p>
            </details>
          ) : null}
        </Loaded>
      </Card>

      {decided.length ? (
        <Card title="Past decisions">
          <ul className="divide-y divide-border text-sm">
            {decided.map((c) => {
              const d = DECIDED[c.status] ?? { label: c.status, tone: "quiet" as const };
              return (
                <li key={c.uuid} className="flex flex-wrap items-baseline justify-between gap-2 py-2">
                  <span>
                    <span className="font-medium text-foreground">{c.product_name}</span>{" "}
                    <span className="tabular-nums text-muted-foreground">
                      {money(c.old_price_minor)} → {money(c.new_price_minor)}
                    </span>
                    {c.decision_note ? <span className="block text-xs text-muted-foreground">{c.decision_note}</span> : null}
                  </span>
                  <span className="flex items-center gap-2 text-xs text-muted-foreground">
                    {[c.decided_by, day(c.decided_at ?? c.created_at)].filter(Boolean).join(" · ")}
                    <Badge tone={d.tone}>{d.label}</Badge>
                  </span>
                </li>
              );
            })}
          </ul>
        </Card>
      ) : null}
    </div>
  );
}
