"use client";

import { useMemo } from "react";
import Link from "next/link";
import { useAvailableModels } from "@/lib/hooks/useLLMProviders";
import { lockKey, useModelAccess, useModelLocks } from "@/lib/hooks/useModelAccess";
import { ACCESS_ACTION } from "@/lib/api/model-access";
import { planName } from "@/components/llm/ModelAccessSection";
import type { AvailableModel } from "@/lib/types/llm-provider";
import type { CheckItem } from "@/lib/types/model-access";

function isOwnKeyReason(reason?: string): boolean {
  return reason === "OWN_KEY_MISSING" || reason === "OWN_KEY_INVALID";
}

/** The two fields an agent stores. Mirrors the API shape exactly. */
export interface ModelSelection {
  provider: string;
  model: string;
}

interface ModelPickerProps {
  value: ModelSelection;
  onChange: (value: ModelSelection) => void;
  id?: string;
  disabled?: boolean;
  /** Offer "Auto" when the server has auto-selection enabled. */
  includeAuto?: boolean;
  className?: string;
  /**
   * Restrict the list to one provider. Used where the consumer can only reach
   * a single provider, so a choice it could never honour is never offered.
   */
  providerFilter?: string;
  /**
   * Model name to mark as recommended. Only labels a model that is actually
   * installed — a badge on something you cannot select would be noise.
   */
  recommended?: string;
  /** What an unset choice resolves to, shown on the default option. */
  inheritedModel?: string;
  /** Label for the empty choice; defaults to "Platform default". */
  defaultLabel?: string;
  /** The provider `recommended` belongs to; only that provider's model is badged. */
  recommendedProvider?: string;
}

/** How a provider key is titled in the dropdown. */
const PROVIDER_LABELS: Record<string, string> = {
  ollama: "Ollama (local)",
  openai: "OpenAI",
  claude: "Claude",
  gemini: "Gemini",
};

/** The short provider name each option leads with: "Gemini · gemini-2.5-pro". */
const PROVIDER_SHORT: Record<string, string> = {
  bedrock: "Claude on Bedrock",
  ollama: "Ollama",
  openai: "OpenAI",
  claude: "Claude",
  gemini: "Gemini",
};

export function providerName(provider: string): string {
  return PROVIDER_SHORT[provider] ?? (provider ? provider[0].toUpperCase() + provider.slice(1) : "");
}

/** Compact context-window label: 262144 -> "256k". */
function formatContext(tokens: number): string {
  if (!tokens) return "";
  if (tokens >= 1024) return `${Math.round(tokens / 1024)}k ctx`;
  return `${tokens} ctx`;
}

function describe(m: AvailableModel): string {
  const parts = [m.name];
  if (m.parameter_size) parts.push(m.parameter_size);
  const ctx = formatContext(m.context_tokens);
  if (ctx) parts.push(ctx);
  if (m.supports_tools) parts.push("tools");
  if (m.supports_vision) parts.push("vision");
  return parts.join(" · ");
}

/** One entry in the flattened option list. */
interface Option {
  label: string;
  selection: ModelSelection;
  group: string;
  /** Listed so people can see it exists, but it cannot be chosen. */
  disabled?: boolean;
  /** Why the model is locked for this org, when it is. */
  lockReason?: keyof typeof ACCESS_ACTION;
}

const SELECT_CLASS =
  "mt-1.5 flex h-9 w-full rounded-md border border-input bg-background px-3 text-sm " +
  "ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring " +
  "disabled:cursor-not-allowed disabled:opacity-50";

/**
 * Grouped model dropdown, populated from what each provider can actually run.
 *
 * The `<option value>` is the index into a flattened option list rather than an
 * encoded "provider:model" string. The value never leaves this component, so
 * inventing a string format — and then having to split it carefully, because
 * Ollama model names contain colons — would be pure downside.
 */
export function ModelPicker({
  value,
  onChange,
  id,
  disabled,
  includeAuto = true,
  className,
  providerFilter,
  recommended,
  inheritedModel,
  defaultLabel = "Platform default",
  recommendedProvider,
}: ModelPickerProps) {
  const { data, isLoading, isError } = useAvailableModels();
  const { data: access } = useModelAccess();
  const lockItems = useMemo<CheckItem[]>(
    () =>
      (data?.providers ?? []).flatMap((p) =>
        p.models.map((m) => ({ kind: "text" as const, provider: p.provider, model: m.name }))
      ),
    [data]
  );
  const { locks } = useModelLocks(lockItems);
  // A model locked by the subscription check stays selectable while that check
  // is only previewed, so nothing a team uses today stops working. A model on a
  // provider set to the org's own key, with no usable key, is never selectable:
  // that lock is enforced everywhere.
  const enforced = access?.enforcement === "on";

  const options = useMemo<Option[]>(() => {
    const out: Option[] = [
      {
        label: inheritedModel ? `${defaultLabel} (${inheritedModel})` : defaultLabel,
        selection: { provider: "", model: "" },
        group: "Default",
      },
    ];

    if (includeAuto && data?.auto.available) {
      out.push({
        label: data.auto.label,
        selection: { provider: "auto", model: "" },
        group: "Automatic",
      });
    }

    for (const p of data?.providers ?? []) {
      if (providerFilter && p.provider !== providerFilter) continue;
      const group = PROVIDER_LABELS[p.provider] ?? p.provider;
      for (const m of p.models) {
        const lock = locks.get(lockKey({ kind: "text", provider: p.provider, model: m.name }));
        const lockLabel =
          lock && !lock.allowed
            ? lock.reason === "OWN_KEY_MISSING" || lock.reason === "OWN_KEY_INVALID"
              ? "Locked · needs your key · "
              : `Locked · ${planName(access?.plans ?? [], lock.required_plan)} · `
            : "";
        out.push({
          // The marker leads rather than trails: a closed <select> truncates on
          // the right, and these labels are long enough that a suffix is the
          // first thing to disappear — leaving a dangling dash and no badge.
          label:
            lockLabel +
            (m.name === recommended && (!recommendedProvider || p.provider === recommendedProvider)
              ? `Recommended · ${providerName(p.provider)} · ${describe(m)}`
              : `${providerName(p.provider)} · ${describe(m)}`),
          selection: { provider: p.provider, model: m.name },
          group,
          disabled: lock !== undefined && !lock.allowed && (enforced || isOwnKeyReason(lock.reason)),
          lockReason: lock && !lock.allowed ? lock.reason : undefined,
        });
      }
    }

    // A recommended model the provider does not have is still listed, so the
    // advice is visible, but it cannot be picked until someone installs it.
    // Only for the provider the recommendation is for: on another provider it
    // is not "missing", just not that provider's model.
    const recProvider = recommendedProvider ?? providerFilter ?? "";
    const listsRecProvider = !providerFilter || !recommendedProvider || providerFilter === recommendedProvider;
    if (recommended && data && listsRecProvider && !out.some((o) => o.selection.model === recommended)) {
      const provider = recProvider;
      out.push({
        label: `Recommended · ${provider ? `${providerName(provider)} · ` : ""}${recommended} — not installed`,
        selection: { provider, model: recommended },
        group: "Not installed",
        disabled: true,
      });
    }

    return out;
  }, [data, includeAuto, providerFilter, recommended, inheritedModel, defaultLabel, recommendedProvider, locks, access, enforced]);

  const missingRecommended = options.find((o) => o.disabled && !o.lockReason)?.selection;
  // Providers that contribute nothing to this list, so an empty section is
  // explained rather than silently missing.
  const silentProviders = (data?.providers ?? []).filter(
    (p) => (!providerFilter || p.provider === providerFilter) && (p.error || p.models.length === 0)
  );

  // An agent may hold a model that is no longer installed, or free text typed
  // before this picker existed. Surface it rather than silently rewriting the
  // agent's configuration on first render.
  const selectedIndex = options.findIndex(
    (o) => o.selection.provider === value.provider && o.selection.model === value.model
  );
  const orphan =
    selectedIndex === -1 && (value.provider || value.model)
      ? `${value.provider || "?"} / ${value.model || "default"} (not available)`
      : null;

  const allOptions = orphan
    ? [{ label: orphan, selection: value, group: "Current" }, ...options]
    : options;
  const currentIndex = orphan ? 0 : Math.max(selectedIndex, 0);

  // Preserve declaration order while grouping, so "Default" and "Automatic"
  // stay at the top and providers follow in the order the API returned them.
  const groups = allOptions.reduce<{ name: string; items: { option: Option; index: number }[] }[]>(
    (acc, option, index) => {
      const last = acc[acc.length - 1];
      if (last && last.name === option.group) last.items.push({ option, index });
      else acc.push({ name: option.group, items: [{ option, index }] });
      return acc;
    },
    []
  );

  if (isLoading) {
    return (
      <select id={id} className={className ?? SELECT_CLASS} disabled>
        <option>Loading models…</option>
      </select>
    );
  }

  return (
    <>
      <select
        id={id}
        data-testid="model-picker"
        value={currentIndex}
        disabled={disabled}
        onChange={(e) => onChange(allOptions[Number(e.target.value)].selection)}
        className={className ?? SELECT_CLASS}
      >
        {groups.map((g) => (
          <optgroup key={g.name} label={g.name}>
            {g.items.map(({ option, index }) => (
              <option key={index} value={index} disabled={option.disabled}>
                {option.label}
              </option>
            ))}
          </optgroup>
        ))}
      </select>
      {allOptions[currentIndex]?.lockReason && (
        <p className="mt-1 text-xs text-amber-700 dark:text-amber-400">
          {ACCESS_ACTION[allOptions[currentIndex].lockReason!]}{" "}
          <Link href="/panel/llm-providers" className="font-medium text-primary hover:underline">
            Models &amp; providers
          </Link>
          {!enforced && !isOwnKeyReason(allOptions[currentIndex].lockReason) && " · Preview: still runs for now."}
        </p>
      )}
      {isError && (
        <p className="mt-1 text-xs text-destructive">
          Could not load the model list. The platform default will be used.
        </p>
      )}
      {silentProviders.length > 0 && (
        <p className="mt-1 text-xs text-muted-foreground">
          {silentProviders
            .map((p) => `${providerName(p.provider)} ${p.error ? "is not reachable" : "reports no models"}`)
            .join("; ")}
          , so its models are not listed.{" "}
          <Link href="/panel/llm-providers" className="font-medium text-primary hover:underline">
            Check Models &amp; providers
          </Link>
          .
        </p>
      )}
      {missingRecommended && (
        <p className="mt-1 text-xs text-muted-foreground">
          {missingRecommended.provider
            ? `Not installed on ${providerName(missingRecommended.provider)}`
            : "Not installed"}
          : pull {missingRecommended.model} or add a provider in{" "}
          <Link href="/panel/llm-providers" className="font-medium text-primary hover:underline">
            Models &amp; providers
          </Link>
          .
        </p>
      )}
    </>
  );
}
