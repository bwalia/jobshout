"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import * as Popover from "@radix-ui/react-popover";
import { AlertTriangle, Check, ChevronsUpDown, Search } from "lucide-react";
import { useImageModels } from "@/lib/hooks/useImages";
import { lockKey, useModelAccess, useModelLocks } from "@/lib/hooks/useModelAccess";
import { planName } from "@/components/llm/ModelAccessSection";
import type { CheckItem } from "@/lib/types/model-access";
import type { ImageModel } from "@/lib/types/image";
import { cn } from "@/lib/utils/cn";

/** The two fields a choice consists of. Mirrors the API shape exactly. */
export interface ImageModelSelection {
  provider: string;
  model: string;
}

interface ImageModelPickerProps {
  value: ImageModelSelection;
  onChange: (value: ImageModelSelection) => void;
  id?: string;
  disabled?: boolean;
  className?: string;
  /** What "no pick" means here when it is not the platform default. */
  taskDefault?: ImageModelSelection;
}

/** How a provider key is titled in the dropdown. */
const PROVIDER_LABELS: Record<string, string> = {
  gemini: "Gemini",
  mflux: "Local (workstation)",
  openai: "OpenAI",
  flux: "FLUX",
  midjourney: "Midjourney (unofficial)",
  claude: "Claude (vector drawings)",
  "claude-art": "Claude (AI images)",
};

function providerLabel(provider: string): string {
  return PROVIDER_LABELS[provider] ?? provider;
}

/**
 * The notes after a model's name.
 *
 * "not downloaded" is the label that earns its place: mflux knows about thirty
 * models and has the weights for one. Selecting any other starts a
 * multi-gigabyte download that looks, from the UI, exactly like a generation
 * that never finishes — so the difference is stated rather than implied.
 */
function notesFor(m: ImageModel): string[] {
  const notes: string[] = [];
  if (m.unlisted) notes.push("default");
  if (m.fast) notes.push("fast");
  if (!m.available) notes.push("not downloaded");
  return notes;
}

/** One selectable row. The empty key is "Platform default". */
interface Row {
  key: string;
  provider: string;
  model: string;
  label: string;
  notes: string[];
}

const serialize = (provider: string, model: string) => `${provider}::${model}`;

/**
 * Chooses which image model draws a picture: every model of every configured
 * provider, grouped by provider, with a search box inside the dropdown.
 *
 * A provider whose model list could not be read is still shown, with why, so
 * a missing provider reads as a fault to fix rather than as "not offered".
 */
export function ImageModelPicker({
  value,
  onChange,
  id = "image-model",
  disabled = false,
  className = "",
  taskDefault,
}: ImageModelPickerProps) {
  const { data, isLoading } = useImageModels();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const listRef = useRef<HTMLDivElement>(null);

  const providerErrors = useMemo(() => data?.provider_errors ?? {}, [data]);
  const { data: access } = useModelAccess();
  const lockItems = useMemo<CheckItem[]>(
    () => (data?.models ?? []).map((m) => ({ kind: "image" as const, provider: m.provider, model: m.name })),
    [data]
  );
  const { locks } = useModelLocks(lockItems);
  /** "locked · JobShout Pro" or "needs your key", for a model this org cannot use. */
  const lockNote = (provider: string, model: string): string | null => {
    const d = locks.get(lockKey({ kind: "image", provider, model }));
    if (!d || d.allowed) return null;
    if (d.reason === "OWN_KEY_MISSING" || d.reason === "OWN_KEY_INVALID") return "locked · needs your key";
    return `locked · ${planName(access?.plans ?? [], d.required_plan)}`;
  };

  /** Providers in list order, each with its models; errored ones included. */
  const groups = useMemo(() => {
    const byProvider = new Map<string, ImageModel[]>();
    for (const m of data?.models ?? []) {
      const list = byProvider.get(m.provider) ?? [];
      list.push(m);
      byProvider.set(m.provider, list);
    }
    for (const p of Object.keys(data?.provider_errors ?? {})) {
      if (!byProvider.has(p)) byProvider.set(p, []);
    }
    return Array.from(byProvider.entries());
  }, [data]);

  /**
   * A stored choice naming a model the server no longer offers is surfaced at
   * the top rather than silently replaced. Overwriting it would discard a
   * deliberate decision because a workstation happened to be asleep when the
   * page loaded.
   */
  const orphaned = useMemo(() => {
    if (!value.model || !data?.models) return null;
    const known = data.models.some((m) => m.name === value.model && m.provider === value.provider);
    return known ? null : value.model;
  }, [value, data]);

  const q = query.trim().toLowerCase();

  const defaultLabel = taskDefault?.provider
    ? `Default: ${taskDefault.model || "default model"} · ${providerLabel(taskDefault.provider)}`
    : `Platform default${data?.default_provider ? ` (${providerLabel(data.default_provider)})` : ""}`;

  /** What is shown, in order: rows to pick from, grouped for display. */
  const visible = useMemo(() => {
    const matches = (m: ImageModel) =>
      !q ||
      m.name.toLowerCase().includes(q) ||
      m.provider.toLowerCase().includes(q) ||
      providerLabel(m.provider).toLowerCase().includes(q) ||
      (m.repo ?? "").toLowerCase().includes(q);
    const out: { provider: string | null; error?: string; rows: Row[] }[] = [];
    const top: Row[] = [];
    if (!q || defaultLabel.toLowerCase().includes(q)) {
      top.push({ key: "", provider: "", model: "", label: defaultLabel, notes: [] });
    }
    if (orphaned && (!q || orphaned.toLowerCase().includes(q))) {
      top.push({
        key: serialize(value.provider, orphaned),
        provider: value.provider,
        model: orphaned,
        label: orphaned,
        notes: ["not available"],
      });
    }
    if (top.length) out.push({ provider: null, rows: top });
    for (const [provider, models] of groups) {
      const rows = models.filter(matches).map((m) => ({
        key: serialize(provider, m.name),
        provider,
        model: m.name,
        label: m.name,
        notes: [lockNote(provider, m.name), ...notesFor(m)].filter((n): n is string => !!n),
      }));
      const error = providerErrors[provider];
      // An errored provider stays visible while searching for it by name.
      const providerHit = !q || providerLabel(provider).toLowerCase().includes(q) || provider.includes(q);
      if (rows.length || (error && providerHit)) out.push({ provider, error, rows });
    }
    return out;
    // eslint-disable-next-line react-hooks/exhaustive-deps -- lockNote reads locks/access, listed
  }, [groups, q, orphaned, value.provider, defaultLabel, providerErrors, locks, access]);

  const flat = useMemo(() => visible.flatMap((g) => g.rows), [visible]);
  const modelCount = data?.models?.length ?? 0;

  useEffect(() => setActive(0), [q, open]);
  useEffect(() => {
    listRef.current?.querySelector(`[data-idx="${active}"]`)?.scrollIntoView({ block: "nearest" });
  }, [active]);

  const selectedKey = value.model ? serialize(value.provider, value.model) : "";
  const selectedRow = flat.find((r) => r.key === selectedKey);
  const triggerLabel = isLoading
    ? "Loading models…"
    : value.model
      ? `${value.model}${value.provider ? ` · ${providerLabel(value.provider)}` : ""}${orphaned ? " (not available)" : ""}`
      : (selectedRow?.label ?? defaultLabel);

  function pick(r: Row) {
    onChange({ provider: r.provider, model: r.model });
    setOpen(false);
    setQuery("");
  }

  if (!isLoading && data && !data.enabled) {
    return (
      <button
        id={id}
        type="button"
        disabled
        className={cn(
          "w-full rounded-md border border-border bg-muted px-3 py-2 text-left text-sm text-muted-foreground",
          className,
        )}
      >
        Image generation is not configured on this server
      </button>
    );
  }

  let idx = -1;
  return (
    <Popover.Root open={open} onOpenChange={(o) => { setOpen(o); if (!o) setQuery(""); }}>
      <Popover.Trigger asChild>
        <button
          id={id}
          type="button"
          role="combobox"
          aria-expanded={open}
          aria-controls={`${id}-listbox`}
          disabled={disabled || isLoading}
          className={cn(
            "flex w-full items-center justify-between gap-2 rounded-md border border-border bg-background px-3 py-2 text-left text-sm disabled:opacity-50",
            className,
          )}
        >
          <span className="truncate">{triggerLabel}</span>
          <ChevronsUpDown className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
        </button>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          align="start"
          sideOffset={4}
          className="z-50 w-[var(--radix-popover-trigger-width)] min-w-[18rem] max-w-[28rem] rounded-md border border-border bg-popover text-popover-foreground shadow-md"
          onOpenAutoFocus={(e) => {
            e.preventDefault();
            (e.currentTarget as HTMLElement | null)?.querySelector("input")?.focus();
          }}
        >
          <div className="flex items-center gap-2 border-b border-border px-3">
            <Search className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
            <input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "ArrowDown") {
                  e.preventDefault();
                  setActive((a) => Math.min(a + 1, flat.length - 1));
                } else if (e.key === "ArrowUp") {
                  e.preventDefault();
                  setActive((a) => Math.max(a - 1, 0));
                } else if (e.key === "Enter") {
                  e.preventDefault();
                  if (flat[active]) pick(flat[active]);
                }
              }}
              placeholder={`Search ${modelCount} model${modelCount === 1 ? "" : "s"}…`}
              aria-label="Search image models"
              className="h-9 w-full bg-transparent text-sm outline-none placeholder:text-muted-foreground"
            />
          </div>
          <div ref={listRef} id={`${id}-listbox`} role="listbox" className="max-h-80 overflow-y-auto p-1">
            {visible.length === 0 && (
              <p className="px-2 py-6 text-center text-xs text-muted-foreground">No model matches “{query}”.</p>
            )}
            {visible.map((g) => (
              <div key={g.provider ?? "__top"} className="py-0.5">
                {g.provider && (
                  <p className="px-2 pb-0.5 pt-1.5 text-2xs font-semibold uppercase tracking-wide text-muted-foreground">
                    {providerLabel(g.provider)}
                  </p>
                )}
                {g.error && (
                  <p
                    className="mx-2 mb-1 flex items-start gap-1.5 rounded bg-orange-500/10 px-2 py-1 text-2xs text-orange-700 dark:text-orange-300"
                    title={g.error}
                  >
                    <AlertTriangle className="mt-px h-3 w-3 shrink-0" />
                    <span className="line-clamp-2">
                      Could not read this provider&apos;s model list{g.rows.length ? "; showing what is known" : ""}: {g.error}
                    </span>
                  </p>
                )}
                {g.rows.map((r) => {
                  idx += 1;
                  const i = idx;
                  const selected = r.key === selectedKey;
                  return (
                    <button
                      key={r.key || "__default"}
                      type="button"
                      role="option"
                      aria-selected={selected}
                      data-idx={i}
                      onMouseEnter={() => setActive(i)}
                      onClick={() => pick(r)}
                      className={cn(
                        "flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-sm",
                        i === active && "bg-accent text-accent-foreground",
                      )}
                    >
                      <Check className={cn("h-3.5 w-3.5 shrink-0", selected ? "opacity-100" : "opacity-0")} />
                      <span className="truncate">{r.label}</span>
                      {r.notes.length > 0 && (
                        <span className="ml-auto shrink-0 text-2xs text-muted-foreground">{r.notes.join(", ")}</span>
                      )}
                    </button>
                  );
                })}
              </div>
            ))}
          </div>
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
