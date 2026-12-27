"use client";

import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, PencilLine, Plus, Upload } from "lucide-react";
import { deleteEntry, saveEntry } from "@/lib/api/receptionist";
import { receptionistKeys, useEntries, useReceptionistAction, useSetup } from "@/lib/hooks/useReceptionist";
import { cn } from "@/lib/utils/cn";
import type { Entry, EntryInput, EntryKind, PriceKind } from "@/lib/types/receptionist";
import { Import } from "./Import";
import { Quotes } from "./Quotes";
import { Badge, buttonDanger, buttonPrimary, buttonSecondary, Card, Empty, Field, inputClass, Loaded, Tick } from "./ui";

const KINDS: { kind: EntryKind; label: string; title: string; body: string }[] = [
  { kind: "service", label: "Service", title: "Service name", body: "Details (optional)" },
  { kind: "faq", label: "FAQ", title: "Question", body: "Answer" },
  { kind: "fact", label: "Fact", title: "Topic (optional)", body: "What callers may be told" },
];
const kindOf = (k: EntryKind) => KINDS.find((x) => x.kind === k)!;
const PRICE_LABEL: Record<PriceKind, string> = { fixed: "Fixed price", from: "From", per_hour: "An hour" };

function price(e: Entry): string {
  if (!e.offered) return "Not offered";
  if (e.price_pence === undefined) return "No price given";
  const p = `£${(e.price_pence / 100).toFixed(2).replace(/\.00$/, "")}`;
  const kind = e.price_kind === "from" ? `from ${p}` : e.price_kind === "per_hour" ? `${p} an hour` : p;
  return e.plus_vat ? `${kind} plus VAT` : kind;
}

const plain = ({ kind, title, body, price_pence, price_kind, plus_vat, offered, approved }: Entry): EntryInput => ({
  kind, title, body, price_pence, price_kind, plus_vat, offered, approved,
});

/** Adds an entry, or edits one. Which button is pressed decides whether callers hear it. */
function EntryForm({ business, entry, onDone }: { business: string; entry?: Entry; onDone: () => void }) {
  const [kind, setKind] = useState<EntryKind>(entry?.kind ?? "service");
  const [title, setTitle] = useState(entry?.title ?? "");
  const [body, setBody] = useState(entry?.body ?? "");
  const [offered, setOffered] = useState(entry?.offered ?? true);
  const [pounds, setPounds] = useState(entry?.price_pence === undefined ? "" : (entry.price_pence / 100).toFixed(2));
  const [priceKind, setPriceKind] = useState<PriceKind>(entry?.price_kind || "fixed");
  const [vat, setVat] = useState(entry?.plus_vat ?? false);
  const save = useReceptionistAction(
    (e: EntryInput) => saveEntry(business, e, entry?.id),
    { done: "Saved", failed: "Could not save this" },
    [receptionistKeys.business(business)]
  );

  const words = kindOf(kind);
  const service = kind === "service";
  const priced = service && offered && pounds.trim() !== "";
  const badPrice = priced && !/^\d+(\.\d{1,2})?$/.test(pounds.trim());
  const incomplete = (kind !== "fact" && !title.trim()) || (!service && !body.trim());

  const submit = (approved: boolean) =>
    save.mutate(
      {
        kind, title, body, approved,
        offered: service ? offered : true,
        ...(priced ? { price_pence: Math.round(Number(pounds) * 100), price_kind: priceKind, plus_vat: vat } : {}),
      },
      { onSuccess: onDone }
    );
  const blocked = save.isPending || badPrice || incomplete;

  return (
    <form
      aria-label={entry ? `Edit ${words.label}` : "Add something callers may ask about"}
      className="space-y-3 rounded-lg border border-border bg-background p-3"
      onSubmit={(e) => e.preventDefault()}
    >
      {!entry && (
        <div role="group" aria-label="Kind" className="flex flex-wrap gap-2">
          {KINDS.map((k) => (
            <button
              key={k.kind} type="button" aria-pressed={kind === k.kind} onClick={() => setKind(k.kind)}
              className={cn(buttonSecondary, kind === k.kind && "border-primary bg-primary-tint text-primary")}
            >
              {k.label}
            </button>
          ))}
        </div>
      )}
      <Field label={words.title}>
        <input className={cn(inputClass, "w-full")} maxLength={160} value={title} onChange={(e) => setTitle(e.target.value)} />
      </Field>
      <Field label={words.body}>
        <textarea className={cn(inputClass, "w-full")} rows={3} value={body} onChange={(e) => setBody(e.target.value)} />
      </Field>
      {service && (
        <>
          <Tick label="We offer this" hint="Untick to have callers told you do not do it." checked={offered} onChange={setOffered} />
          {offered && (
            <div className="flex flex-wrap items-end gap-3">
              <Field label="Price in pounds (optional)">
                <input className={cn(inputClass, "w-36")} inputMode="decimal" placeholder="85.00" value={pounds}
                  aria-invalid={badPrice} onChange={(e) => setPounds(e.target.value)} />
              </Field>
              <Field label="Kind of price">
                <select className={inputClass} value={priceKind} disabled={!priced} onChange={(e) => setPriceKind(e.target.value as PriceKind)}>
                  {(Object.keys(PRICE_LABEL) as PriceKind[]).map((k) => (
                    <option key={k} value={k}>{PRICE_LABEL[k]}</option>
                  ))}
                </select>
              </Field>
              <div className="pb-2"><Tick label="Plus VAT" checked={vat} disabled={!priced} onChange={setVat} /></div>
            </div>
          )}
          {badPrice && <p className="text-xs text-destructive">Write the price as a number, like 85 or 85.50.</p>}
        </>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <button type="button" className={buttonPrimary} disabled={blocked} onClick={() => submit(true)}>
          <CheckCircle2 className="h-3.5 w-3.5" /> {entry?.approved ? "Save and keep approved" : "Save and approve"}
        </button>
        <button type="button" className={buttonSecondary} disabled={blocked} onClick={() => submit(false)}>
          <PencilLine className="h-3.5 w-3.5" /> {entry?.approved ? "Save and move to drafts" : "Save as draft"}
        </button>
        <button type="button" className={buttonSecondary} onClick={onDone}>Cancel</button>
      </div>
      {entry?.approved && <p className="text-xs text-muted-foreground">Moving it to drafts stops callers being told it until you approve it again.</p>}
    </form>
  );
}

function EntryRow({ business, entry }: { business: string; entry: Entry }) {
  const [editing, setEditing] = useState(false);
  const touches = [receptionistKeys.business(business)];
  const approve = useReceptionistAction((ok: boolean) => saveEntry(business, { ...plain(entry), approved: ok }, entry.id), { done: "Saved", failed: "Could not change this" }, touches);
  const remove = useReceptionistAction(() => deleteEntry(business, entry.id), { done: "Deleted", failed: "Could not delete this" }, touches);
  if (editing)
    return (
      <li>
        <EntryForm business={business} entry={entry} onDone={() => setEditing(false)} />
      </li>
    );
  const busy = approve.isPending || remove.isPending;
  return (
    <li className={cn("rounded-lg border p-3", entry.approved ? "border-border bg-background" : "border-dashed border-warning-border bg-card")}>
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone="quiet">{kindOf(entry.kind).label}</Badge>
        <span className="min-w-0 break-words text-sm font-medium text-foreground">{entry.title || entry.body}</span>
        {entry.kind === "service" && <span className="text-xs text-muted-foreground">{price(entry)}</span>}
      </div>
      {entry.title && entry.body ? <p className="mt-1 break-words text-sm text-muted-foreground">{entry.body}</p> : null}
      <div className="mt-2 flex flex-wrap gap-2">
        {entry.approved ? (
          <button type="button" className={buttonSecondary} disabled={busy} onClick={() => approve.mutate(false)}>Move to drafts</button>
        ) : (
          <button type="button" className={buttonPrimary} disabled={busy} onClick={() => approve.mutate(true)}>
            <CheckCircle2 className="h-3.5 w-3.5" /> Approve
          </button>
        )}
        <button type="button" className={buttonSecondary} disabled={busy} onClick={() => setEditing(true)}>Edit</button>
        <button type="button" className={buttonDanger} disabled={busy}
          onClick={() => window.confirm(`Delete "${entry.title || entry.body}"?`) && remove.mutate(undefined)}>
          Delete
        </button>
      </div>
    </li>
  );
}

/** Approves every draft on screen, after asking. */
function ApproveAll({ business, drafts }: { business: string; drafts: Entry[] }) {
  const qc = useQueryClient();
  const approve = useReceptionistAction(
    async (list: Entry[]) => {
      try {
        for (const e of list) await saveEntry(business, { ...plain(e), approved: true }, e.id);
      } finally {
        await qc.invalidateQueries({ queryKey: receptionistKeys.business(business) });
      }
    },
    { done: "All approved", failed: "Could not approve everything" },
    []
  );
  return (
    <button type="button" className={cn(buttonPrimary, "mb-3")} disabled={approve.isPending}
      onClick={() => window.confirm(`Approve all ${drafts.length} drafts? Callers can be told them straight away.`) && approve.mutate(drafts)}>
      <CheckCircle2 className="h-3.5 w-3.5" /> {approve.isPending ? "Approving…" : `Approve all ${drafts.length}`}
    </button>
  );
}

/** What callers may be told: drafts and approved entries, never mixed. */
export function Knowledge({ business }: { business: string }) {
  const entries = useEntries(business);
  const setup = useSetup(business);
  const [adding, setAdding] = useState<"one" | "file">();
  const drafts = (entries.data ?? []).filter((e) => !e.approved);
  const approved = (entries.data ?? []).filter((e) => e.approved);

  return (
    <div className="space-y-4">
      {adding === "one" ? (
        <EntryForm business={business} onDone={() => setAdding(undefined)} />
      ) : adding === "file" && entries.data ? (
        <Import business={business} existing={entries.data} onDone={() => setAdding(undefined)} />
      ) : (
        <div className="flex flex-wrap gap-2">
          <button type="button" className={buttonPrimary} onClick={() => setAdding("one")}>
            <Plus className="h-3.5 w-3.5" /> Add a service, FAQ or fact
          </button>
          <button type="button" className={buttonSecondary} disabled={!entries.data} onClick={() => setAdding("file")}>
            <Upload className="h-3.5 w-3.5" /> Import a file
          </button>
        </div>
      )}
      <Loaded query={entries}>
        <div className="grid items-start gap-4 lg:grid-cols-2">
          <Card title="Drafts" action={<Badge tone="warn">{drafts.length} not used on calls</Badge>}
            hint="Callers are never told anything here. Check each one, then approve it.">
            {drafts.length > 1 && <ApproveAll business={business} drafts={drafts} />}
            {drafts.length ? (
              <ul className="space-y-2">{drafts.map((e) => <EntryRow key={e.id} business={business} entry={e} />)}</ul>
            ) : (
              <Empty>No drafts.</Empty>
            )}
          </Card>
          <Card title="Approved" action={<Badge tone="good"><CheckCircle2 className="h-3 w-3" /> {approved.length} used on calls</Badge>}
            hint="The receptionist answers from these. Anything else it offers to take a message about.">
            {approved.length ? (
              <ul className="space-y-2">{approved.map((e) => <EntryRow key={e.id} business={business} entry={e} />)}</ul>
            ) : (
              <Empty>Nothing approved yet, so callers can only leave a message.</Empty>
            )}
          </Card>
        </div>
      </Loaded>
      <Quotes business={business} />
      <Card title="Everything callers can be told" hint="Word for word what the receptionist knows, including your hours and emergency instructions. Drafts are not in it.">
        <Loaded query={setup}>
          <ul className="list-disc space-y-1 pl-5 text-sm text-muted-foreground">
            {setup.data?.knows.map((k, i) => <li key={i} className="break-words">{k}</li>)}
          </ul>
          {setup.data?.knows.length === 0 && <Empty>Nothing yet.</Empty>}
        </Loaded>
      </Card>
    </div>
  );
}
