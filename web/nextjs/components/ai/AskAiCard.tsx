"use client";

import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { CornerDownLeft, Loader2, Settings2, Sparkles } from "lucide-react";
import { MODEL_ACCESS_PAGE } from "@/lib/api/model-access";
import { CreditsNotice } from "@/components/ai/CreditsNotice";
import { ModelPill, useTextModelAccess } from "@/components/ai/ModelSelect";
import { askDraft, lastModel, pendingAsk, type ChosenModel } from "@/lib/ask-ai";
import { ASK_AI } from "@/lib/strings/ai";

/**
 * Home's "Ask AI": a way into Chat. Type, pick a model with Chat's own
 * picker, send — the question opens in Chat on that model. Access, limits
 * and the access pop-up are Chat's: if the model needs access, Chat keeps
 * the question in its box and asks there. One flow, not two.
 */
export function AskAiCard() {
  const router = useRouter();
  const [text, setText] = useState("");
  const [choice, setChoice] = useState<ChosenModel | null>(null);
  const [sending, setSending] = useState(false);
  const inputRef = useRef<HTMLTextAreaElement>(null);

  // The model last used in Chat or here, and a question kept from before
  // a trip to checkout.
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

  const fill = (suggestion: string) => {
    setText(suggestion);
    requestAnimationFrame(() => {
      const el = inputRef.current;
      if (!el) return;
      el.focus();
      el.setSelectionRange(suggestion.length, suggestion.length);
    });
  };

  const onPick = (c: ChosenModel | null) => {
    setChoice(c);
    lastModel.set(c);
  };

  const onSend = (e?: React.FormEvent) => {
    e?.preventDefault();
    const content = text.trim();
    if (!content || sending) return;
    setSending(true);
    const c = state.selected;
    lastModel.set(c);
    pendingAsk.set({ content, provider: c?.provider ?? "", model: c?.model ?? "" });
    router.push("/chat");
  };

  return (
    <section
      aria-labelledby="ask-ai-title"
      data-testid="ask-ai"
      className="rounded-card border border-border bg-card p-5 shadow-card sm:p-6"
    >
      <CreditsNotice testId="ask-ai-quota" className="mb-4" />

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
            <ModelPill id="ask-ai-model" value={state.selected} onChange={onPick} state={state} />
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
      </form>
    </section>
  );
}
