"use client";

import { useState } from "react";
import { CheckCircle2, PencilLine, Plus, X } from "lucide-react";
import { deleteQuote, saveQuote } from "@/lib/api/receptionist";
import { receptionistKeys, useQuotes, useReceptionistAction } from "@/lib/hooks/useReceptionist";
import { cn } from "@/lib/utils/cn";
import type { Quote, QuoteInput, QuoteItem, QuoteItemKind } from "@/lib/types/receptionist";
import { Badge, buttonDanger, buttonPrimary, buttonSecondary, Card, Empty, Field, inputClass, Loaded, Tick } from "./ui";

const KINDS: Record<QuoteItemKind, { label: string; name: string; ask: string }> = {
  count: { label: "So much for each", name: "bedroom", ask: "How many bedrooms?" },
  extra: { label: "Optional extra", name: "oven", ask: "Would you like the oven included?" },
  discount: { label: "Discount", name: "weekly visits", ask: "Would you like us every week?" },
};

/** An item as typed: figures stay text until they are saved. */
interface Row { key: number; kind: QuoteItemKind; label: string; ask: string; pounds: string; included: string; most: string; percent: string }

const isMoney = (s: string) => /^\d+(\.\d{1,2})?$/.test(s.trim());
const isWhole = (s: string) => /^\d+$/.test(s.trim());
const toPence = (s: string) => Math.round(Number(s) * 100);
const pounds = (pence: number) => `£${(pence / 100).toFixed(2).replace(/\.00$/, "")}`;

const blank = (key: number): Row => ({ key, kind: "count", label: "", ask: "", pounds: "", included: "0", most: "20", percent: "" });
const toRow = (it: QuoteItem, key: number): Row => ({
  key, kind: it.kind, label: it.label, ask: it.ask,
  pounds: ((it.pence ?? 0) / 100).toFixed(2), included: String(it.included ?? 0), most: String(it.most ?? 20), percent: String(it.percent ?? ""),
});

function problem(r: Row): string {
  if (!r.label.trim()) return "Give each question a name.";
  if (r.kind === "discount") {
    if (!isWhole(r.percent) || Number(r.percent) < 1 || Number(r.percent) > 100) return `${r.label}: the discount must be a whole number from 1 to 100.`;
    return r.ask.trim() ? "" : `${r.label}: write the question that decides the discount.`;
  }
  if (!isMoney(r.pounds)) return `${r.label}: write the price as a number, like 30 or 30.50.`;
  if (r.kind === "count" && (!isWhole(r.included) || !isWhole(r.most) || Number(r.most) < 1 || Number(r.included) > Number(r.most)))
    return `${r.label}: the most must be at least 1, and no fewer than are included.`;
  return "";
}

function toItem(r: Row): QuoteItem {
  const said = { kind: r.kind, label: r.label, ask: r.ask };
  if (r.kind === "discount") return { ...said, percent: Number(r.percent) };
  if (r.kind === "extra") return { ...said, pence: toPence(r.pounds) };
  return { ...said, pence: toPence(r.pounds), included: Number(r.included), most: Number(r.most) };
}

function QuoteForm({ business, quote, onDone }: { business: string; quote?: Quote; onDone: () => void }) {
  const [title, setTitle] = useState(quote?.title ?? "");
  const [base, setBase] = useState(quote ? (quote.base_pence / 100).toFixed(2) : "");
  const [vat, setVat] = useState(quote?.plus_vat ?? false);
  const [rows, setRows] = useState<Row[]>(quote ? quote.items.map(toRow) : [blank(0)]);
  const [nextKey, setNextKey] = useState(rows.length);
  const save = useReceptionistAction((q: QuoteInput) => saveQuote(business, q, quote?.id), { done: "Saved", failed: "Could not save this quote" }, [receptionistKeys.business(business)]);

  const edit = (key: number, change: Partial<Row>) => setRows(rows.map((r) => (r.key === key ? { ...r, ...change } : r)));
  const wrong = !title.trim() ? "Say what the quote is for." : !isMoney(base) ? "Write the starting price as a number, like 200. It can be 0." : rows.length === 0 ? "Add at least one question." : rows.map(problem).find(Boolean) ?? "";
  const submit = (approved: boolean) =>
    save.mutate({ title, base_pence: toPence(base), plus_vat: vat, approved, items: rows.map(toItem) }, { onSuccess: onDone });
  const blocked = save.isPending || wrong !== "";
  const input = (label: string, value: string, change: (v: string) => void, more?: { className?: string; placeholder?: string; numeric?: boolean; max?: number }) => (
    <input aria-label={label} className={cn(inputClass, more?.className)} placeholder={more?.placeholder} maxLength={more?.max}
      inputMode={more?.numeric ? "decimal" : undefined} value={value} onChange={(e) => change(e.target.value)} />
  );

  return (
    <form aria-label={quote ? `Edit ${quote.title}` : "Add a quote"} className="space-y-3 rounded-lg border border-border bg-background p-3" onSubmit={(e) => e.preventDefault()}>
      <div className="flex flex-wrap items-end gap-3">
        <Field label="What is it for?" className="min-w-0 flex-1">
          <input className={cn(inputClass, "w-full")} maxLength={80} placeholder="Move-out clean" value={title} onChange={(e) => setTitle(e.target.value)} />
        </Field>
        <Field label="Starting price in pounds">
          <input className={cn(inputClass, "w-32")} inputMode="decimal" placeholder="200" value={base} onChange={(e) => setBase(e.target.value)} />
        </Field>
        <div className="pb-2"><Tick label="Plus VAT" checked={vat} onChange={setVat} /></div>
      </div>
      <p className="text-xs text-muted-foreground">The receptionist asks these in order, skipping any the caller has already answered.</p>
      <ol className="space-y-2">
        {rows.map((r, i) => {
          const n = `Question ${i + 1}`;
          const kind = KINDS[r.kind];
          return (
            <li key={r.key} className="space-y-2 rounded-md border border-border-soft p-2 text-sm">
              <div className="flex flex-wrap items-center gap-2">
                <select aria-label={`${n}: kind`} className={inputClass} value={r.kind} onChange={(e) => edit(r.key, { kind: e.target.value as QuoteItemKind })}>
                  {(Object.keys(KINDS) as QuoteItemKind[]).map((k) => <option key={k} value={k}>{KINDS[k].label}</option>)}
                </select>
                {input(`${n}: name`, r.label, (label) => edit(r.key, { label }), { className: "w-40", placeholder: kind.name, max: 40 })}
                {r.kind === "discount" ? (
                  <>{input(`${n}: percent off`, r.percent, (percent) => edit(r.key, { percent }), { className: "w-20", placeholder: "10", numeric: true })} % off</>
                ) : (
                  <>£ {input(`${n}: pounds${r.kind === "count" ? " for each" : ""}`, r.pounds, (v) => edit(r.key, { pounds: v }), { className: "w-24", placeholder: "30", numeric: true })}</>
                )}
                <button type="button" aria-label={`Remove question ${i + 1}`} className={cn(buttonDanger, "ml-auto px-2")} onClick={() => setRows(rows.filter((x) => x.key !== r.key))}><X className="h-3.5 w-3.5" /></button>
              </div>
              {input(`${n}: what to ask`, r.ask, (ask) => edit(r.key, { ask }), { className: "w-full", placeholder: r.kind === "discount" ? kind.ask : `${kind.ask} (written for you if left empty)`, max: 160 })}
              {r.kind === "count" && (
                <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                  The starting price covers {input(`${n}: how many are included`, r.included, (included) => edit(r.key, { included }), { className: "w-16 py-1", numeric: true })}
                  and more than {input(`${n}: the most to quote for`, r.most, (most) => edit(r.key, { most }), { className: "w-16 py-1", numeric: true })} goes to the team.
                </div>
              )}
            </li>
          );
        })}
      </ol>
      <button type="button" className={buttonSecondary} disabled={rows.length >= 12} onClick={() => { setRows([...rows, blank(nextKey)]); setNextKey(nextKey + 1); }}>
        <Plus className="h-3.5 w-3.5" /> Add a question
      </button>
      {wrong && <p className="text-xs text-muted-foreground">{wrong}</p>}
      <div className="flex flex-wrap items-center gap-2">
        <button type="button" className={buttonPrimary} disabled={blocked} onClick={() => submit(true)}><CheckCircle2 className="h-3.5 w-3.5" /> {quote?.approved ? "Save and keep approved" : "Save and approve"}</button>
        <button type="button" className={buttonSecondary} disabled={blocked} onClick={() => submit(false)}><PencilLine className="h-3.5 w-3.5" /> {quote?.approved ? "Save and move to drafts" : "Save as draft"}</button>
        <button type="button" className={buttonSecondary} onClick={onDone}>Cancel</button>
      </div>
    </form>
  );
}

function describe(it: QuoteItem): string {
  if (it.kind === "discount") return `${it.percent}% off for ${it.label}`;
  if (it.kind === "extra") return `${pounds(it.pence ?? 0)} for ${it.label}`;
  return `${pounds(it.pence ?? 0)} for each ${it.label}${it.included ? ` after the first ${it.included}` : ""}`;
}

function QuoteRow({ business, quote }: { business: string; quote: Quote }) {
  const [editing, setEditing] = useState(false);
  const touches = [receptionistKeys.business(business)];
  const { title, base_pence, plus_vat, items } = quote;
  const approve = useReceptionistAction((approved: boolean) => saveQuote(business, { title, base_pence, plus_vat, items, approved }, quote.id), { done: "Saved", failed: "Could not change this" }, touches);
  const remove = useReceptionistAction(() => deleteQuote(business, quote.id), { done: "Deleted", failed: "Could not delete this" }, touches);
  if (editing) return <li><QuoteForm business={business} quote={quote} onDone={() => setEditing(false)} /></li>;
  const busy = approve.isPending || remove.isPending;
  return (
    <li className={cn("rounded-lg border p-3", quote.approved ? "border-border bg-background" : "border-dashed border-warning-border bg-card")}>
      <div className="flex flex-wrap items-center gap-2">
        <span className="min-w-0 break-words text-sm font-medium text-foreground">{title}</span>
        {quote.approved ? <Badge tone="good"><CheckCircle2 className="h-3 w-3" /> Used on calls</Badge> : <Badge tone="warn">Draft, not used on calls</Badge>}
      </div>
      <p className="mt-1 break-words text-sm text-muted-foreground">
        From {pounds(base_pence)}: {items.map(describe).join(", ")}{plus_vat ? ", plus VAT" : ""}
      </p>
      <div className="mt-2 flex flex-wrap gap-2">
        <button type="button" className={quote.approved ? buttonSecondary : buttonPrimary} disabled={busy} onClick={() => approve.mutate(!quote.approved)}>{quote.approved ? "Move to drafts" : "Approve"}</button>
        <button type="button" className={buttonSecondary} disabled={busy} onClick={() => setEditing(true)}>Edit</button>
        <button type="button" className={buttonDanger} disabled={busy} onClick={() => window.confirm(`Delete the quote for "${title}"?`) && remove.mutate(undefined)}>Delete</button>
      </div>
    </li>
  );
}

/** Prices worked out on the call from a few questions. The sums are the server's, never the AI's. */
export function Quotes({ business }: { business: string }) {
  const quotes = useQuotes(business);
  const [adding, setAdding] = useState(false);
  return (
    <Card title="Quotes" hint="For prices that depend on the job. The receptionist asks your questions and works out the exact price; the AI never does the sums. Callers are told it is an estimate."
      action={!adding && <button type="button" className={buttonSecondary} onClick={() => setAdding(true)}><Plus className="h-3.5 w-3.5" /> Add a quote</button>}>
      {adding && <div className="mb-3"><QuoteForm business={business} onDone={() => setAdding(false)} /></div>}
      <Loaded query={quotes}>
        {quotes.data?.length ? <ul className="space-y-2">{quotes.data.map((q) => <QuoteRow key={q.id} business={business} quote={q} />)}</ul> : !adding && <Empty>No quotes yet. Callers hear only the prices on your services.</Empty>}
      </Loaded>
    </Card>
  );
}
