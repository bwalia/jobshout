import type { AvailableModel } from "@/lib/types/llm-provider";
import { isSelfHostedProvider, modelLabel } from "@/lib/usage/format";

/**
 * Whether a model belongs in a chat model picker: it can chat (not an
 * embedder), isn't one of the platform's own tags (internal), and isn't a
 * raw registry path such as hf.co/…/model-GGUF:Q4_K_M.
 */
export function isChatModel(m: AvailableModel): boolean {
  if (m.internal) return false;
  if (m.name.includes("/")) return false;
  const caps = m.capabilities ?? [];
  if (caps.includes("embedding") && !caps.includes("completion")) return false;
  return caps.length === 0 || caps.includes("completion");
}

function word(w: string): string {
  if (/^\d+(\.\d+)?[bmk]$/i.test(w)) return w.toUpperCase();
  return w.charAt(0).toUpperCase() + w.slice(1);
}

/**
 * The name people see in a picker: "Claude Opus 5.5", "GPT-5.5", and for
 * self-hosted tags qwen3-coder:30b → "Qwen3 Coder 30B" (the group already
 * says self-hosted). The model id stays in the option's tooltip.
 */
export function chatModelLabel(provider: string, model: string): string {
  if (!isSelfHostedProvider(provider)) return modelLabel(model, provider);
  const [base, tag = ""] = model.split(":");
  const words = base.split(/[-_]/).filter(Boolean).map(word);
  if (tag && tag !== "latest") words.push(...tag.split(/[-_]/).filter(Boolean).map(word));
  return words.join(" ");
}
