import type { AgentStep, PriceView } from "@/lib/api/agent-cost";
import { formatMoney, type Currency } from "@/lib/money";
import { modelLabel, providerLabel } from "@/lib/usage/format";

/** About 1.33 tokens make a word of English. */
const TOKENS_PER_WORD = 4 / 3;

/**
 * A model's name for people: "GPT-5.4 mini", "Claude Sonnet 5.5". Workstation
 * models lose their repository prefix ("dgrauet/ltx-2.3-mlx-q8" → "LTX-2.3",
 * "mlx-community/Kokoro-82M-bf16" → "Kokoro").
 */
export function friendlyModel(model: string, provider = "", service = ""): string {
  if (service) return service;
  const raw = (model ?? "").trim();
  if (!raw) return provider ? providerLabel(provider) : "Not set";
  const base = raw.includes("/") ? raw.slice(raw.lastIndexOf("/") + 1) : raw;
  const ltx = /^ltx-?(\d+(?:\.\d+)?)/i.exec(base);
  if (ltx) return `LTX-${ltx[1]}`;
  if (/^kokoro/i.test(base)) return "Kokoro";
  if (/^z-image-turbo/i.test(base)) return "Z-Image Turbo";
  if (provider === "workstation") return base;
  return modelLabel(raw, provider);
}

/** "GPT-5.4 mini · OpenAI", "Kokoro · Self-hosted", "Strix". */
export function modelWithProvider(model: string, provider: string, service = ""): string {
  if (service) return service;
  const name = friendlyModel(model, provider);
  return provider ? `${name} · ${providerLabel(provider)}` : name;
}

/**
 * What a step's model costs, in words a person can weigh:
 * "about £0.0080 per 1,000 words", "£0.03 per picture",
 * "£0.40 per 10 seconds of video". Null when there's nothing to say.
 */
export function priceInWords(
  price: PriceView | undefined,
  kind: string,
  currency: Currency,
  fx: number,
  opts: { service?: string; showCost?: boolean } = {}
): string {
  if (opts.service) return "Runs in its own service · not charged here";
  if (!price || !price.known) return "Price not available yet";
  if (price.self_hosted) return "Free · runs on JobShout's own hardware";
  if (opts.showCost === false) return "Priced by your plan";
  const conv = (usd: number) => (currency === "GBP" ? usd * fx : usd);
  if (kind === "text" || kind === "embedding") {
    const out = price.output_per_m ?? price.input_per_m;
    if (out == null) return "Price not available yet";
    const per1000Words = conv((out * 1000 * TOKENS_PER_WORD) / 1e6);
    return `about ${formatMoney(per1000Words, currency)} per 1,000 words`;
  }
  if (price.unit_price != null) {
    const unit = price.unit_type;
    if (unit === "second") return `${formatMoney(conv(price.unit_price * 10), currency)} per 10 seconds of video`;
    if (unit === "image") return `${formatMoney(conv(price.unit_price), currency)} per picture`;
    if (unit === "character") return `${formatMoney(conv(price.unit_price * 1000), currency)} per 1,000 characters`;
    return `${formatMoney(conv(price.unit_price), currency)} per ${unit || "use"}`;
  }
  if (price.output_per_m != null) {
    return `${formatMoney(conv(price.output_per_m), currency)} per 1M output tokens`;
  }
  return "Price not available yet";
}

/** "≈ 1,240 tokens", "10 pictures", "60 seconds", "900 characters". */
export function unitsInWords(units: number, unitType: string): string {
  const n = Math.round(units);
  const num = n.toLocaleString("en-GB");
  switch (unitType) {
    case "token":
      return `≈ ${num} tokens`;
    case "image":
      return `${num} picture${n === 1 ? "" : "s"}`;
    case "second":
      return `${num} second${n === 1 ? "" : "s"}`;
    case "character":
      return `${num} characters`;
    case "":
      return "";
    default:
      return `${num} ${unitType}${n === 1 ? "" : "s"}`;
  }
}

/** What a finished call used, for the receipt. */
export function usedInWords(m: { input_tokens: number; output_tokens: number; units: number; unit_type?: string; calls: number }): string {
  const tokens = (m.input_tokens ?? 0) + (m.output_tokens ?? 0);
  if (tokens > 0) return `${tokens.toLocaleString("en-GB")} tokens`;
  if (m.units > 0) return unitsInWords(m.units, m.unit_type || "");
  return `${m.calls} call${m.calls === 1 ? "" : "s"}`;
}

/** "Script: GPT-5.4 mini · Voice: Kokoro · Video: LTX-2.3" */
export function stepsSummary(steps: AgentStep[]): string {
  return steps
    .filter((s) => !s.off)
    .map((s) => `${s.label}: ${friendlyModel(s.model, s.provider, s.service)}`)
    .join(" · ");
}

/** "£0.45", or "£0.30 – £0.60" when the range is wide. */
export function rangeInWords(low: number | null, high: number | null, currency: Currency): string | null {
  if (low == null || high == null) return null;
  if (high <= 0) return null;
  if (high - low < 0.005 || (low > 0 && high / low < 1.15)) return null;
  return `${formatMoney(low, currency)} – ${formatMoney(high, currency)}`;
}

/** "4.3 credits" */
export function creditsInWords(c: number | null | undefined): string | null {
  if (c == null) return null;
  const v = Math.round(c * 10) / 10;
  return `${v.toLocaleString("en-GB")} credit${v === 1 ? "" : "s"}`;
}

/** A provider's mark: initials and a colour, so chips read at a glance. */
export const PROVIDER_MARK: Record<string, { text: string; className: string }> = {
  openai: { text: "AI", className: "bg-emerald-600 text-white" },
  claude: { text: "A", className: "bg-[#d97757] text-white" },
  anthropic: { text: "A", className: "bg-[#d97757] text-white" },
  bedrock: { text: "aws", className: "bg-[#232f3e] text-[#ff9900]" },
  gemini: { text: "G", className: "bg-sky-600 text-white" },
  grok: { text: "x", className: "bg-neutral-900 text-white dark:bg-neutral-100 dark:text-neutral-900" },
  mistral: { text: "M", className: "bg-orange-500 text-white" },
  flux: { text: "BF", className: "bg-neutral-800 text-white" },
  midjourney: { text: "MJ", className: "bg-indigo-600 text-white" },
  ollama: { text: "JS", className: "bg-primary text-primary-foreground" },
  mflux: { text: "JS", className: "bg-primary text-primary-foreground" },
  workstation: { text: "JS", className: "bg-primary text-primary-foreground" },
};
