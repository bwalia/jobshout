"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { Loader2, Send, Settings2, Sparkles } from "lucide-react";
import { useAvailableModels } from "@/lib/hooks/useLLMProviders";
import { lockKey, useModelAccess, useModelLocks, useUsage } from "@/lib/hooks/useModelAccess";
import { MODEL_ACCESS_PAGE } from "@/lib/api/model-access";
import { planName } from "@/components/llm/ModelAccessSection";
import { providerName } from "@/components/agent/ModelPicker";
import { AccessDialog } from "@/components/ai/AccessDialog";
import { GetKeyLink } from "@/components/ai/GetKeyLink";
import { UsageBar } from "@/components/ai/UsageMeter";
import { accessPopup, askDraft, lastModel, meterFor, pendingAsk, usageLevel, type ChosenModel } from "@/lib/ask-ai";
import { ASK_AI } from "@/lib/strings/ai";
import type { AccessDecision, CheckItem } from "@/lib/types/model-access";

const PROVIDER_GROUP: Record<string, string> = {
  ollama: "JobShout (self-hosted)",
  claude: "Anthropic · Claude",
  openai: "OpenAI",
  gemini: "Google · Gemini",
  grok: "xAI · Grok",
};

/** A locked model only blocks when access is really refused: an own-key lock
 *  always; a subscription lock once the check is enforced. */
export function blocksSending(d: AccessDecision | undefined, enforcement?: string): boolean {
  if (!d || d.allowed) return false;
  if (d.reason === "OWN_KEY_MISSING" || d.reason === "OWN_KEY_INVALID") return true;
  return enforcement === "on";
}

/**
 * Dashboard "Ask AI": type a question, pick a model, send. The answer opens in
 * Chat on that model. Picking a model the org can't use opens the access
 * pop-up once per session (the message is kept); after that, a short note.
 */
export function AskAiCard() {
  const router = useRouter();
  const { data: models, isLoading } = useAvailableModels();
  const { data: access } = useModelAccess();
  const { data: meters } = useUsage();
  const [text, setText] = useState("");
  const [choice, setChoice] = useState<ChosenModel | null>(null);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [note, setNote] = useState<string | null>(null);
  const [sending, setSending] = useState(false);
  const inputRef = useRef<HTMLTextAreaElement>(null);

  // Restore the last model, and a question kept across a trip to checkout.
  useEffect(() => {
    const draft = askDraft.get();
    if (draft) {
      setText(draft.content);
      setChoice(draft.provider ? { provider: draft.provider, model: draft.model } : null);
      askDraft.set(null);
      return;
    }
    setChoice(lastModel.get());
  }, []);

  const groups = useMemo(
    () =>
      (models?.providers ?? [])
        .filter((p) => !p.error && p.models.length > 0)
        .map((p) => ({ provider: p.provider, models: p.models.map((m) => m.name) })),
    [models]
  );
  const items = useMemo<CheckItem[]>(
    () => groups.flatMap((g) => g.models.map((m) => ({ kind: "text" as const, provider: g.provider, model: m }))),
    [groups]
  );
  const { locks } = useModelLocks(items);

  // A remembered model that is no longer offered falls back to the default.
  const known = !choice || groups.some((g) => g.provider === choice.provider && g.models.includes(choice.model));
  const selected = known ? choice : null;
  const decision = selected ? locks.get(lockKey({ kind: "text", ...selected })) : undefined;
  const blocked = blocksSending(decision, access?.enforcement);
  const meter = selected && meters ? meterFor(meters, "text", selected.provider, selected.model) : undefined;
  const showMeter = meter && usageLevel(meter.used, meter.limit) !== "ok";

  const optionLabel = (provider: string, model: string) => {
    const d = locks.get(lockKey({ kind: "text", provider, model }));
    if (!d || d.allowed) return model;
    const why =
      d.reason === "OWN_KEY_MISSING" || d.reason === "OWN_KEY_INVALID"
        ? ASK_AI.lockedNoKey
        : ASK_AI.lockedPlan(planName(access?.plans ?? [], d.required_plan));
    return `Locked · ${model} · ${why}`;
  };

  const go = (c: ChosenModel | null) => {
    const content = text.trim();
    if (!content) return;
    setSending(true);
    lastModel.set(c);
    pendingAsk.set({ content, provider: c?.provider ?? "", model: c?.model ?? "" });
    router.push("/chat");
  };

  const onSend = (e?: React.FormEvent) => {
    e?.preventDefault();
    if (!text.trim() || sending) return;
    setNote(null);
    if (selected && blocked) {
      if (!accessPopup.shown()) {
        accessPopup.markShown();
        setDialogOpen(true);
      } else {
        setNote(ASK_AI.inlineNoAccess(selected.model));
      }
      return;
    }
    go(selected);
  };

  const onPick = (value: string) => {
    setNote(null);
    if (!value) {
      setChoice(null);
      lastModel.set(null);
      return;
    }
    const [provider, ...rest] = value.split("\u0000");
    const c = { provider, model: rest.join("\u0000") };
    setChoice(c);
    lastModel.set(c);
  };

  return (
    <section
      aria-labelledby="ask-ai-title"
      data-testid="ask-ai"
      className="rounded-xl border border-border bg-card p-5 shadow-card"
    >
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 id="ask-ai-title" className="flex items-center gap-2 text-base font-semibold">
            <Sparkles className="h-4 w-4 text-primary" aria-hidden /> {ASK_AI.title}
          </h2>
          <p className="mt-0.5 text-sm text-muted-foreground">{ASK_AI.subtitle}</p>
        </div>
        <Link
          href={MODEL_ACCESS_PAGE}
          className="inline-flex items-center gap-1.5 text-sm font-medium text-primary hover:underline"
        >
          <Settings2 className="h-4 w-4" aria-hidden /> {ASK_AI.manage}
        </Link>
      </div>

      <form className="mt-4 space-y-3" onSubmit={onSend}>
        <label htmlFor="ask-ai-input" className="sr-only">
          {ASK_AI.inputLabel}
        </label>
        <textarea
          id="ask-ai-input"
          ref={inputRef}
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) onSend(e);
          }}
          rows={2}
          placeholder={ASK_AI.placeholder}
          className="block w-full resize-y rounded-lg border border-input bg-background px-3 py-2.5 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        />
        <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
          <label htmlFor="ask-ai-model" className="text-sm font-medium sm:sr-only">
            {ASK_AI.modelLabel}
          </label>
          <select
            id="ask-ai-model"
            value={selected ? `${selected.provider}\u0000${selected.model}` : ""}
            onChange={(e) => onPick(e.target.value)}
            disabled={isLoading}
            aria-describedby={note ? "ask-ai-note" : undefined}
            className="h-9 min-w-0 flex-1 rounded-md border border-input bg-background px-2.5 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-60"
          >
            <option value="">{isLoading ? ASK_AI.loadingModels : ASK_AI.defaultModel}</option>
            {groups.map((g) => (
              <optgroup key={g.provider} label={PROVIDER_GROUP[g.provider] ?? providerName(g.provider)}>
                {g.models.map((m) => (
                  <option key={m} value={`${g.provider}\u0000${m}`}>
                    {optionLabel(g.provider, m)}
                  </option>
                ))}
              </optgroup>
            ))}
          </select>
          <button
            type="submit"
            disabled={!text.trim() || sending}
            className="inline-flex h-9 items-center justify-center gap-1.5 rounded-md bg-primary px-4 text-sm font-medium text-primary-foreground hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50"
          >
            {sending ? <Loader2 className="h-4 w-4 animate-spin" aria-hidden /> : <Send className="h-4 w-4" aria-hidden />}
            {sending ? ASK_AI.sending : ASK_AI.send}
          </button>
        </div>
        {selected && blocked && (decision?.reason === "OWN_KEY_MISSING" || decision?.reason === "OWN_KEY_INVALID") && (
          <GetKeyLink provider={selected.provider} />
        )}
        {showMeter && meter && <UsageBar meter={meter} compact />}
        <p id="ask-ai-note" role="status" aria-live="polite" className="text-sm text-amber-800 dark:text-amber-300">
          {note}
        </p>
      </form>

      {selected && (
        <AccessDialog
          open={dialogOpen}
          onOpenChange={(o) => {
            setDialogOpen(o);
            if (!o) requestAnimationFrame(() => inputRef.current?.focus());
          }}
          provider={selected.provider}
          model={selected.model}
          decision={decision}
          onLeave={() => askDraft.set({ content: text, provider: selected.provider, model: selected.model })}
          onUnlocked={() => {
            setDialogOpen(false);
            go(selected);
          }}
        />
      )}
    </section>
  );
}
