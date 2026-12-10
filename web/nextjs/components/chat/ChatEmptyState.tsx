"use client";

import { useMemo, useState } from "react";
import Link from "next/link";
import { useAgents } from "@/lib/hooks/useAgents";
import { useChatSessions } from "@/lib/hooks/useChat";
import { ago } from "@/lib/jobs";
import { sessionTitle, type ChatSession } from "@/lib/types/chat";
import { cn } from "@/lib/utils/cn";
import { usedLabel, type Specialist } from "./specialists";

/**
 * The Chat page before the first message. The box is the main action, so it
 * sits right under the heading; below it, real tasks to try (each
 * specialist's own examples), the specialists themselves, and recent chats.
 * Everything comes from the org's agents, schemas, runs and sessions.
 */

const SHOWN_SPECIALISTS = 8;
const SHOWN_STARTERS = 4;
const SHOWN_CHATS = 5;

const secondary = "text-[#4b5563] dark:text-muted-foreground";
const sectionTitle = "text-sm font-semibold text-[#1f2937] dark:text-foreground";
const sectionLink =
  "rounded text-sm font-medium text-[#1f3550] hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring dark:text-primary";

export function ChatEmptyState({
  composer,
  specialists,
  total,
  loading,
  selectedId,
  onSelect,
  onTry,
}: {
  /** The message box, placed right under the heading. */
  composer: React.ReactNode;
  specialists: Specialist[];
  total: number;
  loading: boolean;
  selectedId: string | null;
  /** Card click: pick (or un-pick) this specialist in the box. */
  onSelect: (s: Specialist) => void;
  /** Starter click: pick the specialist and put its example in the box. */
  onTry: (s: Specialist, example: string) => void;
}) {
  // One example per specialist, most recently used first.
  const starters = useMemo(
    () =>
      specialists
        .filter((s) => s.examples.length > 0)
        .slice(0, SHOWN_STARTERS)
        .map((s) => ({ specialist: s, example: s.examples[0] })),
    [specialists]
  );
  const shown = specialists.slice(0, SHOWN_SPECIALISTS);

  return (
    <div className="mx-auto w-full max-w-[860px]">
      <div className="mb-5 text-center">
        <h1 className="font-display text-3xl tracking-tight text-[#1f2937] dark:text-foreground">
          What should we get done?
        </h1>
        <p className={cn("mx-auto mt-2 max-w-xl text-base leading-7", secondary)}>
          Describe a job in plain English. A specialist plans it, runs it in your real
          tools, and stops for your approval before anything irreversible.
        </p>
      </div>

      {composer}

      {starters.length > 0 ? (
        <div className="mt-4 flex flex-wrap items-center gap-2" aria-label="Example tasks">
          <span className={cn("text-sm font-medium", secondary)}>Try:</span>
          {starters.map(({ specialist, example }) => (
            <button
              key={specialist.agent.id}
              type="button"
              onClick={() => onTry(specialist, example)}
              title={`${specialist.agent.name}: ${example}`}
              className="inline-flex max-w-full items-center gap-1.5 rounded-full border border-[#e4e2dc] bg-white px-3 py-1.5 text-sm text-[#1f2937] transition-colors hover:border-[#1f3550]/40 hover:bg-[#eef2f7] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring dark:border-border dark:bg-card dark:text-foreground dark:hover:bg-muted"
            >
              <span aria-hidden>{specialist.category.emoji}</span>
              <span className="truncate">{example}</span>
            </button>
          ))}
        </div>
      ) : null}

      <section className="mt-9" aria-labelledby="chat-specialists">
        <div className="mb-3 flex items-baseline justify-between gap-2">
          <h2 id="chat-specialists" className={sectionTitle}>
            Your specialists
          </h2>
          {total > 0 ? (
            <Link href="/panel/agents" className={sectionLink}>
              See all {total} →
            </Link>
          ) : null}
        </div>
        {loading ? (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
            {Array.from({ length: 4 }).map((_, i) => (
              <div key={i} className="h-[112px] animate-chat-shimmer rounded-[14px] border border-[#e4e2dc] bg-white/60 dark:border-border dark:bg-muted/40" />
            ))}
          </div>
        ) : shown.length === 0 ? (
          <p className={cn("text-sm", secondary)}>
            No agents yet.{" "}
            <Link href="/panel/agents?new=1" className={sectionLink}>
              Create one →
            </Link>
          </p>
        ) : (
          <ul className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
            {shown.map((s) => (
              <li key={s.agent.id}>
                <SpecialistCard
                  specialist={s}
                  selected={s.agent.id === selectedId}
                  onClick={() => onSelect(s)}
                />
              </li>
            ))}
          </ul>
        )}
      </section>

      <RecentChats />
    </div>
  );
}

function SpecialistCard({
  specialist,
  selected,
  onClick,
}: {
  specialist: Specialist;
  selected: boolean;
  onClick: () => void;
}) {
  const { agent, category } = specialist;
  const used = usedLabel(specialist.lastUsedAt);
  // A role that only repeats the name says nothing; fall back to the category.
  const about = [agent.description, agent.role]
    .map((t) => (t ?? "").trim())
    .find((t) => t && t.toLowerCase() !== agent.name.trim().toLowerCase());
  return (
    <button
      type="button"
      onClick={onClick}
      aria-pressed={selected}
      className={cn(
        "flex h-full w-full flex-col gap-2 rounded-[14px] border bg-white p-3.5 text-left transition-[border-color,box-shadow] duration-150 dark:bg-card",
        "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
        selected
          ? "border-[#2563eb] ring-2 ring-[#2563eb]/25"
          : "border-[#e4e2dc] hover:border-[#1f3550]/40 hover:shadow-[0_2px_10px_rgba(31,53,80,0.06)] dark:border-border"
      )}
    >
      <span
        aria-hidden
        className={cn("flex h-9 w-9 shrink-0 items-center justify-center rounded-[10px] text-lg", category.tile)}
      >
        {category.emoji}
      </span>
      {/* Stacked under the icon so the name gets the card's full width. */}
      <span className="min-w-0">
        <span className="block break-words text-sm font-semibold leading-5 text-[#1f2937] dark:text-foreground">
          {agent.name}
        </span>
        <span className={cn("mt-0.5 block text-xs", secondary)}>
          {category.name}
          {used ? ` · ${used}` : ""}
        </span>
      </span>
      {about ? (
        <span className={cn("line-clamp-1 text-[0.8125rem] leading-5", secondary)} title={about}>
          {about}
        </span>
      ) : null}
    </button>
  );
}

/** The last few conversations; hidden when there are none. */
function RecentChats() {
  const sessionsQuery = useChatSessions();
  const agentsQuery = useAgents({ per_page: 100 });
  const [all, setAll] = useState(false);

  const sessions = useMemo(
    () =>
      [...(sessionsQuery.data?.data ?? [])].sort(
        (a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at)
      ),
    [sessionsQuery.data]
  );
  const names = useMemo(
    () => new Map((agentsQuery.data?.data ?? []).map((a) => [a.id, a.name])),
    [agentsQuery.data]
  );

  if (sessions.length === 0) return null;
  const shown = all ? sessions : sessions.slice(0, SHOWN_CHATS);

  return (
    <section className="mt-9" aria-labelledby="chat-recent">
      <div className="mb-3 flex items-baseline justify-between gap-2">
        <h2 id="chat-recent" className={sectionTitle}>
          Recent chats
        </h2>
        {sessions.length > SHOWN_CHATS ? (
          <button type="button" onClick={() => setAll((v) => !v)} className={sectionLink} aria-expanded={all}>
            {all ? "Show fewer" : "View all →"}
          </button>
        ) : null}
      </div>
      <ul className="divide-y divide-[#e4e2dc] overflow-hidden rounded-[14px] border border-[#e4e2dc] bg-white dark:divide-border dark:border-border dark:bg-card">
        {shown.map((s) => (
          <li key={s.id}>
            <ChatRow session={s} agent={chatAgent(s, names)} />
          </li>
        ))}
      </ul>
    </section>
  );
}

export function chatAgent(s: ChatSession, names: Map<string, string>): string {
  return (s.agent_id && names.get(s.agent_id)) || "JobShout";
}

export function ChatRow({ session, agent }: { session: ChatSession; agent: string }) {
  return (
    <Link
      href={`/chat?session=${session.id}`}
      className="flex flex-col gap-0.5 px-4 py-3 transition-colors sm:flex-row sm:items-center sm:gap-3 hover:bg-[#f6f5f1] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring dark:hover:bg-muted"
    >
      <span className="min-w-0 flex-1 truncate text-sm font-medium text-[#1f2937] dark:text-foreground">
        {sessionTitle(session)}
      </span>
      <span className={cn("truncate text-xs sm:shrink-0", secondary)}>
        {agent} · {ago(session.updated_at)}
      </span>
    </Link>
  );
}
