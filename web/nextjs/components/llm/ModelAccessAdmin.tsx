"use client";

import { useState } from "react";
import { Trash2 } from "lucide-react";
import {
  useDeleteAccessRule,
  useModelAccess,
  useSetOrgSubscription,
  useUpsertAccessRule,
} from "@/lib/hooks/useModelAccess";
import type { AccessRule, ModelKind } from "@/lib/types/model-access";

const INPUT = "h-8 rounded-md border border-input bg-background px-2 text-xs";

/**
 * Platform admins only: which built-in models need a subscription and which
 * plan, and an org's plan set by hand (testing, invoiced customers).
 */
export function ModelAccessAdmin() {
  const { data: state } = useModelAccess();
  if (!state?.is_platform_admin) return null;
  return (
    <section className="rounded-xl border border-border bg-card p-6">
      <h2 className="text-base font-semibold">Model access rules</h2>
      <p className="mt-1 text-xs text-muted-foreground">
        Platform admins only. A rule covers one model, a pattern (<code>*opus*</code>) or every model of a provider (
        <code>*</code>); the most specific rule wins and a model no rule covers is free. A model added in the server
        settings inherits its provider&apos;s <code>*</code> rule.
      </p>
      <table className="mt-4 w-full text-xs">
        <thead className="text-left text-muted-foreground">
          <tr>
            <th className="py-1.5 font-medium">Kind</th>
            <th className="font-medium">Provider</th>
            <th className="font-medium">Model</th>
            <th className="font-medium">Access</th>
            <th className="font-medium">Required plan</th>
            <th />
          </tr>
        </thead>
        <tbody>
          {state.rules.map((r) => (
            <RuleRow key={r.id} rule={r} plans={state.plans.map((p) => p.code)} />
          ))}
          <NewRuleRow plans={state.plans.map((p) => p.code)} />
        </tbody>
      </table>
      <SubscriptionForm plans={state.plans.map((p) => p.code)} />
    </section>
  );
}

function RuleRow({ rule, plans }: { rule: AccessRule; plans: string[] }) {
  const upsert = useUpsertAccessRule();
  const del = useDeleteAccessRule();
  const save = (patch: Partial<AccessRule>) => {
    const next = { ...rule, ...patch };
    upsert.mutate({
      kind: next.kind,
      provider: next.provider,
      model: next.model,
      access_type: next.access_type,
      required_plan: next.access_type === "free" ? "" : next.required_plan ?? "",
    });
  };
  return (
    <tr className="border-t border-border">
      <td className="py-1.5">{rule.kind}</td>
      <td>{rule.provider}</td>
      <td>
        <code>{rule.model}</code>
      </td>
      <td>
        <select
          className={INPUT}
          value={rule.access_type}
          aria-label="Access type"
          onChange={(e) => save({ access_type: e.target.value as AccessRule["access_type"] })}
        >
          <option value="free">Free</option>
          <option value="subscription">Subscription</option>
        </select>
      </td>
      <td>
        <select
          className={INPUT}
          value={rule.required_plan ?? ""}
          disabled={rule.access_type === "free"}
          aria-label="Required plan"
          onChange={(e) => save({ required_plan: e.target.value })}
        >
          <option value="">Any plan</option>
          {plans.map((p) => (
            <option key={p} value={p}>
              {p}
            </option>
          ))}
        </select>
      </td>
      <td className="text-right">
        <button
          type="button"
          aria-label={`Delete rule ${rule.provider} ${rule.model}`}
          onClick={() => del.mutate(rule.id)}
          className="rounded p-1 text-muted-foreground hover:bg-destructive/10 hover:text-destructive"
        >
          <Trash2 className="h-3.5 w-3.5" />
        </button>
      </td>
    </tr>
  );
}

function NewRuleRow({ plans }: { plans: string[] }) {
  const upsert = useUpsertAccessRule();
  const [kind, setKind] = useState<ModelKind>("text");
  const [provider, setProvider] = useState("");
  const [model, setModel] = useState("*");
  const [access, setAccess] = useState<AccessRule["access_type"]>("subscription");
  const [plan, setPlan] = useState("");
  return (
    <tr className="border-t border-border">
      <td className="py-1.5">
        <select className={INPUT} value={kind} aria-label="New rule kind" onChange={(e) => setKind(e.target.value as ModelKind)}>
          <option value="text">text</option>
          <option value="image">image</option>
        </select>
      </td>
      <td>
        <input className={INPUT} value={provider} placeholder="claude" aria-label="New rule provider" onChange={(e) => setProvider(e.target.value)} />
      </td>
      <td>
        <input className={INPUT} value={model} aria-label="New rule model" onChange={(e) => setModel(e.target.value)} />
      </td>
      <td>
        <select className={INPUT} value={access} aria-label="New rule access" onChange={(e) => setAccess(e.target.value as AccessRule["access_type"])}>
          <option value="free">Free</option>
          <option value="subscription">Subscription</option>
        </select>
      </td>
      <td>
        <select className={INPUT} value={plan} disabled={access === "free"} aria-label="New rule plan" onChange={(e) => setPlan(e.target.value)}>
          <option value="">Any plan</option>
          {plans.map((p) => (
            <option key={p} value={p}>
              {p}
            </option>
          ))}
        </select>
      </td>
      <td className="text-right">
        <button
          type="button"
          disabled={!provider.trim() || upsert.isPending}
          onClick={() =>
            upsert.mutate(
              { kind, provider: provider.trim(), model: model.trim() || "*", access_type: access, required_plan: access === "free" ? "" : plan },
              { onSuccess: () => setProvider("") }
            )
          }
          className="rounded-md bg-primary px-2.5 py-1 text-xs font-medium text-primary-foreground disabled:opacity-50"
        >
          Add
        </button>
      </td>
    </tr>
  );
}

function SubscriptionForm({ plans }: { plans: string[] }) {
  const set = useSetOrgSubscription();
  const [orgId, setOrgId] = useState("");
  const [plan, setPlan] = useState(plans[0] ?? "");
  const [status, setStatus] = useState("active");
  const [end, setEnd] = useState("");
  return (
    <form
      className="mt-6 border-t border-border pt-4"
      onSubmit={(e) => {
        e.preventDefault();
        set.mutate({
          orgId: orgId.trim(),
          plan_code: plan,
          status,
          current_period_end: end ? new Date(end).toISOString() : null,
        });
      }}
    >
      <h3 className="text-sm font-semibold">Set an organization&apos;s plan</h3>
      <p className="mt-1 text-xs text-muted-foreground">
        For testing and invoiced customers. Paying customers&apos; plans come from Stripe.
      </p>
      <div className="mt-3 flex flex-wrap items-center gap-2">
        <input className={`${INPUT} w-80`} value={orgId} placeholder="Organization ID" aria-label="Organization ID" onChange={(e) => setOrgId(e.target.value)} />
        <select className={INPUT} value={plan} aria-label="Plan" onChange={(e) => setPlan(e.target.value)}>
          {plans.map((p) => (
            <option key={p} value={p}>
              {p}
            </option>
          ))}
        </select>
        <select className={INPUT} value={status} aria-label="Status" onChange={(e) => setStatus(e.target.value)}>
          {["active", "trialing", "past_due", "canceled", "none"].map((s) => (
            <option key={s} value={s}>
              {s}
            </option>
          ))}
        </select>
        <input className={INPUT} type="date" value={end} aria-label="Period end" onChange={(e) => setEnd(e.target.value)} />
        <button
          type="submit"
          disabled={!/^[0-9a-f-]{36}$/i.test(orgId.trim()) || set.isPending}
          className="rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground disabled:opacity-50"
        >
          Set plan
        </button>
      </div>
    </form>
  );
}
