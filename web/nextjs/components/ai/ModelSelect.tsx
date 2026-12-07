"use client";

import { useMemo } from "react";
import { useAvailableModels } from "@/lib/hooks/useLLMProviders";
import { lockKey, useModelAccess, useModelLocks } from "@/lib/hooks/useModelAccess";
import { planName } from "@/components/llm/ModelAccessSection";
import { providerName } from "@/components/agent/ModelPicker";
import { ASK_AI } from "@/lib/strings/ai";
import { cn } from "@/lib/utils/cn";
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
        .map((p) => ({ provider: p.provider, models: p.models.map((m) => m.name) })),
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
    if (!d || d.allowed) return model;
    const why =
      d.reason === "OWN_KEY_MISSING" || d.reason === "OWN_KEY_INVALID"
        ? ASK_AI.lockedNoKey
        : ASK_AI.lockedPlan(planName(access?.plans ?? [], d.required_plan));
    return `Locked · ${model} · ${why}`;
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
            <option key={m} value={`${g.provider}${SEP}${m}`}>
              {label(g.provider, m)}
            </option>
          ))}
        </optgroup>
      ))}
    </select>
  );
}
