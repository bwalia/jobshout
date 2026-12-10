"use client";

import { useEffect, useRef, useState } from "react";
import { ArrowUp, Slash, Square, X } from "lucide-react";
import { cn } from "@/lib/utils/cn";

// Questions about JobShout itself live here, out of the way of real work.
const SLASH = [
  { cmd: "/help", hint: "What can you do?" },
  { cmd: "/agents", hint: "List my agents" },
  { cmd: "/allowed", hint: "What am I allowed to do?" },
  { cmd: "/board", hint: "Who is working on what?" },
  { cmd: "/tasks", hint: "Show recent tasks" },
  { cmd: "/usage", hint: "What's my usage this month?" },
];

/** A specialist picked for this message, shown as a chip in the box. */
export interface ComposerChip {
  label: string;
  emoji: string;
  /** Icon tile classes (the agent's category colour). */
  tile: string;
  onRemove: () => void;
}

export function Composer({
  value,
  onChange,
  onSend,
  onStop,
  disabled,
  streaming,
  placeholder,
  variant = "docked",
  onInputFocus,
  toolbar,
  below,
  chip,
}: {
  value: string;
  onChange: (v: string) => void;
  onSend: () => void;
  onStop?: () => void;
  disabled?: boolean;
  /** A turn is in flight — the send button becomes Stop. */
  streaming?: boolean;
  placeholder?: string;
  variant?: "hero" | "docked";
  /** The message box got focus (access is checked here). */
  onInputFocus?: () => void;
  /** Shown at the start of the toolbar row (the model picker). */
  toolbar?: React.ReactNode;
  /** Shown under the box (the "no access yet" note). */
  below?: React.ReactNode;
  /** The specialist this message goes to, if one was picked. */
  chip?: ComposerChip | null;
}) {
  const ref = useRef<HTMLTextAreaElement>(null);
  const matches =
    value.startsWith("/") && !value.includes(" ")
      ? SLASH.filter((s) => s.cmd.startsWith(value))
      : [];
  const showSlash = matches.length > 0;
  const [highlight, setHighlight] = useState(0);
  const [focused, setFocused] = useState(false);
  const hero = variant === "hero";
  const canSend = Boolean(value.trim()) && !disabled;

  useEffect(() => {
    setHighlight(0);
  }, [value]);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, hero ? 220 : 180)}px`;
  }, [value, hero]);

  // "/" from anywhere on the page focuses the composer, the way every other
  // command surface in this app behaves.
  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (e.key !== "/" || e.metaKey || e.ctrlKey || e.altKey) return;
      const t = e.target as HTMLElement | null;
      if (t && /^(INPUT|TEXTAREA)$/.test(t.tagName)) return;
      if (t?.isContentEditable) return;
      e.preventDefault();
      ref.current?.focus();
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  function pickSlash(i: number) {
    const item = matches[i];
    if (item) {
      onChange(item.hint);
      ref.current?.focus();
    }
  }

  return (
    <div className="relative w-full">
      {showSlash ? (
        <ul
          role="listbox"
          aria-label="Slash commands"
          className="absolute bottom-full mb-2 w-full overflow-hidden rounded-xl border border-border bg-popover p-1 shadow-card-hover"
        >
          {matches.map((s, i) => (
            <li key={s.cmd} role="option" aria-selected={i === highlight}>
              <button
                type="button"
                className={cn(
                  "flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left text-sm transition-colors",
                  i === highlight ? "bg-secondary" : "hover:bg-secondary/60"
                )}
                onMouseEnter={() => setHighlight(i)}
                onClick={() => pickSlash(i)}
              >
                <Slash className="h-3.5 w-3.5 shrink-0 text-primary" />
                <span className="font-mono text-xs font-medium">{s.cmd}</span>
                <span className="ml-auto truncate text-xs text-muted-foreground">
                  {s.hint}
                </span>
              </button>
            </li>
          ))}
        </ul>
      ) : null}

      <div
        className={cn(
          "rounded-2xl border bg-white transition-[border-color,box-shadow] duration-200 dark:bg-card",
          "border-[#e4e2dc] shadow-[0_2px_10px_rgba(31,53,80,0.06)] dark:border-border",
          "focus-within:border-[#1f3550] focus-within:shadow-[0_6px_24px_rgba(31,53,80,0.12)] dark:focus-within:border-primary",
          hero ? "px-4 pb-2.5 pt-3.5" : "px-3 pb-2 pt-2.5"
        )}
      >
        {chip ? (
          <div className="mb-1.5 flex">
            <span className="inline-flex max-w-full items-center gap-1.5 rounded-full border border-[#c9d4e3] bg-[#eef2f7] py-0.5 pl-1 pr-1 text-sm font-medium text-[#1f3550] dark:border-border dark:bg-primary-tint dark:text-primary">
              <span aria-hidden className={cn("flex h-6 w-6 items-center justify-center rounded-full text-sm", chip.tile)}>
                {chip.emoji}
              </span>
              <span className="truncate">{chip.label}</span>
              <button
                type="button"
                onClick={() => {
                  chip.onRemove();
                  ref.current?.focus();
                }}
                aria-label={`Remove ${chip.label}`}
                className="flex h-6 w-6 shrink-0 items-center justify-center rounded-full hover:bg-[#dbe3ee] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring dark:hover:bg-muted"
              >
                <X className="h-3.5 w-3.5" aria-hidden />
              </button>
            </span>
          </div>
        ) : null}
        <label htmlFor="chat-composer" className="sr-only">
          Message JobShout
        </label>
        <textarea
          id="chat-composer"
          ref={ref}
          rows={hero ? 3 : 1}
          value={value}
          placeholder={
            placeholder ??
            (hero ? "Describe a job in plain English" : "Reply, or ask for something else…")
          }
          className={cn(
            "w-full resize-none bg-transparent leading-7 outline-none placeholder:text-[#6b7280] dark:placeholder:text-muted-foreground",
            hero ? "min-h-[72px] text-base" : "min-h-[24px] text-[0.9375rem]"
          )}
          onChange={(e) => onChange(e.target.value)}
          onFocus={() => {
            setFocused(true);
            onInputFocus?.();
          }}
          onBlur={() => setFocused(false)}
          onKeyDown={(e) => {
            if (e.nativeEvent.isComposing) return;
            if (showSlash) {
              if (e.key === "ArrowDown") {
                e.preventDefault();
                setHighlight((h) => (h + 1) % matches.length);
                return;
              }
              if (e.key === "ArrowUp") {
                e.preventDefault();
                setHighlight((h) => (h - 1 + matches.length) % matches.length);
                return;
              }
              if (e.key === "Escape") {
                e.preventDefault();
                onChange("");
                return;
              }
              if (e.key === "Tab" || e.key === "Enter") {
                e.preventDefault();
                pickSlash(highlight);
                return;
              }
            }
            if (e.key === "Enter" && !e.shiftKey) {
              e.preventDefault();
              if (canSend) onSend();
            }
          }}
        />

        <div className="mt-1.5 flex items-center gap-2">
          {toolbar}
          {/* Key hints only while typing; otherwise just the way into commands. */}
          <p
            className="hidden min-w-0 flex-1 truncate text-xs text-[#4b5563] dark:text-muted-foreground sm:block"
            aria-live="polite"
          >
            {focused ? "↵ send · Shift+↵ new line" : "Type / for commands"}
          </p>
          <span className="flex-1 sm:hidden" />

          {streaming && onStop ? (
            <button
              type="button"
              onClick={onStop}
              aria-label="Stop generating"
              className="flex h-9 items-center gap-1.5 rounded-full border border-border px-3 text-xs font-medium text-foreground transition-colors hover:bg-secondary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring max-sm:h-11"
            >
              <Square className="h-3 w-3 fill-current" />
              Stop
            </button>
          ) : (
            <button
              type="button"
              disabled={!canSend}
              onClick={onSend}
              aria-label="Send message"
              className={cn(
                "flex h-9 w-9 shrink-0 items-center justify-center rounded-full transition-all duration-200 max-sm:h-11 max-sm:w-11",
                "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-card",
                canSend
                  ? "bg-[#1f3550] text-white hover:opacity-90 dark:bg-primary dark:text-primary-foreground"
                  : "cursor-not-allowed bg-[#e4e2dc] text-[#6b7280] dark:bg-muted dark:text-muted-foreground"
              )}
            >
              <ArrowUp className="h-4 w-4" />
            </button>
          )}
        </div>
      </div>
      {below}
    </div>
  );
}

