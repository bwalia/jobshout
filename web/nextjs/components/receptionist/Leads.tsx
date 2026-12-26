"use client";

import { useState } from "react";
import { deleteLead, LEADS_MAX, updateLead } from "@/lib/api/receptionist";
import { useLead, useLeads, useReceptionistAction } from "@/lib/hooks/useReceptionist";
import { cn } from "@/lib/utils/cn";
import type { Business, Lead } from "@/lib/types/receptionist";
import { CallRow } from "./Calls";
import { Badge, buttonDanger, buttonPrimary, buttonSecondary, Empty, Field, inputClass, Loaded, when } from "./ui";

const CRM = { pending: ["CRM: waiting", "quiet"], done: ["In your CRM", "good"], failed: ["CRM: not sent", "bad"] } as const;

function LeadCalls({ b, id }: { b: Business; id: string }) {
  const q = useLead(b.id, id);
  return (
    <div className="mt-3">
      <Loaded query={q}>
        <ul aria-label="This person's calls" className="space-y-2">{q.data?.calls.map((c) => <CallRow key={c.id} b={b} call={c} />)}</ul>
      </Loaded>
    </div>
  );
}

function LeadCard({ b, lead }: { b: Business; lead: Lead }) {
  const [editing, setEditing] = useState(false);
  const [showCalls, setShowCalls] = useState(false);
  const [name, setName] = useState(lead.name);
  const [email, setEmail] = useState(lead.email);
  const save = useReceptionistAction((p: Parameters<typeof updateLead>[2]) => updateLead(b.id, lead.id, p), { done: "Lead saved", failed: "Could not save the lead" });
  const remove = useReceptionistAction(() => deleteLead(b.id, lead.id), { done: "Lead deleted", failed: "Could not delete the lead" });
  const who = lead.name || lead.phone || "this caller";
  const crm = lead.crm === "none" ? null : CRM[lead.crm];
  return (
    <li className="rounded-xl border border-border bg-card p-4 shadow-card">
      {editing ? (
        <form aria-label={`Edit ${who}`} className="flex flex-wrap items-end gap-3"
          onSubmit={(e) => { e.preventDefault(); save.mutate({ name, email }, { onSuccess: () => setEditing(false) }); }}>
          <Field label="Name"><input className={inputClass} value={name} onChange={(e) => setName(e.target.value)} /></Field>
          <Field label="Email"><input type="email" className={inputClass} value={email} onChange={(e) => setEmail(e.target.value)} /></Field>
          <button type="submit" className={buttonPrimary} disabled={save.isPending}>Save</button>
          <button type="button" className={buttonSecondary} onClick={() => setEditing(false)}>Cancel</button>
        </form>
      ) : (
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="text-sm font-semibold">{lead.name || "No name given"}</h3>
          <Badge tone={lead.status === "new" ? "warn" : "good"}>{lead.status === "new" ? "To follow up" : "Done"}</Badge>
          {crm && <Badge tone={crm[1]}>{crm[0]}</Badge>}
          <span className="w-full text-sm text-muted-foreground">
            {lead.phone ? <a className="text-primary hover:underline" href={`tel:${lead.phone}`}>{lead.phone}</a> : "No number"}
            {lead.email ? <> · <a className="text-primary hover:underline" href={`mailto:${lead.email}`}>{lead.email}</a></> : null}
            {" · "}{lead.calls} call{lead.calls === 1 ? "" : "s"}, last {when(lead.last_at, b.timezone)}
          </span>
          {lead.crm === "failed" && lead.crm_error ? <span className="w-full text-xs text-destructive">{lead.crm_error}</span> : null}
        </div>
      )}
      <div className="mt-3 flex flex-wrap gap-2">
        <button type="button" className={lead.status === "new" ? buttonPrimary : buttonSecondary} disabled={save.isPending}
          onClick={() => save.mutate({ status: lead.status === "new" ? "done" : "new" })}>
          {lead.status === "new" ? "Mark as done" : "Reopen"}
        </button>
        <button type="button" className={buttonSecondary} aria-expanded={showCalls} onClick={() => setShowCalls(!showCalls)}>{showCalls ? "Hide calls" : "Show calls"}</button>
        {!editing && <button type="button" className={buttonSecondary} onClick={() => { setName(lead.name); setEmail(lead.email); setEditing(true); }}>Edit</button>}
        <button type="button" className={cn(buttonDanger, "ml-auto")} disabled={remove.isPending}
          onClick={() => window.confirm(`Delete ${who} and all their calls here? Copies already sent to a CRM, Slack or Teams stay there.`) && remove.mutate(undefined)}>
          Delete
        </button>
      </div>
      {showCalls && <LeadCalls b={b} id={lead.id} />}
    </li>
  );
}

export function Leads({ b }: { b: Business }) {
  const [status, setStatus] = useState("new");
  const q = useLeads(b.id, status);
  return (
    <div className="space-y-3">
      <Field label="Show">
        <select className={inputClass} value={status} onChange={(e) => setStatus(e.target.value)}>
          <option value="new">To follow up</option>
          <option value="done">Done</option>
          <option value="">All leads</option>
        </select>
      </Field>
      <Loaded query={q}>
        {q.data?.length ? (
          <ul aria-label="Leads" className="space-y-3">{q.data.map((l) => <LeadCard key={l.id} b={b} lead={l} />)}</ul>
        ) : (
          <Empty>{status === "new" ? "Nobody to follow up." : "No leads here."} A caller becomes a lead when they leave a message.</Empty>
        )}
        {q.data?.length === LEADS_MAX && <p className="text-xs text-muted-foreground">Showing the latest {LEADS_MAX}.</p>}
      </Loaded>
      {!b.crm_website && <p className="text-xs text-muted-foreground">CRM sync is not connected yet, so leads are kept only here.</p>}
    </div>
  );
}
