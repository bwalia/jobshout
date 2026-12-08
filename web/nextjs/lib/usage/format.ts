import type { UsageGroupBy } from "@/lib/api/usage";

// ── date ranges ────────────────────────────────────────────────────────────

export type RangePreset = "today" | "7d" | "30d" | "month" | "last_month" | "custom";

export const RANGE_PRESETS: { id: RangePreset; label: string }[] = [
  { id: "today", label: "Today" },
  { id: "7d", label: "Last 7 days" },
  { id: "30d", label: "Last 30 days" },
  { id: "month", label: "This month" },
  { id: "last_month", label: "Last month" },
  { id: "custom", label: "Custom range" },
];

export interface DateRange {
  preset: RangePreset;
  /** Inclusive local dates (YYYY-MM-DD), used by the custom inputs. */
  startDate: string;
  endDate: string;
}

function startOfDay(d: Date): Date {
  const x = new Date(d);
  x.setHours(0, 0, 0, 0);
  return x;
}

/** YYYY-MM-DD of a local date. */
export function isoDate(d: Date): string {
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, "0");
  const day = String(d.getDate()).padStart(2, "0");
  return `${y}-${m}-${day}`;
}

function parseLocalDate(s: string): Date | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(s);
  if (!m) return null;
  const d = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]));
  return Number.isNaN(d.getTime()) ? null : d;
}

/** The local start (inclusive) and end (exclusive) of a preset. */
export function presetBounds(preset: RangePreset, now = new Date()): { start: Date; end: Date } {
  const today = startOfDay(now);
  const tomorrow = new Date(today);
  tomorrow.setDate(tomorrow.getDate() + 1);
  switch (preset) {
    case "today":
      return { start: today, end: tomorrow };
    case "7d": {
      const s = new Date(today);
      s.setDate(s.getDate() - 6);
      return { start: s, end: tomorrow };
    }
    case "month":
      return { start: new Date(today.getFullYear(), today.getMonth(), 1), end: tomorrow };
    case "last_month":
      return {
        start: new Date(today.getFullYear(), today.getMonth() - 1, 1),
        end: new Date(today.getFullYear(), today.getMonth(), 1),
      };
    case "30d":
    case "custom":
    default: {
      const s = new Date(today);
      s.setDate(s.getDate() - 29);
      return { start: s, end: tomorrow };
    }
  }
}

export function rangeFromPreset(preset: RangePreset, now = new Date()): DateRange {
  const { start, end } = presetBounds(preset, now);
  const last = new Date(end);
  last.setDate(last.getDate() - 1);
  return { preset, startDate: isoDate(start), endDate: isoDate(last) };
}

/** The API's from (inclusive) and to (exclusive) instants for a range. */
export function rangeToQuery(r: DateRange): { from: string; to: string } {
  if (r.preset !== "custom") {
    const { start, end } = presetBounds(r.preset);
    return { from: start.toISOString(), to: end.toISOString() };
  }
  const s = parseLocalDate(r.startDate) ?? presetBounds("30d").start;
  const e = parseLocalDate(r.endDate) ?? new Date();
  const [a, b] = s <= e ? [s, e] : [e, s];
  const end = new Date(b);
  end.setDate(end.getDate() + 1);
  return { from: a.toISOString(), to: end.toISOString() };
}

/** Day buckets up to ~2 months, weeks up to ~6 months, then months. */
export function groupByFor(from: string, to: string): UsageGroupBy {
  const days = (Date.parse(to) - Date.parse(from)) / 86_400_000;
  if (days <= 62) return "day";
  if (days <= 190) return "week";
  return "month";
}

export function localTimeZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

// ── dates for people ────────────────────────────────────────────────────────

/** "Today, 2:15 PM", "Yesterday, 9:02 AM", "8 Dec 2026, 2:15 PM". */
export function friendlyDateTime(iso: string, now = new Date()): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const time = d.toLocaleTimeString("en-GB", { hour: "numeric", minute: "2-digit", hour12: true }).toUpperCase();
  const day = startOfDay(d).getTime();
  const today = startOfDay(now).getTime();
  if (day === today) return `Today, ${time}`;
  if (day === today - 86_400_000) return `Yesterday, ${time}`;
  const date = d.toLocaleDateString("en-GB", { day: "numeric", month: "short", year: "numeric" });
  return `${date}, ${time}`;
}

/** Axis label for a bucket start. */
export function bucketLabel(iso: string, groupBy: UsageGroupBy): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  if (groupBy === "month") return d.toLocaleDateString("en-GB", { month: "short", year: "numeric" });
  if (groupBy === "week") return `w/c ${d.toLocaleDateString("en-GB", { day: "numeric", month: "short" })}`;
  return d.toLocaleDateString("en-GB", { day: "numeric", month: "short" });
}

export function formatDuration(ms: number | null | undefined): string {
  if (ms == null || ms < 0) return "—";
  if (ms < 1000) return `${ms} ms`;
  const s = Math.round(ms / 1000);
  if (s < 60) return `${s} s`;
  const m = Math.floor(s / 60);
  const rest = s % 60;
  if (m < 60) return rest ? `${m} min ${rest} s` : `${m} min`;
  const h = Math.floor(m / 60);
  return `${h} h ${m % 60} min`;
}

// ── numbers ─────────────────────────────────────────────────────────────────

/** 950, 12.4K, 1.2M. */
export function compactNumber(n: number): string {
  if (!Number.isFinite(n)) return "0";
  if (Math.abs(n) < 1000) return n.toLocaleString("en-GB");
  // Spelled out rather than Intl's compact notation, whose suffix ("m" or
  // "M") depends on the browser's locale data.
  const units: [number, string][] = [[1e3, "K"], [1e6, "M"], [1e9, "B"]];
  let i = Math.abs(n) >= 1e9 ? 2 : Math.abs(n) >= 1e6 ? 1 : 0;
  let v = Math.round((n / units[i][0]) * 10) / 10;
  // 999,950 rounds to 1000K: show it as 1M.
  if (Math.abs(v) >= 1000 && i < units.length - 1) {
    i++;
    v = Math.round((n / units[i][0]) * 10) / 10;
  }
  return `${Number.isInteger(v) ? v.toFixed(0) : v.toFixed(1)}${units[i][1]}`;
}

/** "1.2M tokens", "4 min 30 s of video", "12 images". */
export function formatUsageAmount(m: {
  input_tokens: number;
  output_tokens: number;
  units: number;
  unit_type?: string;
  model_type: string;
}): string {
  const tokens = (m.input_tokens ?? 0) + (m.output_tokens ?? 0);
  if (tokens > 0) return `${compactNumber(tokens)} tokens`;
  return formatUnits(m.units, m.unit_type, m.model_type);
}

export function formatUnits(units: number | null | undefined, unitType?: string, modelType?: string): string {
  if (!units) return "—";
  const t = (unitType ?? "").toLowerCase();
  if (t.startsWith("second")) {
    const text = formatDuration(units * 1000);
    return modelType === "video" ? `${text} of video` : modelType === "audio" ? `${text} of audio` : text;
  }
  const n = Number.isInteger(units) ? units.toLocaleString("en-GB") : units.toLocaleString("en-GB", { maximumFractionDigits: 2 });
  if (!t) return n;
  const plural = units === 1 ? t.replace(/s$/, "") : t.endsWith("s") ? t : `${t}s`;
  return `${n} ${plural}`;
}

/** Change against the previous period, or null when there is nothing to compare with. */
export function percentChange(current: number, previous: number | null | undefined): number | null {
  if (previous == null || previous === 0) return null;
  return ((current - previous) / previous) * 100;
}

// ── names ───────────────────────────────────────────────────────────────────

const PROVIDERS: Record<string, string> = {
  openai: "OpenAI",
  claude: "Anthropic",
  anthropic: "Anthropic",
  bedrock: "AWS Bedrock",
  gemini: "Google",
  google: "Google",
  grok: "xAI",
  mistral: "Mistral",
  ollama: "Self-hosted",
  mflux: "Self-hosted",
  workstation: "Self-hosted",
  flux: "Black Forest Labs",
  midjourney: "Midjourney",
};

export function providerLabel(p: string): string {
  return PROVIDERS[p.toLowerCase()] ?? (p ? p.charAt(0).toUpperCase() + p.slice(1) : "Unknown");
}

const SELF_HOSTED = new Set(["ollama", "mflux", "workstation"]);

export function isSelfHostedProvider(p: string): boolean {
  return SELF_HOSTED.has(p.toLowerCase());
}

function titleWord(w: string): string {
  if (/^\d/.test(w)) return w;
  if (w.length <= 3 && /^(gpt|tts|stt)$/i.test(w)) return w.toUpperCase();
  return w.charAt(0).toUpperCase() + w.slice(1);
}

/**
 * Friendly model names: gpt-5.4-mini → "GPT-5.4 mini", claude-sonnet-5-5 →
 * "Claude Sonnet 5.5", gemini-3-flash-preview → "Gemini 3 Flash Preview",
 * eu.anthropic.claude-haiku-4-5-20251001-v1:0 → "Claude Haiku 4.5". Anything
 * else (Ollama tags) is shown as it is.
 */
export function modelLabel(model: string, provider = ""): string {
  const raw = (model ?? "").trim();
  if (!raw) return "Unknown model";
  let m = raw.toLowerCase().replace(/^models\//, "");

  const gpt = /^gpt-([\d.o]+)(?:-(.+))?$/.exec(m);
  if (gpt) {
    const variant = gpt[2] ? ` ${gpt[2].replace(/-/g, " ")}` : "";
    return `GPT-${gpt[1]}${variant}`;
  }
  if (m.startsWith("gpt-image")) return raw.replace(/^gpt-image-/i, "GPT Image ");
  if (m.startsWith("text-embedding")) return raw;

  m = m.replace(/^(eu|us|apac|global)\./, "").replace(/^anthropic\./, "").replace(/-v\d+(:\d+)?$/, "");
  const claude = /^claude-([a-z]+)-(\d+)-(\d+)(?:-\d{8})?$/.exec(m);
  if (claude) return `Claude ${titleWord(claude[1])} ${claude[2]}.${claude[3]}`;
  const claudeOld = /^claude-(\d+)-(\d+)-([a-z]+)/.exec(m);
  if (claudeOld) return `Claude ${claudeOld[1]}.${claudeOld[2]} ${titleWord(claudeOld[3])}`;
  const claudeOne = /^claude-([a-z]+)-(\d+)(?:-\d{8})?$/.exec(m);
  if (claudeOne) return `Claude ${titleWord(claudeOne[1])} ${claudeOne[2]}`;

  if (m.startsWith("gemini-") || m.startsWith("grok-") || m.startsWith("mistral-") || m.startsWith("flux-")) {
    return m
      .split("-")
      .map(titleWord)
      .join(" ")
      .replace(/^Flux/, "FLUX");
  }
  if (isSelfHostedProvider(provider)) return `${raw} (self-hosted)`;
  return raw;
}

const MODEL_TYPES: Record<string, string> = {
  text: "Text",
  image: "Image",
  video: "Video",
  audio: "Voice",
  "speech-to-text": "Speech to text",
  embedding: "Embedding",
};

export function modelTypeLabel(t: string): string {
  return MODEL_TYPES[t] ?? (t ? t.charAt(0).toUpperCase() + t.slice(1) : "Text");
}

/** "video_producer" → "Video producer"; already-friendly names pass through. */
export function friendlyLabel(s: string): string {
  if (!s) return "";
  if (!/[_]/.test(s) && /[A-Z ]/.test(s)) return s;
  const t = s.replace(/_/g, " ").trim();
  return t.charAt(0).toUpperCase() + t.slice(1);
}

export const COST_SOURCE_LABEL: Record<string, string> = {
  calculated: "Calculated from the price list",
  provider: "Reported by the provider",
  self_hosted: "Self-hosted · no provider bill",
  missing: "Price missing",
  estimated: "Estimated (priced later)",
};
