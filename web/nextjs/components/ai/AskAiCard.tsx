"use client";

import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { AlertTriangle, CornerDownLeft, Loader2, Paperclip, Settings2, Sparkles } from "lucide-react";
import { useUsage } from "@/lib/hooks/useModelAccess";
import { MODEL_ACCESS_PAGE } from "@/lib/api/model-access";
import { AccessDialog } from "@/components/ai/AccessDialog";
import { GetKeyLink } from "@/components/ai/GetKeyLink";
import { UsageBar } from "@/components/ai/UsageMeter";
import { ModelSelect, useTextModelAccess } from "@/components/ai/ModelSelect";
import { accessPopup, askDraft, lastModel, meterFor, pendingAsk, usageLevel, type ChosenModel } from "@/lib/ask-ai";
import { ASK_AI, formatResetDate } from "@/lib/strings/ai";
import { UPGRADE_PLAN_HREF, useCredits } from "@/lib/hooks/useCredits";

/**
 * Dashboard "Ask AI": type a question, pick a model, send. The answer opens in
 * Chat on that model. Picking a model the org can't use opens the access
 * pop-up once per session (the message is kept); after that, a short note.
 */
export function AskAiCard() {
  const router = useRouter();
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

  const state = useTextModelAccess(choice);
  const { selected, target, targetName, decision, blocked } = state;
  const credits = useCredits();
  const meter = selected && meters ? meterFor(meters, "text", selected.provider, selected.model) : undefined;
  const level = meter ? usageLevel(meter.used, meter.limit) : "ok";
  // Used up: a warning box with a way forward instead of a red bar. Nearly
  // used up: the small bar as before.
  const usedUp = meter ? level === "full" : Boolean(credits?.usedUp);
  const quotaMeter = meter ?? credits?.meter;
  const showMeter = meter && level !== "ok" && level !== "full";

  const fill = (suggestion: string) => {
    setText(suggestion);
    setNote(null);
    requestAnimationFrame(() => {
      const el = inputRef.current;
      if (!el) return;
      el.focus();
      el.setSelectionRange(suggestion.length, suggestion.length);
    });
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
    if (blocked) {
      if (!accessPopup.shown()) {
        accessPopup.markShown();
        setDialogOpen(true);
      } else {
        setNote(ASK_AI.inlineNoAccess(targetName));
      }
      return;
    }
    go(selected);
  };

  const onPick = (c: ChosenModel | null) => {
    setNote(null);
    setChoice(c);
    lastModel.set(c);
  };

  return (
    <section
      aria-labelledby="ask-ai-title"
      data-testid="ask-ai"
      className="rounded-card border border-border bg-card p-5 shadow-card sm:p-6"
    >
      {usedUp && quotaMeter && (
        <div
          role="status"
          data-testid="ask-ai-quota"
          className="mb-4 flex flex-col gap-3 rounded-xl border border-warning-border bg-warning-box p-3.5 sm:flex-row sm:items-center"
        >
          <p className="flex flex-1 items-start gap-2 text-sm leading-snug text-warning-foreground">
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden />
            {(credits?.enforced ? ASK_AI.quotaUsedUp : ASK_AI.quotaOverNotEnforced)(
              quotaMeter.used,
              quotaMeter.limit,
              credits?.planName ?? "plan",
              formatResetDate(quotaMeter.reset_at)
            )}
          </p>
          <div className="flex shrink-0 flex-wrap gap-2">
            <Link
              href={MODEL_ACCESS_PAGE}
              className="inline-flex min-h-10 items-center rounded-button border border-border bg-card px-3 text-sm font-semibold text-foreground hover:bg-secondary"
            >
              {ASK_AI.useOwnKey}
            </Link>
            <Link
              href={UPGRADE_PLAN_HREF}
              className="inline-flex min-h-10 items-center rounded-button bg-primary px-3 text-sm font-semibold text-primary-foreground hover:opacity-90"
            >
              {ASK_AI.upgradePlan}
            </Link>
          </div>
        </div>
      )}

      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 id="ask-ai-title" className="flex items-center gap-2 font-display text-lg font-semibold">
            <Sparkles className="h-4 w-4 text-primary" aria-hidden /> {ASK_AI.title}
          </h2>
          <p className="mt-0.5 text-sm text-muted-foreground">{ASK_AI.subtitle}</p>
        </div>
        <Link
          href={MODEL_ACCESS_PAGE}
          className="inline-flex min-h-10 items-center gap-1.5 text-sm font-medium text-primary hover:underline"
        >
          <Settings2 className="h-4 w-4" aria-hidden /> {ASK_AI.manage}
        </Link>
      </div>

      <form className="mt-3 space-y-3" onSubmit={onSend}>
        <div className="rounded-xl border border-input bg-background transition-shadow focus-within:border-ring focus-within:ring-2 focus-within:ring-ring/30">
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
            className="block w-full resize-none rounded-t-xl bg-transparent px-3.5 pb-1 pt-3 text-base outline-none placeholder:text-muted-foreground focus-visible:outline-none"
          />
          <div className="flex flex-wrap items-center gap-1.5 px-2 pb-2">
            <label htmlFor="ask-ai-model" className="sr-only">
              {ASK_AI.modelLabel}
            </label>
            <ModelSelect
              id="ask-ai-model"
              value={selected}
              onChange={onPick}
              state={state}
              compact
              className="h-9 rounded-full border-border bg-card"
              describedBy={note ? "ask-ai-note" : undefined}
            />
            <button
              type="button"
              aria-disabled="true"
              aria-label={`${ASK_AI.attach} (${ASK_AI.attachSoon.toLowerCase()})`}
              title={ASK_AI.attachSoon}
              onClick={(e) => e.preventDefault()}
              className="flex h-10 w-10 items-center justify-center rounded-button text-muted-foreground opacity-60 hover:bg-secondary aria-disabled:cursor-not-allowed"
            >
              <Paperclip className="h-4 w-4" aria-hidden />
            </button>
            <button
              type="submit"
              disabled={!text.trim() || sending}
              className="ml-auto inline-flex h-10 items-center justify-center gap-1.5 rounded-button bg-primary px-4 text-sm font-semibold text-primary-foreground hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 disabled:opacity-50"
            >
              {sending ? <Loader2 className="h-4 w-4 animate-spin" aria-hidden /> : null}
              {sending ? ASK_AI.sending : ASK_AI.send}
              {!sending && <CornerDownLeft className="h-3.5 w-3.5 opacity-80" aria-hidden />}
            </button>
          </div>
        </div>

        <ul aria-label={ASK_AI.suggestionsLabel} className="flex flex-wrap gap-2">
          {ASK_AI.suggestions.map((sug) => (
            <li key={sug}>
              <button
                type="button"
                onClick={() => fill(sug)}
                className="inline-flex min-h-10 items-center rounded-full border border-border bg-card px-3.5 text-sm text-foreground transition-colors hover:border-primary/40 hover:bg-primary-tint hover:text-primary"
              >
                {sug}
              </button>
            </li>
          ))}
        </ul>

        {blocked && (decision?.reason === "OWN_KEY_MISSING" || decision?.reason === "OWN_KEY_INVALID") && (
          <GetKeyLink provider={target.provider} />
        )}
        {showMeter && meter && <UsageBar meter={meter} compact />}
        <p id="ask-ai-note" role="status" aria-live="polite" className="text-sm text-amber-800 dark:text-amber-300">
          {note}
        </p>
      </form>

      <AccessDialog
        open={dialogOpen}
        onOpenChange={(o) => {
          setDialogOpen(o);
          if (!o) requestAnimationFrame(() => inputRef.current?.focus());
        }}
        provider={target.provider}
        model={targetName}
        decision={decision}
        onLeave={() => askDraft.set({ content: text, provider: selected?.provider ?? "", model: selected?.model ?? "" })}
        onUnlocked={() => {
          setDialogOpen(false);
          go(selected);
        }}
      />
    </section>
  );
}
