"use client";

import { useState, type FormEvent } from "react";
import { useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import { CheckCircle2, Circle, Plus, X } from "lucide-react";
import { addNumber, createLink, deleteBusiness, deleteLink, deleteNumber, getLink, deleteTransfer, saveTransfer, updateBusiness } from "@/lib/api/receptionist";
import { listPeople } from "@/lib/api/phone";
import { usePhone } from "@/lib/phone/store";
import { receptionistKeys, useNumbers, useReceptionistAction, useSetup, useTransfers } from "@/lib/hooks/useReceptionist";
import { cn } from "@/lib/utils/cn";
import type { Business, Period, SpecialDay, Transfer, TransferInput } from "@/lib/types/receptionist";
import { Badge, buttonDanger, buttonPrimary, buttonSecondary, Card, Empty, Field, inputClass, Loaded, SaveRow, Tick } from "./ui";

const DAYS = ["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"];
const CHECKS: Record<string, string> = {
  number: "A phone number", enabled: "Answering switched on", opening_hours: "Working hours", services: "Approved services",
  prices: "A price for every service", emergencies: "What to say in an emergency", holidays: "Bank holidays", transfer_number: "Someone to put callers through to",
};
const LIVE = "Callers hear changes here as soon as you save.";

/** Saves part of a business, keeping the form on what the server stored. */
function useSaveBusiness(b: Business, saved: (b: Business) => void) {
  const m = useReceptionistAction((patch: Partial<Business>) => updateBusiness(b.id, patch), { done: "Saved", failed: "Could not save" });
  return { ...m, save: (patch: Partial<Business>) => m.mutate(patch, { onSuccess: saved }) };
}
const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

function Checklist({ business }: { business: string }) {
  const setup = useSetup(business);
  return (
    <Card title="Checklist" hint="What is missing, and what callers hear until it is there.">
      <Loaded query={setup}>
        <ul className="grid gap-2 sm:grid-cols-2">
          {setup.data?.checks.map((c) => (
            <li key={c.key} className="flex items-start gap-2 text-sm">
              {c.done ? <CheckCircle2 aria-label="Done" className="mt-0.5 h-4 w-4 shrink-0 text-done" /> : <Circle aria-label="Missing" className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" />}
              <span>
                {CHECKS[c.key] ?? c.key}
                {c.without ? <span className="block text-xs text-muted-foreground">{c.without}</span> : null}
              </span>
            </li>
          ))}
        </ul>
        {setup.data && <p className="mt-3 text-xs text-muted-foreground">Callers are greeted with: “{setup.data.greeting}”</p>}
      </Loaded>
    </Card>
  );
}

function About({ b }: { b: Business }) {
  const from = (x: Business) => ({
    name: x.name, greeting: x.greeting, emergency_info: x.emergency_info, timezone: x.timezone,
    max_call_seconds: x.max_call_seconds, transcript_days: x.transcript_days, call_days: x.call_days, greet_by_name: x.greet_by_name,
  });
  const [stored, setStored] = useState(from(b));
  const [f, setF] = useState(stored);
  const { save, isPending } = useSaveBusiness(b, (x) => { setStored(from(x)); setF(from(x)); });
  const set = (p: Partial<typeof f>) => setF({ ...f, ...p });
  const number = (v: string) => Math.max(0, Math.floor(Number(v) || 0));
  const badDays = f.transcript_days < 1 || f.transcript_days > 30 || f.call_days > 90 || f.call_days < f.transcript_days;
  return (
    <Card title="Business" hint={LIVE}>
      <form onSubmit={(e: FormEvent) => { e.preventDefault(); save(f); }}>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label="Business name"><input required maxLength={120} className={cn(inputClass, "w-full")} value={f.name} onChange={(e) => set({ name: e.target.value })} /></Field>
          <Field label="Time zone"><input required className={cn(inputClass, "w-full")} value={f.timezone} onChange={(e) => set({ timezone: e.target.value })} /></Field>
          <Field className="sm:col-span-2" label="Greeting (optional)" hint="Callers are always told they are speaking to an AI, whatever you write.">
            <input maxLength={300} className={cn(inputClass, "w-full")} value={f.greeting} onChange={(e) => set({ greeting: e.target.value })} />
          </Field>
          <div className="sm:col-span-2">
            <Tick label="Greet callers we know by name" hint="When their number is one of your leads: “Hi Jen.” Nothing else about them is said, as phones are shared and numbers can be faked."
              checked={f.greet_by_name} onChange={(greet_by_name) => set({ greet_by_name })} />
          </div>
          <Field className="sm:col-span-2" label="What to tell a caller with an emergency" hint="Said exactly as written. Leave it empty and the receptionist says it does not know; it never makes something up.">
            <textarea maxLength={400} rows={2} className={cn(inputClass, "w-full")} value={f.emergency_info} onChange={(e) => set({ emergency_info: e.target.value })} />
          </Field>
          <Field label="Longest call (minutes)"><input type="number" min={1} max={60} className={cn(inputClass, "w-full")} value={f.max_call_seconds / 60} onChange={(e) => set({ max_call_seconds: number(e.target.value) * 60 })} /></Field>
          <div className="grid grid-cols-2 gap-3">
            <Field label="Keep transcripts (days)"><input type="number" min={1} max={30} className={cn(inputClass, "w-full")} value={f.transcript_days} onChange={(e) => set({ transcript_days: number(e.target.value) })} /></Field>
            <Field label="Keep calls and leads (days)"><input type="number" min={1} max={90} className={cn(inputClass, "w-full")} value={f.call_days} onChange={(e) => set({ call_days: number(e.target.value) })} /></Field>
          </div>
        </div>
        {badDays && <p className="mt-2 text-xs text-destructive">Keep transcripts for 1 to 30 days, and calls at least as long, up to 90.</p>}
        <SaveRow dirty={!same(f, stored)} busy={isPending} disabled={badDays} />
      </form>
    </Card>
  );
}

function Hours({ b }: { b: Business }) {
  const from = (x: Business) => ({ hours: x.hours ?? [], special_days: x.special_days ?? [] });
  const [stored, setStored] = useState(from(b));
  const [f, setF] = useState(stored);
  const { save, isPending } = useSaveBusiness(b, (x) => { setStored(from(x)); setF(from(x)); });
  const setHours = (hours: Period[]) => setF({ ...f, hours });
  const editPeriod = (p: Period, change: Partial<Period>) => setHours(f.hours.map((x) => (x === p ? { ...p, ...change } : x)));
  const setDays = (special_days: SpecialDay[]) => setF({ ...f, special_days });
  const editDay = (i: number, change: Partial<SpecialDay>) => setDays(f.special_days.map((d, j) => (i === j ? { ...d, ...change } : d)));
  const monday = f.hours.filter((p) => p.day === 1);
  const badTimes = [...f.hours, ...f.special_days.filter((d) => !d.closed)].some((p) => !p.open || !p.close || p.close <= p.open)
    || f.special_days.some((d) => !d.date);
  const time = (label: string, value: string | undefined, onChange: (v: string) => void) => (
    <input type="time" aria-label={label} className={cn(inputClass, "py-1")} value={value ?? ""} onChange={(e) => onChange(e.target.value)} />
  );

  return (
    <Card title="Working hours" hint={LIVE}>
      <form onSubmit={(e: FormEvent) => { e.preventDefault(); save(f); }}>
        {f.hours.length === 0 && <p className="mb-2 text-xs text-muted-foreground">No hours given yet. Callers who ask are offered a message, not told you are closed.</p>}
        <ul className="divide-y divide-border-soft">
          {DAYS.map((name, i) => {
            const day = i + 1;
            const periods = f.hours.filter((p) => p.day === day);
            return (
              <li key={name} className="flex flex-wrap items-center gap-2 py-2 text-sm">
                <span className="w-24">{name}</span>
                {periods.length === 0 && f.hours.length > 0 && <span className="text-muted-foreground">Closed</span>}
                {periods.map((p, n) => (
                  <span key={n} className="inline-flex items-center gap-1">
                    {time(`${name} opens`, p.open, (open) => editPeriod(p, { open }))} to {time(`${name} closes`, p.close, (close) => editPeriod(p, { close }))}
                    <button type="button" aria-label={`Remove ${name} hours`} className={cn(buttonDanger, "px-2")} onClick={() => setHours(f.hours.filter((x) => x !== p))}><X className="h-3.5 w-3.5" /></button>
                  </span>
                ))}
                {periods.length < 3 && (
                  <button type="button" aria-label={`Add ${name} hours`} className={buttonSecondary} onClick={() => setHours([...f.hours, { day, open: "09:00", close: "17:00" }])}>
                    <Plus className="h-3.5 w-3.5" /> {periods.length ? "Another period" : "Open"}
                  </button>
                )}
                {day === 1 && monday.length > 0 && (
                  <button type="button" className={buttonSecondary}
                    onClick={() => setHours([...monday, ...[2, 3, 4, 5].flatMap((d) => monday.map((p) => ({ ...p, day: d }))), ...f.hours.filter((p) => p.day > 5)])}>
                    Copy to Friday
                  </button>
                )}
              </li>
            );
          })}
        </ul>
        <h4 className="mb-2 mt-4 text-xs font-semibold">Bank holidays and other special days</h4>
        <ul className="space-y-2">
          {f.special_days.map((d, i) => (
            <li key={i} className="flex flex-wrap items-center gap-2 text-sm">
              <input type="date" aria-label="Date" className={cn(inputClass, "py-1")} value={d.date} onChange={(e) => editDay(i, { date: e.target.value })} />
              <input aria-label="Name of the day" placeholder="Christmas Day" maxLength={60} className={cn(inputClass, "w-40 py-1")} value={d.label} onChange={(e) => editDay(i, { label: e.target.value })} />
              <Tick label="Closed" checked={d.closed} onChange={(closed) => editDay(i, closed ? { closed, open: undefined, close: undefined } : { closed, open: "10:00", close: "14:00" })} />
              {!d.closed && <>{time("Opens", d.open, (open) => editDay(i, { open }))} to {time("Closes", d.close, (close) => editDay(i, { close }))}</>}
              <button type="button" aria-label="Remove this day" className={cn(buttonDanger, "px-2")} onClick={() => setDays(f.special_days.filter((_, j) => j !== i))}><X className="h-3.5 w-3.5" /></button>
            </li>
          ))}
        </ul>
        <button type="button" className={cn(buttonSecondary, "mt-2")} onClick={() => setDays([...f.special_days, { date: "", label: "", closed: true }])}><Plus className="h-3.5 w-3.5" /> Add a day</button>
        {badTimes && <p className="mt-2 text-xs text-destructive">Every period needs an opening time before its closing time, and every special day a date.</p>}
        <SaveRow dirty={!same(f, stored)} busy={isPending} disabled={badTimes} label="Save hours" />
      </form>
    </Card>
  );
}

function Numbers({ business }: { business: string }) {
  const numbers = useNumbers(business);
  const [number, setNumber] = useState("");
  const touches = [receptionistKeys.business(business)];
  const add = useReceptionistAction(() => addNumber(business, { number, label: "" }), { done: "Number added", failed: "Could not add the number" }, touches);
  const remove = useReceptionistAction((id: string) => deleteNumber(business, id), { done: "Number removed", failed: "Could not remove the number" }, touches);
  return (
    <Card title="Numbers callers dial" hint="A number belongs to one business only.">
      <Loaded query={numbers}>
        <ul className="space-y-2">
          {numbers.data?.map((n) => (
            <li key={n.id} className="flex items-center justify-between gap-2 text-sm">
              <span className="tabular-nums">{n.number}</span>
              <button type="button" className={buttonDanger} disabled={remove.isPending} aria-label={`Remove ${n.number}`}
                onClick={() => window.confirm(`Remove ${n.number}? Calls to it will no longer be answered.`) && remove.mutate(n.id)}>Remove</button>
            </li>
          ))}
        </ul>
        {numbers.data?.length === 0 && <Empty>No numbers yet.</Empty>}
      </Loaded>
      <form className="mt-3 flex gap-2" onSubmit={(e) => { e.preventDefault(); add.mutate(undefined, { onSuccess: () => setNumber("") }); }}>
        <input aria-label="New number" className={cn(inputClass, "min-w-0 flex-1")} placeholder="01632 960000" value={number} onChange={(e) => setNumber(e.target.value)} />
        <button type="submit" className={buttonSecondary} disabled={!number.trim() || add.isPending}>Add number</button>
      </form>
    </Card>
  );
}

/** Who can be rung in JobShout: nobody while the internet phone is off. */
function useTransferPeople() {
  const on = usePhone((s) => s.line !== "off");
  return useQuery({ queryKey: ["phone", "people"], queryFn: listPeople, enabled: on }).data ?? [];
}

function TransferForm({ business, value, position, onDone }: { business: string; value?: Transfer; position: number; onDone: () => void }) {
  const [t, setT] = useState<TransferInput>({ label: value?.label ?? "", number: value?.number ?? "", always: value?.always ?? false, position: value?.position ?? position, user_id: value?.user_id });
  const people = useTransferPeople();
  const save = useReceptionistAction(() => saveTransfer(business, t, value?.id), { done: "Saved", failed: "Could not save this number" }, [receptionistKeys.business(business)]);
  return (
    <form aria-label={value ? `Edit ${value.label}` : "Add a transfer number"} className="space-y-3 rounded-lg border border-border bg-background p-3"
      onSubmit={(e) => { e.preventDefault(); save.mutate(undefined, { onSuccess: onDone }); }}>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label="Who is it?"><input required maxLength={60} placeholder="Office" className={cn(inputClass, "w-full")} value={t.label} onChange={(e) => setT({ ...t, label: e.target.value })} /></Field>
        {(people.length > 0 || t.user_id) && (
          <Field label="How are they reached?" hint={t.user_id ? "Rings in their JobShout while it is open. Only callers using a browser can be put through this way." : undefined}>
            <select className={cn(inputClass, "w-full")} value={t.user_id ?? ""}
              onChange={(e) => {
                const p = people.find((x) => x.id === e.target.value);
                setT({ ...t, user_id: p?.id, number: "", label: t.label || p?.name.slice(0, 60) || "" });
              }}>
              <option value="">A phone number</option>
              {people.map((p) => <option key={p.id} value={p.id}>{p.name}{p.me ? " (you)" : ""}, in JobShout</option>)}
            </select>
          </Field>
        )}
        {!t.user_id && <Field label="Their number"><input required className={cn(inputClass, "w-full")} value={t.number} onChange={(e) => setT({ ...t, number: e.target.value })} /></Field>}
      </div>
      <Tick label="Also outside working hours" checked={t.always} onChange={(always) => setT({ ...t, always })} />
      <div className="flex gap-2">
        <button type="submit" className={buttonPrimary} disabled={save.isPending}>Save</button>
        <button type="button" className={buttonSecondary} onClick={onDone}>Cancel</button>
      </div>
    </form>
  );
}

function Transfers({ business }: { business: string }) {
  const transfers = useTransfers(business);
  const [open, setOpen] = useState(""); // an id, or "new"
  const remove = useReceptionistAction((id: string) => deleteTransfer(business, id), { done: "Removed", failed: "Could not remove this number" }, [receptionistKeys.business(business)]);
  return (
    <Card title="Transfer numbers" hint="People callers can be put through to. The first one available is used when a caller presses 0.">
      <Loaded query={transfers}>
        <ul className="space-y-2">
          {transfers.data?.map((t) =>
            open === t.id ? (
              <li key={t.id}><TransferForm business={business} value={t} position={t.position} onDone={() => setOpen("")} /></li>
            ) : (
              <li key={t.id} className="flex flex-wrap items-center gap-2 text-sm">
                <span className="font-medium">{t.label}</span>
                <span className="tabular-nums text-muted-foreground">{t.user_id ? "in JobShout" : t.number}</span>
                <Badge tone="quiet">{t.always ? "Any time" : "Working hours"}</Badge>
                <span className="ml-auto flex gap-1">
                  <button type="button" className={buttonSecondary} onClick={() => setOpen(t.id)}>Edit</button>
                  <button type="button" className={buttonDanger} disabled={remove.isPending} onClick={() => window.confirm(`Remove ${t.label}?`) && remove.mutate(t.id)}>Remove</button>
                </span>
              </li>
            )
          )}
        </ul>
        {transfers.data?.length === 0 && open !== "new" && <Empty>Nobody yet. Callers who ask for a person are offered a message.</Empty>}
        {open === "new" ? (
          <div className="mt-3"><TransferForm business={business} position={transfers.data?.length ?? 0} onDone={() => setOpen("")} /></div>
        ) : (
          <button type="button" className={cn(buttonSecondary, "mt-3")} onClick={() => setOpen("new")}><Plus className="h-3.5 w-3.5" /> Add someone</button>
        )}
      </Loaded>
    </Card>
  );
}

/** A page for people without an account. Only there where the internet phone is on. */
function CustomerLink({ b }: { b: Business }) {
  const on = usePhone((s) => s.line !== "off");
  const link = useQuery({ queryKey: receptionistKeys.part(b.id, "link"), queryFn: () => getLink(b.id), enabled: on });
  const touches = [receptionistKeys.business(b.id)];
  const make = useReceptionistAction(() => createLink(b.id), { done: "Link ready", failed: "Could not make the link" }, touches);
  const remove = useReceptionistAction(() => deleteLink(b.id), { done: "Link turned off", failed: "Could not turn off the link" }, touches);
  if (!on) return null;
  const url = link.data ? `${window.location.origin}/call/${link.data}` : "";
  return (
    <Card title="Customer link" hint={`Anyone with this link can call your AI Receptionist from their browser, without an account. It can put them through to the people below who are reached in JobShout. The names they give are deleted from the phone's history after ${b.call_days} days, as set above.`}>
      <Loaded query={link}>
        {url ? (
          <div className="space-y-3">
            <input readOnly aria-label="Customer link" className={cn(inputClass, "w-full")} value={url} onFocus={(e) => e.target.select()} />
            {!b.enabled && <p className="text-xs text-muted-foreground">It will work once you press Start answering.</p>}
            <div className="flex flex-wrap gap-2">
              <button type="button" className={buttonPrimary}
                onClick={() => void navigator.clipboard.writeText(url).then(() => toast.success("Link copied"), () => toast.error("Could not copy. Select the link and copy it."))}>Copy link</button>
              <button type="button" className={buttonSecondary} disabled={make.isPending}
                onClick={() => window.confirm("Make a new link? The old one will stop working.") && make.mutate(undefined)}>New link</button>
              <button type="button" className={buttonDanger} disabled={remove.isPending}
                onClick={() => window.confirm("Turn off the link? Customers who have it can no longer call.") && remove.mutate(undefined)}>Turn off</button>
            </div>
          </div>
        ) : (
          <button type="button" className={buttonSecondary} disabled={make.isPending} onClick={() => make.mutate(undefined)}><Plus className="h-3.5 w-3.5" /> Make a link</button>
        )}
      </Loaded>
    </Card>
  );
}

export function Setup({ b }: { b: Business }) {
  const remove = useReceptionistAction(() => deleteBusiness(b.id), { done: "Business deleted", failed: "Could not delete the business" });
  return (
    <div className="space-y-4">
      <Checklist business={b.id} />
      <About b={b} />
      <Hours b={b} />
      <CustomerLink b={b} />
      <div className="grid items-start gap-4 lg:grid-cols-2">
        <Numbers business={b.id} />
        <Transfers business={b.id} />
      </div>
      <Card title="Delete this business" hint="Removes its settings, numbers, calls, transcripts and leads for good.">
        <button type="button" className={buttonDanger} disabled={remove.isPending}
          onClick={() => window.prompt(`Everything for ${b.name} will be deleted. Type its name to confirm.`)?.trim() === b.name && remove.mutate(undefined)}>
          Delete {b.name}
        </button>
      </Card>
    </div>
  );
}
