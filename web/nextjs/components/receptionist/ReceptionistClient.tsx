"use client";

import { useState } from "react";
import axios from "axios";
import { Phone, PhoneOff, Plus } from "lucide-react";
import { createBusiness, updateBusiness } from "@/lib/api/receptionist";
import { useBusinesses, useReceptionistAction, useReceptionistUsage, useSetup } from "@/lib/hooks/useReceptionist";
import { cn } from "@/lib/utils/cn";
import type { Business } from "@/lib/types/receptionist";
import { Calls } from "./Calls";
import { Knowledge } from "./Knowledge";
import { Leads } from "./Leads";
import { Notifications } from "./Notifications";
import { Setup } from "./Setup";
import { Talk } from "./Talk";
import { Badge, buttonPrimary, buttonSecondary, Field, inputClass, Loaded } from "./ui";

type Tab = "calls" | "leads" | "knowledge" | "setup" | "notifications";
const TABS: { id: Tab; label: string }[] = [
  { id: "calls", label: "Calls" },
  { id: "leads", label: "Leads" },
  { id: "knowledge", label: "Services, FAQs and quotes" },
  { id: "setup", label: "Setup" },
  { id: "notifications", label: "Notifications" },
];

/** One business. Mounted afresh for each, so nothing typed for one reaches another. */
function BusinessView({ b }: { b: Business }) {
  const [tab, setTab] = useState<Tab>("calls");
  const usage = useReceptionistUsage().data?.find((u) => u.business_id === b.id);
  const drafts = useSetup(b.id).data?.drafts ?? 0;
  const answer = useReceptionistAction((enabled: boolean) => updateBusiness(b.id, { enabled }), { done: "Saved", failed: "Could not change this" });
  const flip = () => {
    const ask = b.enabled ? `Stop answering calls for ${b.name}?` : `Start answering calls for ${b.name}? Callers will be told what is on the Approved list.`;
    if (window.confirm(ask)) answer.mutate(!b.enabled);
  };
  // Forms stay mounted while hidden: changing tab does not lose unsaved work.
  const kept = (id: Tab) => (tab === id ? "" : "hidden");
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3 rounded-xl border border-border bg-card p-4 text-sm shadow-card">
        {b.enabled ? <Badge tone="good"><Phone className="h-3 w-3" /> Answering calls</Badge> : <Badge tone="quiet"><PhoneOff className="h-3 w-3" /> Not answering calls</Badge>}
        <span className="text-muted-foreground">
          This month: {usage?.calls ?? 0} call{usage?.calls === 1 ? "" : "s"}, {usage?.minutes ?? 0} minutes
        </span>
        <button type="button" className={cn(b.enabled ? buttonSecondary : buttonPrimary, "ml-auto")} disabled={answer.isPending} onClick={flip}>
          {b.enabled ? "Stop answering" : "Start answering"}
        </button>
      </div>
      <Talk b={b} />
      <div role="tablist" aria-label="Receptionist" className="flex gap-1 overflow-x-auto border-b border-border pb-2 text-sm">
        {TABS.map((t) => (
          <button key={t.id} type="button" role="tab" id={`rcp-tab-${t.id}`} aria-controls="rcp-panel" aria-selected={tab === t.id} onClick={() => setTab(t.id)}
            className={cn("whitespace-nowrap rounded-md px-3 py-1.5 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
              tab === t.id ? "bg-muted font-medium text-foreground" : "text-muted-foreground hover:text-foreground")}>
            {t.label}
            {t.id === "knowledge" && drafts > 0 ? <span className="ml-1.5"><Badge tone="warn">{drafts} draft{drafts === 1 ? "" : "s"}</Badge></span> : null}
          </button>
        ))}
      </div>
      <div role="tabpanel" id="rcp-panel" aria-labelledby={`rcp-tab-${tab}`}>
        {tab === "calls" && <Calls b={b} />}
        {tab === "leads" && <Leads b={b} />}
        <div className={kept("knowledge")}><Knowledge business={b.id} /></div>
        <div className={kept("setup")}><Setup b={b} /></div>
        <div className={kept("notifications")}><Notifications b={b} /></div>
      </div>
    </div>
  );
}

function AddBusiness({ onAdded, onCancel }: { onAdded: (id: string) => void; onCancel?: () => void }) {
  const [name, setName] = useState("");
  const add = useReceptionistAction(createBusiness, { done: "Business added", failed: "Could not add the business" });
  return (
    <form className="flex flex-wrap items-end gap-2" onSubmit={(e) => { e.preventDefault(); add.mutate(name, { onSuccess: (b) => onAdded(b.id) }); }}>
      <Field label="Business name"><input required maxLength={120} className={inputClass} value={name} onChange={(e) => setName(e.target.value)} /></Field>
      <button type="submit" className={cn(buttonPrimary, "py-2")} disabled={!name.trim() || add.isPending}>Add business</button>
      {onCancel && <button type="button" className={cn(buttonSecondary, "py-2")} onClick={onCancel}>Cancel</button>}
    </form>
  );
}

/**
 * The AI Receptionist's Workspace tab. The server decides who may see it: it is
 * switched on workspace by workspace, and viewers are refused.
 */
export function ReceptionistClient() {
  const q = useBusinesses();
  const [chosen, setChosen] = useState("");
  const [adding, setAdding] = useState(false);
  const status = axios.isAxiosError(q.error) ? q.error.response?.status : undefined;
  if (status === 404 || status === 403)
    return (
      <p className="rounded-md border border-border bg-card p-4 text-sm text-muted-foreground">
        {status === 404
          ? "The AI Receptionist is not switched on for this workspace."
          : "Calls and leads are personal data. Ask a workspace admin for permission to manage agents."}
      </p>
    );
  const list = q.data ?? [];
  const b = list.find((x) => x.id === chosen) ?? list[0];
  const added = (id: string) => { setChosen(id); setAdding(false); };
  return (
    <div className="space-y-4">
      <Loaded query={q}>
        {!b || adding ? (
          <AddBusiness onAdded={added} onCancel={b ? () => setAdding(false) : undefined} />
        ) : (
          <div className="flex flex-wrap items-end gap-2">
            <Field label="Business">
              <select className={cn(inputClass, "max-w-xs")} value={b.id} onChange={(e) => setChosen(e.target.value)}>
                {list.map((x) => <option key={x.id} value={x.id}>{x.name}</option>)}
              </select>
            </Field>
            <button type="button" className={cn(buttonSecondary, "py-2")} onClick={() => setAdding(true)}><Plus className="h-3.5 w-3.5" /> Add business</button>
          </div>
        )}
        {b && <BusinessView key={b.id} b={b} />}
      </Loaded>
    </div>
  );
}
