/**
 * Where a customer gets an API key for each provider account, and what a key
 * looks like. Links open in a new tab. Checked 2026-12-04.
 */
export interface ProviderKeyInfo {
  account: string;
  url?: string;
  /** How a key starts, shown as a hint. Not every provider has one. */
  prefix?: string;
}

export const PROVIDER_KEYS: Record<string, ProviderKeyInfo> = {
  claude: { account: "Anthropic (Claude)", url: "https://platform.claude.com/settings/keys", prefix: "sk-ant-" },
  openai: { account: "OpenAI", url: "https://platform.openai.com/api-keys", prefix: "sk-" },
  gemini: { account: "Google (Gemini)", url: "https://aistudio.google.com/apikey", prefix: "AIza" },
  grok: { account: "xAI (Grok)", url: "https://console.x.ai/team/default/api-keys", prefix: "xai-" },
  flux: { account: "Black Forest Labs (FLUX)", url: "https://dashboard.bfl.ai" },
};

/** The account a model provider bills to (claude-art images bill to Anthropic). */
export function accountOf(provider: string): string {
  return provider === "claude-art" ? "claude" : provider;
}

/** JobShout's self-hosted models: no customer key, subscription (or the free allowance) only. */
export const SELF_HOSTED_PROVIDERS = ["ollama", "mflux"];

export function isSelfHosted(provider: string): boolean {
  return SELF_HOSTED_PROVIDERS.includes(provider.trim().toLowerCase());
}

/** Providers that run on JobShout's account only: no own-key option. */
export const NO_OWN_KEY_PROVIDERS = [...SELF_HOSTED_PROVIDERS, "bedrock"];

export function hasOwnKeyOption(provider: string): boolean {
  return !NO_OWN_KEY_PROVIDERS.includes(provider.trim().toLowerCase());
}

export function keyInfo(provider: string): ProviderKeyInfo {
  return PROVIDER_KEYS[accountOf(provider)] ?? { account: provider };
}
