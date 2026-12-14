"use client";

import { useMemo } from "react";
import { useAvailableModels } from "@/lib/hooks/useLLMProviders";
import { lockKey, useModelAccess, useModelLocks } from "@/lib/hooks/useModelAccess";
import { planName } from "@/components/llm/ModelAccessSection";
import { providerName } from "@/components/agent/ModelPicker";
import { ASK_AI } from "@/lib/strings/ai";
import { cn } from "@/lib/utils/cn";
import { chatModelLabel, isChatModel } from "@/lib/chat-models";
import type { ChosenModel } from "@/lib/ask-ai";
import type { AccessDecision, CheckItem } from "@/lib/types/model-access";

const PROVIDER_GROUP: Record<string, string> = {
  ollama: "JobShout (self-hosted)",
  claude: "Anthropic · Claude",
  openai: "OpenAI",
  gemini: "Google · Gemini",
  grok: "xAI · Grok",
  bedrock: "AWS Bedrock · Claude",
};

const SEP = "\u0000";

/** The chat's own model (JobShout's self-hosted assistant), when none is picked. */
export const DEFAULT_CHAT_MODEL: ChosenModel = { provider: "ollama", model: "" };

/** A locked model only blocks when access is really refused: an own-key lock
 *  always; a subscription lock once the check is enforced (as the server does). */
export function blocksSending(d: AccessDecision | undefined, enforcement?: string): boolean {
  if (!d || d.allowed) return false;
  if (d.reason === "OWN_KEY_MISSING" || d.reason === "OWN_KEY_INVALID") return true;
  return enforcement === "on";
}

/**
 * Whether to label a model "Locked": only when picking it would really be
 * refused (blocksSending), so a preview that doesn't enforce plans shows no
 * locks, and never for the model already chosen (the composer explains any
 * problem with it when you send).
 */
export function showsLock(d: AccessDecision | undefined, enforcement: string | undefined, isSelected: boolean): boolean {
  return !isSelected && blocksSending(d, enforcement);
}

/**
 * The text models the org can pick, grouped by provider, with each model's
 * access decision. `selected` is the choice if it is still offered (a
 * remembered model that is gone falls back to the default).
 */
export function useTextModelAccess(choice: ChosenModel | null) {
  const { data: models, isLoading } = useAvailableModels();
  const { data: access } = useModelAccess();
  const groups = useMemo(
    () =>
      (models?.providers ?? [])
        .filter((p) => !p.error && p.models.length > 0)
        .map((p) => ({ provider: p.provider, models: p.models.filter(isChatModel).map((m) => m.name) }))
        .filter((g) => g.models.length > 0),
    [models]
  );
  const items = useMemo<CheckItem[]>(
    () => [
      { kind: "text" as const, ...DEFAULT_CHAT_MODEL },
      ...groups.flatMap((g) => g.models.map((m) => ({ kind: "text" as const, provider: g.provider, model: m }))),
    ],
    [groups]
  );
  const { locks, isFetched: locksLoaded } = useModelLocks(items);
  const known = !choice || groups.some((g) => g.provider === choice.provider && g.models.includes(choice.model));
  const selected = known ? choice : null;
  // The model a message would go to: the picked one, else the chat's own.
  const target = selected ?? DEFAULT_CHAT_MODEL;
  const targetName = selected?.model ?? ASK_AI.defaultName;
  const decision = locks.get(lockKey({ kind: "text", ...target }));
  return {
    target,
    targetName,
    groups,
    locks,
    access,
    isLoading,
    locksLoaded,
    selected,
    decision,
    blocked: blocksSending(decision, access?.enforcement),
  };
}

/** Grouped model dropdown. Locked models stay selectable: picking one is how
 *  the access pop-up is reached. */
export function ModelSelect({
  id,
  value,
  onChange,
  state,
  className,
  describedBy,
  compact,
}: {
  id: string;
  value: ChosenModel | null;
  onChange: (m: ChosenModel | null) => void;
  state: ReturnType<typeof useTextModelAccess>;
  className?: string;
  describedBy?: string;
  compact?: boolean;
}) {
  const { groups, locks, access, isLoading } = state;
  const label = (provider: string, model: string) => {
    const d = locks.get(lockKey({ kind: "text", provider, model }));
    const isSelected = value?.provider === provider && value?.model === model;
    const name = chatModelLabel(provider, model);
    if (!d || !showsLock(d, access?.enforcement, isSelected)) return name;
    const why =
      d.reason === "OWN_KEY_MISSING" || d.reason === "OWN_KEY_INVALID"
        ? ASK_AI.lockedNoKey
        : ASK_AI.lockedPlan(planName(access?.plans ?? [], d.required_plan));
    return `Locked · ${name} · ${why}`;
  };
  return (
    <select
      id={id}
      value={value ? `${value.provider}${SEP}${value.model}` : ""}
      onChange={(e) => {
        const v = e.target.value;
        if (!v) return onChange(null);
        const [provider, ...rest] = v.split(SEP);
        onChange({ provider, model: rest.join(SEP) });
      }}
      disabled={isLoading}
      aria-describedby={describedBy}
      className={cn(
        "rounded-md border border-input bg-background text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-60",
        compact ? "h-8 max-w-[14rem] px-2 text-xs" : "h-9 min-w-0 flex-1 px-2.5",
        className
      )}
    >
      <option value="">{isLoading ? ASK_AI.loadingModels : ASK_AI.defaultModel}</option>
      {groups.map((g) => (
        <optgroup key={g.provider} label={PROVIDER_GROUP[g.provider] ?? providerName(g.provider)}>
          {g.models.map((m) => (
            <option key={m} value={`${g.provider}${SEP}${m}`} title={m}>
              {label(g.provider, m)}
            </option>
          ))}
        </optgroup>
      ))}
    </select>
  );
}

/** Short names for the pill; the full model id is in its tooltip. */
const FRIENDLY: Record<string, string> = {
  ollama: "JobShout model",
  claude: "Claude",
  bedrock: "Claude (AWS)",
  openai: "OpenAI",
  gemini: "Gemini",
  grok: "Grok",
};

/** Why a model is locked, in words, or "" when it isn't (or isn't shown as locked). */
function lockReason(
  state: ReturnType<typeof useTextModelAccess>,
  provider: string,
  model: string,
  isSelected = false
): string {
  const d = state.locks.get(lockKey({ kind: "text", provider, model }));
  if (!d || !showsLock(d, state.access?.enforcement, isSelected)) return "";
  return d.reason === "OWN_KEY_MISSING" || d.reason === "OWN_KEY_INVALID"
    ? `Locked: ${ASK_AI.lockedNoKey}`
    : `Locked: ${ASK_AI.lockedPlan(planName(state.access?.plans ?? [], d.required_plan))}`;
}

/**
 * The model picker as a short, friendly pill ("⚡ Fast model", plus 🔒 when
 * it is locked). The native select sits over it, invisible, so picking works
 * exactly as before — keyboard, screen readers and all — and a long model id
 * is never cut off: it is in the tooltip with the reason for any lock.
 */
export function ModelPill({
  id,
  value,
  onChange,
  state,
  describedBy,
}: {
  id: string;
  value: ChosenModel | null;
  onChange: (m: ChosenModel | null) => void;
  state: ReturnType<typeof useTextModelAccess>;
  describedBy?: string;
}) {
  const target = value ?? DEFAULT_CHAT_MODEL;
  const name = value ? FRIENDLY[value.provider] ?? providerName(value.provider) : "Fast model";
  const icon = value ? "✨" : "⚡";
  // The pill shows the chosen model (or the default): never as locked.
  const reason = lockReason(state, target.provider, target.model, true);
  const full = value ? `${providerName(value.provider)} · ${value.model}` : ASK_AI.defaultModel;
  const tip = [full, reason].filter(Boolean).join(" — ");
  return (
    <span
      title={tip}
      className="relative inline-flex h-8 shrink-0 items-center gap-1 rounded-full border border-[#e4e2dc] bg-[#f6f5f1] px-2.5 text-xs font-medium text-[#1f3550] focus-within:ring-2 focus-within:ring-ring hover:bg-[#efede7] dark:border-border dark:bg-muted dark:text-foreground"
    >
      <span aria-hidden>{icon}</span>
      <span className="whitespace-nowrap">{state.isLoading ? "Loading…" : name}</span>
      {reason ? <span aria-hidden>🔒</span> : null}
      <ModelSelect
        id={id}
        value={value}
        onChange={onChange}
        state={state}
        describedBy={describedBy}
        className="absolute inset-0 h-full w-full max-w-none cursor-pointer opacity-0"
        compact
      />
    </span>
  );
}
