"use client";

import { useState } from "react";
import { ChevronDown, ChevronRight } from "lucide-react";
import { deleteCall } from "@/lib/api/receptionist";
import { receptionistKeys, useAlertChannels, useCall, useCalls, useReceptionistAction } from "@/lib/hooks/useReceptionist";
import { cn } from "@/lib/utils/cn";
import type { Business, Call, Outcome } from "@/lib/types/receptionist";
import { Badge, buttonDanger, buttonSecondary, duration, Empty, Field, inputClass, Loaded, when } from "./ui";

export const OUTCOMES: Record<Outcome, { label: string; tone: "good" | "warn" | "bad" | "quiet" }> = {
  message: { label: "Left a message", tone: "warn" },
  transferred: { label: "Put through", tone: "good" },
  answered: { label: "Answered", tone: "good" },
  unanswered: { label: "Not fully answered", tone: "warn" },
  none: { label: "Nothing asked", tone: "quiet" },
  failed: { label: "Fault", tone: "bad" },
};

export function OutcomeBadge({ call }: { call: Call }) {
  if (call.status === "active") return <Badge tone="good">On the phone now</Badge>;
  if (!call.wrapped_at || !call.outcome) return <Badge tone="quiet">Being written up</Badge>;
  return <Badge tone={OUTCOMES[call.outcome].tone}>{OUTCOMES[call.outcome].label}</Badge>;
}

const SENT = { pending: "waiting to be sent", done: "sent", failed: "could not be sent" };

function Detail({ b, id }: { b: Business; id: string }) {
  const q = useCall(b.id, id);
  const channels = useAlertChannels();
  const remove = useReceptionistAction(() => deleteCall(b.id, id), { done: "Call deleted", failed: "Could not delete the call" });
  const d = q.data;
  return (
    <div className="border-t border-border-soft p-3 text-sm">
      <Loaded query={q}>
        {d && (
          <div className="space-y-4">
            {d.messages.map((m) => (
              <div key={m.id} className="rounded-lg border border-border bg-background p-3">
                <p className="font-medium">
                  Message from {m.caller_name || "a caller"} {m.phone ? <a className="text-primary hover:underline" href={`tel:${m.phone}`}>{m.phone}</a> : null}
                </p>
                <p className="mt-1 whitespace-pre-wrap break-words">{m.body}</p>
                {!m.confirmed && <p className="mt-1 text-xs text-muted-foreground">The caller rang off before confirming this.</p>}
              </div>
            ))}
            {d.call.questions?.length ? (
              <div>
                <h4 className="mb-1 text-xs font-semibold">Questions asked</h4>
                <ul className="space-y-1">
                  {d.call.questions.map((x, i) => (
                    <li key={i} className="flex flex-wrap items-center gap-2 break-words">
                      “{x.text}” <Badge tone={x.answered ? "good" : "warn"}>{x.answered ? "Answered" : "Not in your approved facts"}</Badge>
                    </li>
                  ))}
                </ul>
              </div>
            ) : null}
            <div>
              <h4 className="mb-1 text-xs font-semibold">Transcript</h4>
              {d.call.transcript_deleted_at ? (
                <p className="text-muted-foreground">Deleted on {when(d.call.transcript_deleted_at, b.timezone)}, as set in Setup.</p>
              ) : (
                <ol className="space-y-1.5">
                  {d.turns.map((t) => (
                    <li key={`${t.turn}-${t.role}`} className="break-words">
                      <span className={cn("mr-2 text-xs font-semibold", t.role === "agent" ? "text-primary" : "text-muted-foreground")}>
                        {t.role === "agent" ? "Receptionist" : "Caller"}
                      </span>
                      {t.content}
                      {t.interrupted ? <span className="text-xs text-muted-foreground"> (interrupted)</span> : null}
                    </li>
                  ))}
                </ol>
              )}
            </div>
            {d.deliveries.length ? (
              <div>
                <h4 className="mb-1 text-xs font-semibold">Passed on</h4>
                <ul className="space-y-1 text-muted-foreground">
                  {d.deliveries.map((x) => (
                    <li key={x.id}>
                      {x.kind === "crm" ? "CRM" : channels.data?.find((c) => c.id === x.channel_id)?.name ?? "A removed channel"}: {SENT[x.status]}
                      {x.last_error && x.status !== "done" ? ` (${x.last_error})` : ""}
                    </li>
                  ))}
                </ul>
              </div>
            ) : null}
            <button type="button" className={buttonDanger} disabled={remove.isPending || d.call.status === "active"}
              onClick={() => window.confirm("Delete this call, its transcript and its messages? This cannot be undone.") && remove.mutate(undefined)}>
              Delete call
            </button>
          </div>
        )}
      </Loaded>
    </div>
  );
}

export function CallRow({ b, call }: { b: Business; call: Call }) {
  const [open, setOpen] = useState(false);
  const Arrow = open ? ChevronDown : ChevronRight;
  return (
    <li className="rounded-lg border border-border bg-card">
      <button type="button" aria-expanded={open} onClick={() => setOpen(!open)}
        className="flex w-full items-start gap-2 rounded-lg p-3 text-left hover:bg-muted/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
        <Arrow className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" />
        <span className="min-w-0 flex-1">
          <span className="flex flex-wrap items-center gap-2 text-sm">
            <span className="font-medium tabular-nums">{call.caller || "Number withheld"}</span>
            {call.urgent && <Badge tone="bad">Urgent</Badge>}
            <OutcomeBadge call={call} />
            <span className="text-xs text-muted-foreground">
              {when(call.started_at, b.timezone)}{call.status === "ended" ? ` · ${duration(call.duration_seconds)}` : ""}
            </span>
          </span>
          {call.summary ? <span className="mt-1 block text-sm text-muted-foreground">{call.summary}</span> : null}
        </span>
      </button>
      {open && <Detail b={b} id={call.id} />}
    </li>
  );
}

export function Calls({ b }: { b: Business }) {
  const [outcome, setOutcome] = useState("");
  const q = useCalls(b.id, outcome);
  const calls = q.data?.pages.flat() ?? [];
  return (
    <div className="space-y-3">
      <Field label="Show">
        <select className={inputClass} value={outcome} onChange={(e) => setOutcome(e.target.value)}>
          <option value="">All calls</option>
          {(Object.keys(OUTCOMES) as Outcome[]).map((o) => <option key={o} value={o}>{OUTCOMES[o].label}</option>)}
        </select>
      </Field>
      <Loaded query={q}>
        {calls.length === 0 ? (
          <Empty>{outcome ? "No calls like that." : "No calls yet. They appear here as they come in."}</Empty>
        ) : (
          <ul aria-label="Calls" className="space-y-2">{calls.map((c) => <CallRow key={c.id} b={b} call={c} />)}</ul>
        )}
        {q.hasNextPage && (
          <button type="button" className={buttonSecondary} disabled={q.isFetchingNextPage} onClick={() => void q.fetchNextPage()}>Show earlier calls</button>
        )}
      </Loaded>
      <p className="text-xs text-muted-foreground">
        Transcripts are deleted after {b.transcript_days} days and calls after {b.call_days}. Times are in {b.timezone}.
      </p>
    </div>
  );
}
