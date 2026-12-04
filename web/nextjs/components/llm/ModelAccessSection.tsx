"use client";

import { useMemo, useState } from "react";
import { Check, CreditCard, KeyRound, Lock, ShieldCheck, Sparkles } from "lucide-react";
import { toast } from "sonner";
import { apiErrorMessage } from "@/lib/api/client";
import { openBillingPortal, startCheckout } from "@/lib/api/model-access";
import { cn } from "@/lib/utils/cn";
import { UsageMeters } from "@/components/ai/UsageMeter";
import { useAvailableModels } from "@/lib/hooks/useLLMProviders";
import { useImageModels } from "@/lib/hooks/useImages";
import {
  lockKey,
  useDeleteProviderKey,
  useModelAccess,
  useModelLocks,
  useSaveProviderKey,
  useSetAccessMode,
  useTestProviderKey,
} from "@/lib/hooks/useModelAccess";
import type {
  AccessDecision,
  CheckItem,
  ModelAccessState,
  Plan,
  ProviderAccess,
} from "@/lib/types/model-access";

/** Provider accounts, as customers know them. */
export const ACCOUNT_LABELS: Record<string, string> = {
  claude: "Anthropic (Claude)",
  openai: "OpenAI",
  gemini: "Google (Gemini)",
  grok: "xAI (Grok)",
  flux: "Black Forest Labs (FLUX)",
};

/** Image providers whose models run on an account's key. */
const IMAGE_PROVIDERS: Record<string, string[]> = {
  claude: ["claude", "claude-art"],
  openai: ["openai"],
  gemini: ["gemini"],
  grok: [],
  flux: ["flux"],
};

/**
 * What an image entry draws. Claude has two image providers listing the same
 * Claude models: without this they read as duplicates.
 */
const IMAGE_KIND_LABEL: Record<string, string> = {
  claude: "vector drawing",
  "claude-art": "AI image",
};

const KEY_PLACEHOLDER: Record<string, string> = {
  claude: "sk-ant-…",
  openai: "sk-…",
  gemini: "AIza…",
  grok: "xai-…",
  flux: "BFL API key",
};

export function planName(plans: Plan[], code?: string): string {
  if (!code) return "a JobShout subscription";
  return plans.find((p) => p.code === code)?.name ?? code;
}

/** One short line saying where a model's access comes from, or why it is locked. */
export function decisionLabel(d: AccessDecision | undefined, plans: Plan[]): string {
  if (!d) return "";
  if (d.allowed) {
    if (d.key_source === "customer") return "Your key";
    if (d.access_type === "free") return "Free";
    if (d.bypassed) return "Included (internal access)";
    return "Included in your plan";
  }
  switch (d.reason) {
    case "PLAN_UPGRADE_REQUIRED":
    case "SUBSCRIPTION_REQUIRED":
      return `Included in ${planName(plans, d.required_plan)}`;
    case "OWN_KEY_MISSING":
      return "Add your API key";
    case "OWN_KEY_INVALID":
      return "Your key was rejected";
  }
  return "Locked";
}

export function ModelAccessSection() {
  const { data: state, isLoading } = useModelAccess();
  if (isLoading || !state) return null;
  return (
    <section id="subscription" className="scroll-mt-20 rounded-xl border border-border bg-card p-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="text-base font-semibold">Access to built-in models</h2>
          <p className="mt-1 max-w-2xl text-xs text-muted-foreground">
            Frontier models and hosted image models are included in a JobShout subscription. For each provider you can
            instead use your own account: add its API key and the models run on your key, with no charge from us.
          </p>
        </div>
        <EnforcementBadge mode={state.enforcement} />
      </div>
      <SubscriptionPanel state={state} />
      <UsageMeters />
      <div className="mt-5 grid grid-cols-1 gap-4 lg:grid-cols-2">
        {state.providers.map((p) => (
          <ProviderAccessCard key={p.provider} access={p} state={state} />
        ))}
      </div>
    </section>
  );
}

function EnforcementBadge({ mode }: { mode: ModelAccessState["enforcement"] }) {
  if (mode === "on") return null;
  return (
    <span
      className="rounded-full bg-amber-100 px-2.5 py-1 text-2xs font-medium text-amber-800 dark:bg-amber-900/30 dark:text-amber-300"
      title={
        mode === "log"
          ? "Subscription locks are shown and recorded, but those models still run for now. A provider on your own API key only ever uses your key."
          : "The subscription check is off on this server. A provider on your own API key only ever uses your key."
      }
    >
      {mode === "log" ? "Preview · subscription locks not enforced yet" : "Subscription check off"}
    </span>
  );
}

function SubscriptionPanel({ state }: { state: ModelAccessState }) {
  const [busy, setBusy] = useState<string | null>(null);
  const sub = state.subscription;
  const current = sub?.active ? state.plans.find((p) => p.code === sub.plan_code) : undefined;
  const upgrades = state.plans.filter((p) => !current || p.rank > current.rank);

  const go = async (what: string, fn: () => Promise<string>) => {
    setBusy(what);
    try {
      window.location.href = await fn();
    } catch (e) {
      toast.error(apiErrorMessage(e, "Could not open billing"));
      setBusy(null);
    }
  };

  let status: string;
  if (state.internal_org)
    status = "Internal organization: every built-in model is included on providers set to the JobShout subscription.";
  else if (current) {
    const end = sub?.current_period_end ? new Date(sub.current_period_end).toLocaleDateString() : null;
    const verb = sub?.status === "canceled" ? "ends" : "renews";
    status = `${current.name}${sub?.status && sub.status !== "active" ? ` (${sub.status.replace("_", " ")})` : ""}${end ? ` · ${verb} ${end}` : ""}`;
  } else status = "No JobShout subscription. Providers on your own API key still work.";

  return (
    <div className="mt-4 flex flex-wrap items-center justify-between gap-3 rounded-lg border border-border bg-background p-4">
      <div className="flex min-w-0 items-center gap-3">
        <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
          {current || state.internal_org ? <ShieldCheck className="h-4 w-4" /> : <Sparkles className="h-4 w-4" />}
        </div>
        <div className="min-w-0">
          <p className="text-sm font-medium">JobShout subscription</p>
          <p className="text-xs text-muted-foreground">{status}</p>
        </div>
      </div>
      <div className="flex flex-wrap gap-2">
        {!state.internal_org &&
          upgrades.map((p) => (
            <button
              key={p.code}
              type="button"
              disabled={!state.billing.checkout_enabled || busy !== null}
              title={state.billing.checkout_enabled ? p.description : "Payments are not set up on this server yet."}
              onClick={() => go(p.code, () => startCheckout(p.code))}
              className="inline-flex items-center gap-1.5 rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground hover:bg-primary/90 disabled:cursor-not-allowed disabled:opacity-50"
            >
              <CreditCard className="h-3.5 w-3.5" />
              {busy === p.code ? "Opening…" : current ? `Upgrade to ${p.name}` : `Subscribe to ${p.name}`}
            </button>
          ))}
        {state.billing.portal_enabled && (
          <button
            type="button"
            disabled={busy !== null}
            onClick={() => go("portal", openBillingPortal)}
            className="rounded-md border border-border px-3 py-1.5 text-xs font-medium hover:bg-muted disabled:opacity-50"
          >
            {busy === "portal" ? "Opening…" : "Manage billing"}
          </button>
        )}
      </div>
    </div>
  );
}

function ProviderAccessCard({ access, state }: { access: ProviderAccess; state: ModelAccessState }) {
  const setMode = useSetAccessMode();
  const ownKey = access.access_mode === "own_key";
  const name = ACCOUNT_LABELS[access.provider] ?? access.provider;
  const { data: text } = useAvailableModels();
  const { data: images } = useImageModels();

  const items = useMemo<CheckItem[]>(() => {
    const out: CheckItem[] = [];
    for (const g of text?.providers ?? []) {
      if (g.provider !== access.provider) continue;
      for (const m of g.models) out.push({ kind: "text", provider: g.provider, model: m.name });
    }
    const imageProviders = IMAGE_PROVIDERS[access.provider] ?? [];
    for (const m of images?.models ?? []) {
      if (imageProviders.includes(m.provider)) out.push({ kind: "image", provider: m.provider, model: m.name });
    }
    return out;
  }, [text, images, access.provider]);
  const { locks } = useModelLocks(items);

  let source: { text: string; tone: "ok" | "warn" };
  if (ownKey) {
    if (!access.has_key) source = { text: "No key saved: this provider's models are locked.", tone: "warn" };
    else if (access.key_status === "invalid") source = { text: "Your key was rejected: models are locked until you fix it.", tone: "warn" };
    else source = { text: `Using your ${name} key ••••${access.key_last4 ?? ""}`, tone: "ok" };
  } else if (state.internal_org) {
    source = { text: "Included (internal access) on JobShout's keys", tone: "ok" };
  } else if (state.subscription?.active) {
    source = { text: "Using the JobShout subscription", tone: "ok" };
  } else {
    source = { text: "Needs a JobShout subscription, or your own key", tone: "warn" };
  }

  return (
    <div className="rounded-lg border border-border bg-background p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-sm font-semibold">{name}</p>
        <div role="radiogroup" aria-label={`${name} access`} className="inline-flex rounded-md border border-border p-0.5 text-xs">
          {(
            [
              ["platform_subscription", "JobShout subscription"],
              ["own_key", "My own API key"],
            ] as const
          ).map(([mode, label]) => (
            <button
              key={mode}
              type="button"
              role="radio"
              aria-checked={access.access_mode === mode}
              disabled={setMode.isPending}
              onClick={() => access.access_mode !== mode && setMode.mutate({ provider: access.provider, mode })}
              className={cn(
                "rounded px-2.5 py-1 font-medium transition-colors",
                access.access_mode === mode ? "bg-primary text-primary-foreground" : "text-muted-foreground hover:text-foreground"
              )}
            >
              {label}
            </button>
          ))}
        </div>
      </div>
      <p className={cn("mt-2 text-xs", source.tone === "warn" ? "text-amber-700 dark:text-amber-400" : "text-muted-foreground")}>
        {source.text}
      </p>

      <KeyManager access={access} />

      {items.length > 0 && (
        <ul className="mt-3 flex flex-wrap gap-1.5" aria-label={`${name} models`}>
          {items.map((it) => {
            const d = locks.get(lockKey(it));
            const locked = d ? !d.allowed : false;
            return (
              <li
                key={lockKey(it)}
                title={d?.message || decisionLabel(d, state.plans)}
                className={cn(
                  "inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-2xs",
                  locked ? "border-amber-300 bg-amber-50 text-amber-900 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-200" : "border-border text-muted-foreground"
                )}
              >
                {locked ? <Lock className="h-3 w-3" aria-label="Locked" /> : <Check className="h-3 w-3" aria-hidden />}
                <span>{it.model}</span>
                {it.kind === "image" && <span className="opacity-70">{IMAGE_KIND_LABEL[it.provider] ?? "image"}</span>}
                {d && <span className="font-medium">· {decisionLabel(d, state.plans)}</span>}
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}

function KeyManager({ access }: { access: ProviderAccess }) {
  const [key, setKey] = useState("");
  const [editing, setEditing] = useState(false);
  const save = useSaveProviderKey();
  const del = useDeleteProviderKey();
  const test = useTestProviderKey();
  const showInput = editing || !access.has_key;

  const statusTone =
    access.key_status === "valid"
      ? "bg-green-100 text-green-800 dark:bg-green-900/30 dark:text-green-300"
      : access.key_status === "invalid"
        ? "bg-red-100 text-red-800 dark:bg-red-900/30 dark:text-red-300"
        : "bg-muted text-muted-foreground";

  return (
    <div className="mt-3 rounded-md border border-dashed border-border p-3">
      <p className="flex items-center gap-1.5 text-xs font-medium">
        <KeyRound className="h-3.5 w-3.5" /> Your API key
      </p>
      {access.has_key && !editing && (
        <div className="mt-2 flex flex-wrap items-center gap-2 text-xs">
          <code className="rounded bg-muted px-1.5 py-0.5">••••{access.key_last4}</code>
          <span className={cn("rounded-full px-2 py-0.5 text-2xs font-medium", statusTone)}>
            {access.key_status === "valid" ? "Valid" : access.key_status === "invalid" ? "Invalid" : "Not checked"}
          </span>
          <button
            type="button"
            onClick={() => test.mutate(access.provider)}
            disabled={test.isPending}
            className="rounded border border-border px-2 py-0.5 hover:bg-muted disabled:opacity-50"
          >
            {test.isPending ? "Testing…" : "Test connection"}
          </button>
          <button type="button" onClick={() => setEditing(true)} className="rounded border border-border px-2 py-0.5 hover:bg-muted">
            Replace
          </button>
          <button
            type="button"
            onClick={() => del.mutate(access.provider)}
            disabled={del.isPending}
            className="rounded border border-border px-2 py-0.5 text-destructive hover:bg-destructive/10 disabled:opacity-50"
          >
            Remove
          </button>
        </div>
      )}
      {access.last_error && !editing && <p className="mt-1.5 break-words text-2xs text-destructive">{access.last_error}</p>}
      {showInput && (
        <form
          className="mt-2 flex gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            if (!key.trim()) return;
            save.mutate(
              { provider: access.provider, key: key.trim() },
              {
                onSuccess: () => {
                  setKey("");
                  setEditing(false);
                },
              }
            );
          }}
        >
          <input
            type="password"
            autoComplete="off"
            value={key}
            onChange={(e) => setKey(e.target.value)}
            placeholder={KEY_PLACEHOLDER[access.provider] ?? "API key"}
            aria-label={`${ACCOUNT_LABELS[access.provider] ?? access.provider} API key`}
            className="h-8 min-w-0 flex-1 rounded-md border border-input bg-background px-2 text-xs"
          />
          <button
            type="submit"
            disabled={!key.trim() || save.isPending}
            className="rounded-md bg-primary px-3 text-xs font-medium text-primary-foreground disabled:opacity-50"
          >
            {save.isPending ? "Saving…" : "Save"}
          </button>
          {editing && (
            <button type="button" onClick={() => setEditing(false)} className="rounded-md border border-border px-2 text-xs">
              Cancel
            </button>
          )}
        </form>
      )}
      <p className="mt-1.5 text-2xs text-muted-foreground">
        Stored encrypted. Only the last four characters are ever shown. Switching access never deletes it.
      </p>
    </div>
  );
}
