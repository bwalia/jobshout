"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { AlertTriangle, RotateCcw, X } from "lucide-react";
import {
  useChatMessages,
  useChatSessions,
  useCreateChatSession,
  awaitingAssistant,
  chatKeys,
} from "@/lib/hooks/useChat";
import { toast } from "sonner";
import { streamChatMessage } from "@/lib/api/chat";
import { ModelErrorNotice } from "@/components/ai/ModelErrorNotice";
import { AccessDialog } from "@/components/ai/AccessDialog";
import { CreditsNotice } from "@/components/ai/CreditsNotice";
import { UsageBar } from "@/components/ai/UsageMeter";
import { useUsage } from "@/lib/hooks/useModelAccess";
import { ModelPill, useTextModelAccess } from "@/components/ai/ModelSelect";
import { chatDraft, lastModel, meterFor, pendingAsk, sessionModel, usageLevel, type ChosenModel } from "@/lib/ask-ai";
import { CHAT_ACCESS, MODEL_ERROR } from "@/lib/strings/ai";
import type { ModelError } from "@/lib/types/model-access";
import { useQueryClient } from "@tanstack/react-query";
import { sessionTitle, type ChatMessage, type ChatResponse, type ChatSession } from "@/lib/types/chat";
import { MessageList } from "./MessageList";
import { Composer } from "./Composer";
import { ChatHeader } from "./ChatHeader";
import { ChatEmptyState } from "./ChatEmptyState";
import { ChatContextRail } from "./ChatContextRail";
import { addressTo, placeholderFor, useSpecialists, type Specialist } from "./specialists";
import { cn } from "@/lib/utils/cn";

export function ChatPage({ className }: { className?: string }) {
  const qc = useQueryClient();
  const router = useRouter();
  const searchParams = useSearchParams();
  const createSession = useCreateChatSession();
  const sessionFromUrl = searchParams.get("session");
  const askFromUrl = searchParams.get("ask");
  const [sessionId, setSessionId] = useState<string | null>(sessionFromUrl);
  const [draft, setDraft] = useState("");
  const [failedDraft, setFailedDraft] = useState<string | null>(null);
  const [errorText, setErrorText] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [streaming, setStreaming] = useState("");
  const [runningLabel, setRunningLabel] = useState<string | null>(null);
  const [pending, setPending] = useState<ChatMessage | null>(null);
  const [turnFailed, setTurnFailed] = useState(false);
  /** Model the server said is answering. Sticky between turns so the header
   *  keeps naming it once the reply lands. */
  const [servingModel, setServingModel] = useState<string | null>(null);
  /** The model this chat answers on when one was chosen (Ask AI, or a
   *  one-click switch after a failure); null is the chat's own model. */
  const [chosen, setChosen] = useState<ChosenModel | null>(() =>
    sessionFromUrl ? sessionModel.get(sessionFromUrl) : null
  );
  const chosenRef = useRef<ChosenModel | null>(chosen);
  const [modelError, setModelError] = useState<ModelError | null>(null);
  const modelAccess = useTextModelAccess(chosen);
  // Only a chosen model can be refused: the chat's own model is free.
  // The picked model, or the chat's own (self-hosted, which needs a
  // subscription or the free allowance).
  const noAccess = modelAccess.blocked;
  const freeAllowance = modelAccess.decision?.free_allowance ? modelAccess.decision : undefined;
  // The picked model's own monthly meter: a small bar from 80% (used up is
  // the model-error notice, or the credits warning).
  const { data: meters } = useUsage();
  const modelMeter =
    modelAccess.selected && meters
      ? meterFor(meters, "text", modelAccess.selected.provider, modelAccess.selected.model)
      : undefined;
  const meterLevel = modelMeter ? usageLevel(modelMeter.used, modelMeter.limit) : "ok";
  const [accessOpen, setAccessOpen] = useState(false);
  // Dismissed: no more pop-ups on focus or typing, a note under the box instead.
  const accessDismissedRef = useRef(false);
  const [accessDismissed, setAccessDismissed] = useState(false);
  const sendAfterUnlockRef = useRef(false);
  const pickedRef = useRef(false);
  const messagesQuery = useChatMessages(sessionId, { pollForReply: !busy });
  const sessionsQuery = useChatSessions();
  const abortRef = useRef<AbortController | null>(null);
  const turnRef = useRef(0);
  const turnStartedAtRef = useRef(0);
  const sessionIdRef = useRef<string | null>(sessionFromUrl);
  const lastSentRef = useRef<string | null>(null);
  const roster = useSpecialists();
  /** The specialist picked in the box (a card, a starter or the rail). */
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const selected = roster.specialists.find((s) => s.agent.id === selectedId) ?? null;

  useEffect(() => {
    // New-chat first send sets the id, then the URL — don't treat that as a switch.
    if (sessionFromUrl === sessionIdRef.current) return;
    turnRef.current += 1;
    abortRef.current?.abort();
    abortRef.current = null;
    sessionIdRef.current = sessionFromUrl;
    setSessionId(sessionFromUrl);
    setPending(null);
    setStreaming("");
    setFailedDraft(null);
    setErrorText(null);
    setBusy(false);
    setRunningLabel(null);
    setTurnFailed(false);
    setServingModel(null);
    setModelError(null);
    const m = sessionFromUrl ? sessionModel.get(sessionFromUrl) : lastModel.get();
    chosenRef.current = m;
    setChosen(m);
    setDraft("");
    setSelectedId(null);
  }, [sessionFromUrl]);

  // Agent profile "Ask in chat" lands here with ?ask=… — prefill once, then drop
  // the query so a refresh doesn't keep rewriting the composer.
  useEffect(() => {
    if (!askFromUrl) return;
    setDraft(askFromUrl);
    const next = new URLSearchParams(searchParams.toString());
    next.delete("ask");
    const qs = next.toString();
    router.replace(qs ? `/chat?${qs}` : "/chat", { scroll: false });
    requestAnimationFrame(() => document.getElementById("chat-composer")?.focus());
  }, [askFromUrl, router, searchParams]);

  const ensureSession = useCallback(async () => {
    if (sessionId) return sessionId;
    const s = await createSession.mutateAsync();
    sessionIdRef.current = s.id;
    setSessionId(s.id);
    if (chosenRef.current) sessionModel.set(s.id, chosenRef.current);
    router.replace(`/chat?session=${s.id}`);
    return s.id;
  }, [sessionId, createSession, router]);

  const send = useCallback(
    async (text: string, opts?: { token?: string; display?: string; model?: ChosenModel | null }) => {
      const content = text.trim();
      const token = opts?.token;
      if (!content && !token) return;
      const shown = opts?.display?.trim() || content;
      const turn = ++turnRef.current;
      turnStartedAtRef.current = Date.now();
      abortRef.current?.abort();
      const ac = new AbortController();
      abortRef.current = ac;
      lastSentRef.current = shown;

      if (opts?.model !== undefined) {
        chosenRef.current = opts.model;
        setChosen(opts.model);
        if (sessionIdRef.current) sessionModel.set(sessionIdRef.current, opts.model);
      }
      const use = chosenRef.current;

      setFailedDraft(null);
      setErrorText(null);
      setModelError(null);
      setTurnFailed(false);
      setPending(optimisticUserMessage(shown, sessionId));
      setBusy(true);
      setStreaming("");
      setRunningLabel("Thinking");
      let id = sessionId;
      // The server names a chat from its first message as the turn starts;
      // reload the list on the turn's first event so the new title shows
      // now, not only once the whole reply is in (or never, if it drops).
      let titled = false;
      try {
        id = await ensureSession();
        if (turn !== turnRef.current) return;
        const sessionNow = id;
        await streamChatMessage(
          id,
          content || "yes",
          (ev) => {
            if (turn !== turnRef.current) return;
            if (!titled) {
              titled = true;
              const s = (qc.getQueryData<{ data?: ChatSession[] }>(chatKeys.sessions())?.data ?? []).find(
                (x) => x.id === sessionNow
              );
              if (!s || sessionTitle(s) === "New chat") void qc.invalidateQueries({ queryKey: chatKeys.sessions() });
            }
            if (ev.type === "token" && ev.token) {
              setRunningLabel(null);
              setStreaming((s) => s + ev.token);
            }
            if (ev.type === "model" && ev.model) {
              setServingModel(ev.model);
            }
            if (ev.type === "tool_call") {
              setRunningLabel(ev.label || humanise(ev.tool) || "Working");
            }
            if (ev.type === "error") {
              if (ev.model_error) setModelError(ev.model_error);
              setFailedDraft(shown);
              setErrorText(ev.error || "The agent could not finish this turn.");
              setTurnFailed(true);
            }
          },
          {
            confirmationToken: token,
            displayContent: shown !== content ? shown : undefined,
            signal: ac.signal,
            provider: use?.provider || undefined,
            model: use?.provider ? use.model : undefined,
          }
        );
        if (turn !== turnRef.current) return;
        await qc.invalidateQueries({ queryKey: chatKeys.messages(id) });
        await qc.invalidateQueries({ queryKey: chatKeys.sessions() });
      } catch (err) {
        if (turn !== turnRef.current) return;
        if (id) {
          void qc.invalidateQueries({ queryKey: chatKeys.messages(id) });
        }
        if (isDisconnectError(err)) {
          return;
        }
        setPending(null);
        setFailedDraft(shown);
        setErrorText(errorMessage(err));
        setTurnFailed(true);
      } finally {
        if (turn !== turnRef.current) return;
        setBusy(false);
        setRunningLabel(null);
      }
    },
    [ensureSession, qc, sessionId]
  );

  const doSend = () => {
    // A picked specialist is named in the message, so the chat hands it over.
    const text = addressTo(selected, draft);
    setDraft("");
    setSelectedId(null);
    void send(text);
  };

  const focusComposer = () =>
    requestAnimationFrame(() => document.getElementById("chat-composer")?.focus());

  /** A card: pick it for the box, or un-pick it when it already is. */
  const selectSpecialist = (s: Specialist) => {
    setSelectedId((id) => (id === s.agent.id ? null : s.agent.id));
    focusComposer();
  };

  /** A starter: pick its specialist and put the example in the box. */
  const trySpecialist = (s: Specialist, example: string) => {
    setSelectedId(s.agent.id);
    setDraft(example);
    focusComposer();
  };

  /** Pop-up when the chosen model can't be used — unless it was dismissed. */
  const checkAccess = () => {
    if (noAccess && !accessDismissedRef.current) setAccessOpen(true);
  };

  const dismissAccess = (dismissed: boolean) => {
    accessDismissedRef.current = dismissed;
    setAccessDismissed(dismissed);
  };

  // Without access, sending opens the pop-up instead (the typed text stays).
  // The server refuses such a request on its own as well.
  const onSend = () => {
    if (noAccess) {
      sendAfterUnlockRef.current = true;
      setAccessOpen(true);
      return;
    }
    doSend();
  };

  /** A different model in the picker: remembered for this chat, access re-checked. */
  const pickModel = (m: ChosenModel | null) => {
    chosenRef.current = m;
    setChosen(m);
    lastModel.set(m);
    if (sessionIdRef.current) sessionModel.set(sessionIdRef.current, m);
    dismissAccess(false);
    pickedRef.current = true;
  };

  // Re-check once the new model's access is known.
  useEffect(() => {
    if (!pickedRef.current || !modelAccess.locksLoaded) return;
    pickedRef.current = false;
    if (noAccess) setAccessOpen(true);
  }, [chosen, noAccess, modelAccess.locksLoaded]);

  // New chat: start on the last model used.
  useEffect(() => {
    if (sessionFromUrl || chosenRef.current) return;
    const m = lastModel.get();
    if (m) {
      chosenRef.current = m;
      setChosen(m);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Home's Ask AI hands its question over here, on the model it chose. The
  // access check is this page's: with access it is sent at once; without,
  // it waits in the box and the access pop-up opens, as if typed here.
  const askedRef = useRef(false);
  const [handoff, setHandoff] = useState<{ content: string; model: ChosenModel | null } | null>(null);
  useEffect(() => {
    if (askedRef.current || sessionFromUrl) return;
    askedRef.current = true;
    // A message typed before leaving to subscribe comes back.
    const kept = chatDraft.take();
    if (kept) setDraft((d) => d || kept);
    const ask = pendingAsk.take();
    if (!ask) return;
    const m = ask.provider ? { provider: ask.provider, model: ask.model } : null;
    chosenRef.current = m;
    setChosen(m);
    setHandoff({ content: ask.content, model: m });
  }, [sessionFromUrl]);
  useEffect(() => {
    if (!handoff || modelAccess.isLoading || !modelAccess.locksLoaded) return;
    setHandoff(null);
    if (modelAccess.blocked) {
      setDraft(handoff.content);
      sendAfterUnlockRef.current = true;
      setAccessOpen(true);
      return;
    }
    void send(handoff.content, { model: handoff.model });
  }, [handoff, modelAccess.isLoading, modelAccess.locksLoaded, modelAccess.blocked, send]);

  /** One click on "Continue with …": switch this chat's model and resend. */
  const switchModel = (alt: ChosenModel) => {
    const text = failedDraft ?? lastSentRef.current;
    if (!text) return;
    toast.info(MODEL_ERROR.switched(alt.model));
    void send(text, { model: { provider: alt.provider, model: alt.model } });
  };

  /** Abort the in-flight turn. The server keeps whatever it already wrote,
   *  so we refetch rather than dropping the partial reply on the floor. */
  const onStop = useCallback(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    setBusy(false);
    setRunningLabel(null);
    setStreaming("");
    if (sessionId) {
      void qc.invalidateQueries({ queryKey: chatKeys.messages(sessionId) });
    }
  }, [qc, sessionId]);

  const messages: ChatMessage[] = withPending(messagesQuery.data ?? [], pending);
  const waitingOnTurn = !busy && !turnFailed && awaitingAssistant(messages);
  const isEmpty = !sessionId && messages.length === 0 && !busy && !pending;
  const inFlight = busy || waitingOnTurn;

  const title = useMemo(() => {
    const s = (sessionsQuery.data?.data ?? []).find((x) => x.id === sessionId);
    if (s) return sessionTitle(s);
    const firstUser = messages.find((m) => m.role === "user");
    if (firstUser) return truncate(firstUser.content, 60);
    return "New chat";
  }, [sessionsQuery.data, sessionId, messages]);

  // The live event wins; before the first turn of a reloaded session, fall
  // back to whichever model signed the last reply.
  const model = servingModel ?? lastReplyModel(messages);

  const status = turnFailed
    ? "error"
    : streaming
      ? "streaming"
      : inFlight
        ? "working"
        : "idle";

  useEffect(() => {
    if (!pending) return;
    if (pendingSynced(messagesQuery.data ?? [], pending)) {
      setPending(null);
    }
  }, [messagesQuery.data, pending]);

  // Keep the typed reply on screen until the persisted agent message is in
  // the list — clearing on `done` made every turn blink out, then back in.
  useEffect(() => {
    if (!streaming) return;
    const vis = (messagesQuery.data ?? []).filter(
      (m) => m.role === "user" || m.role === "agent"
    );
    const last = vis[vis.length - 1];
    if (last?.role !== "agent") return;
    const ts = Date.parse(last.created_at);
    if (!Number.isNaN(ts) && ts + 2000 < turnStartedAtRef.current) return;
    setStreaming("");
  }, [messagesQuery.data, streaming]);

  const errorBanner = modelError ? (
    <ModelErrorNotice
      error={modelError}
      disabled={busy}
      onSwitch={switchModel}
      onRetry={() => {
        const text = failedDraft ?? lastSentRef.current;
        if (text) void send(text);
      }}
    />
  ) : errorText ? (
    <div
      role="alert"
      className="mb-2 flex items-start gap-2.5 rounded-xl border border-destructive/30 bg-destructive/5 px-3 py-2.5"
    >
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-destructive" />
      <div className="min-w-0 flex-1">
        <p className="text-sm font-medium text-foreground">
          That turn didn&apos;t finish
        </p>
        <p className="mt-0.5 break-words text-sm leading-6 text-muted-foreground">
          {errorText}
        </p>
      </div>
      {failedDraft ? (
        <button
          type="button"
          onClick={() => {
            const text = failedDraft;
            setFailedDraft(null);
            setErrorText(null);
            void send(text);
          }}
          className="flex h-8 shrink-0 items-center gap-1 rounded-md border border-border bg-card px-2.5 text-xs font-medium transition-colors hover:bg-secondary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <RotateCcw className="h-3 w-3" />
          Retry
        </button>
      ) : null}
      <button
        type="button"
        onClick={() => setErrorText(null)}
        aria-label="Dismiss error"
        className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        <X className="h-3.5 w-3.5" />
      </button>
    </div>
  ) : null;

  const composer = (
    <Composer
      value={draft}
      onChange={(v) => {
        setDraft(v);
        checkAccess();
      }}
      onInputFocus={checkAccess}
      toolbar={
        <>
          <label htmlFor="chat-model" className="sr-only">
            {CHAT_ACCESS.modelLabel}
          </label>
          <ModelPill
            id="chat-model"
            value={modelAccess.selected}
            onChange={pickModel}
            state={modelAccess}
            describedBy={noAccess && accessDismissed ? "chat-access-note" : undefined}
          />
        </>
      }
      below={
        noAccess && accessDismissed ? (
          <p id="chat-access-note" role="status" className="mt-2 px-1 text-sm text-amber-800 dark:text-amber-300">
            {CHAT_ACCESS.note}{" "}
            <button
              type="button"
              onClick={() => setAccessOpen(true)}
              className="font-medium underline underline-offset-2 hover:no-underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              {CHAT_ACCESS.setUp}
            </button>
          </p>
        ) : (
          <>
            {/* The same credits warning as Home's, with the same numbers. */}
            <CreditsNotice testId="chat-credits" className="mt-2" />
            {modelMeter && meterLevel !== "ok" && meterLevel !== "full" && (
              <div className="mt-2 px-1" data-testid="chat-usage">
                <UsageBar meter={modelMeter} compact />
              </div>
            )}
            {freeAllowance?.limit ? (
              <p className="mt-2 px-1 text-xs text-muted-foreground">
                {CHAT_ACCESS.freeAllowance(freeAllowance.used ?? 0, freeAllowance.limit)}
              </p>
            ) : null}
          </>
        )
      }
      onSend={onSend}
      onStop={onStop}
      streaming={inFlight}
      disabled={inFlight}
      variant={isEmpty ? "hero" : "docked"}
      placeholder={isEmpty || selected ? placeholderFor(selected, roster.specialists) : undefined}
      chip={
        selected
          ? {
              label: selected.agent.name,
              emoji: selected.category.emoji,
              tile: selected.category.tile,
              onRemove: () => setSelectedId(null),
            }
          : null
      }
    />
  );

  const rail = (
    <ChatContextRail
      messages={messages}
      liveModel={model}
      specialists={isEmpty ? undefined : roster.specialists}
      onPickSpecialist={isEmpty ? undefined : selectSpecialist}
      className={
        isEmpty
          ? "w-full lg:min-h-full lg:w-[300px] lg:border-l lg:border-[#e4e2dc] dark:lg:border-border"
          : "scrollbar-thin hidden w-[300px] overflow-y-auto border-l border-[#e4e2dc] dark:border-border xl:flex"
      }
    />
  );

  return (
    <div
      className={cn("flex h-[calc(100dvh-3rem)] bg-background lg:h-screen", className)}
      data-chat-layout={isEmpty ? "hero" : "docked"}
    >
      <AccessDialog
        open={accessOpen}
        onOpenChange={(open) => {
          setAccessOpen(open);
          if (!open) {
            sendAfterUnlockRef.current = false;
            dismissAccess(true);
          }
        }}
        provider={modelAccess.target.provider}
        model={modelAccess.targetName}
        decision={modelAccess.decision}
        onLeave={() => chatDraft.set(draft)}
        returnFocus={() => document.getElementById("chat-composer")?.focus()}
        onUnlocked={() => {
          const sendNow = sendAfterUnlockRef.current;
          sendAfterUnlockRef.current = false;
          dismissAccess(false);
          setAccessOpen(false);
          if (sendNow) doSend();
        }}
      />
      {isEmpty ? (
        // One scroll area: the main column, then the panel beside it on a
        // desktop and below it on smaller screens.
        <div className="scrollbar-thin flex min-w-0 flex-1 flex-col overflow-y-auto bg-[#f6f5f1] dark:bg-background lg:flex-row">
          <div className="min-w-0 flex-1 px-4 pb-10 pt-6 sm:px-6 lg:pt-8">
            <ChatEmptyState
              composer={
                <>
                  {errorBanner}
                  {composer}
                </>
              }
              specialists={roster.specialists}
              total={roster.total}
              loading={roster.isLoading}
              selectedId={selectedId}
              onSelect={selectSpecialist}
              onTry={trySpecialist}
            />
          </div>
          {rail}
        </div>
      ) : (
        // The transcript takes the whole column rather than a centred strip;
        // the rail beside it is what used to be empty margin.
        <div className="flex min-w-0 flex-1 flex-col">
          <div className="flex min-h-0 w-full flex-1 flex-col px-5 sm:px-6">
            <ChatHeader
              title={title}
              status={status}
              model={model}
              turns={
                messages.filter((m) => m.role === "user" || m.role === "agent").length
              }
              onNewChat={() => router.push("/chat")}
            />
            <MessageList
              key={sessionId ?? "new"}
              messages={messages}
              streamingText={streaming}
              runningLabel={runningLabel ?? (waitingOnTurn ? "Working" : null)}
              model={model}
              busy={inFlight}
              stickToBottom={busy}
              onConfirm={(token) => void send("yes", { token })}
              onCancel={() => void send("cancel")}
              onClarify={(value, label) => void send(value, { display: label })}
              onRetry={() => {
                const text = lastSentRef.current;
                if (text) void send(text);
              }}
            />
            <div className="pb-4">
              {errorBanner}
              {composer}
            </div>
          </div>
        </div>
      )}

      {isEmpty ? null : rail}
    </div>
  );
}

/** Model named by the most recent agent reply in this session, if any. */
function lastReplyModel(messages: ChatMessage[]): string | null {
  for (let i = messages.length - 1; i >= 0; i--) {
    const envelope = messages[i].metadata?.response as ChatResponse | undefined;
    const name = envelope?.usage?.model;
    if (name) return name;
  }
  return null;
}

function truncate(s: string, n: number): string {
  const t = s.trim().replace(/\s+/g, " ");
  return t.length > n ? `${t.slice(0, n - 1)}…` : t;
}

function humanise(tool?: string): string {
  return tool ? tool.replace(/_/g, " ") : "";
}

function errorMessage(err: unknown): string {
  if (err instanceof Error && err.message) return err.message;
  return "Something went wrong sending that message.";
}

function optimisticUserMessage(content: string, sessionId: string | null): ChatMessage {
  return {
    id: `pending-${Date.now()}`,
    session_id: sessionId ?? "pending",
    org_id: "",
    role: "user",
    source: "web",
    content,
    metadata: {},
    created_at: new Date().toISOString(),
  };
}

function pendingSynced(messages: ChatMessage[], pending: ChatMessage): boolean {
  const lastUser = [...messages].reverse().find((m) => m.role === "user");
  if (!lastUser || lastUser.content !== pending.content) return false;
  const lastTs = Date.parse(lastUser.created_at);
  const pendingTs = Date.parse(pending.created_at);
  if (Number.isNaN(lastTs) || Number.isNaN(pendingTs)) return true;
  return lastTs >= pendingTs - 2000;
}

function withPending(
  messages: ChatMessage[],
  pending: ChatMessage | null
): ChatMessage[] {
  if (!pending) return messages;
  if (pendingSynced(messages, pending)) return messages;
  return [...messages, pending];
}

function isDisconnectError(err: unknown): boolean {
  if (!err || typeof err !== "object") return false;
  const e = err as { name?: string; message?: string };
  if (e.name === "AbortError") return true;
  const msg = (e.message ?? "").toLowerCase();
  return (
    msg.includes("abort") || msg.includes("body stream") || msg.includes("networkerror")
  );
}
