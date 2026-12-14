/**
 * Every customer-facing line about AI models, limits and access, in one place.
 * Plain words, second person, no provider jargon or raw errors.
 */

export const ASK_AI = {
  title: "Ask AI",
  subtitle: "Ask anything. The answer opens in Chat.",
  placeholder: "Ask a question or describe what you need…",
  inputLabel: "Your question",
  modelLabel: "Model",
  defaultModel: "JobShout assistant (default)",
  defaultName: "the JobShout assistant",
  send: "Send",
  sending: "Sending…",
  manage: "Manage models & keys",
  imageHeading: "Image models",
  lockedNoKey: "needs your key",
  lockedPlan: (plan: string) => `in ${plan}`,
  inlineNoAccess: (model: string) =>
    `You don't have access to ${model} yet. Pick another model, or set up access in Models & keys.`,
  attach: "Attach a file",
  attachSoon: "Attachments are coming soon",
  suggestions: [
    "Summarise today's runs",
    "Create a task for an agent",
    "Which agents are idle?",
    "Draft a sprint plan",
  ],
  suggestionsLabel: "Suggestions",
  /** Same numbers as the sidebar's "used / limit". */
  quotaUsedUp: (used: number, limit: number, plan: string, date: string) =>
    `You've used ${used.toLocaleString()} of this month's ${limit.toLocaleString()} ${plan} credits. ${
      date ? `They reset on ${date}` : "They reset next month"
    } — or keep going now.`,
  /** Over the limit while limits are not enforced (preview): calls still run. */
  quotaOverNotEnforced: (used: number, limit: number, plan: string, date: string) =>
    `You've used ${used.toLocaleString()} of this month's ${limit.toLocaleString()} ${plan} credits. Limits aren't enforced during the preview, so you can keep chatting${
      date ? `; your credits reset on ${date}` : ""
    }.`,
  useOwnKey: "Use your own API key",
  upgradePlan: "Upgrade plan",
  loadingModels: "Loading models…",
  noModels: "No models are available right now.",
} as const;

export const ACCESS_DIALOG = {
  title: "How would you like to chat with AI?",
  description: (model: string) => `To use ${model}, choose one of these options.`,
  kept: "Your message is kept.",
  subscriptionTitle: "Get JobShout subscription",
  subscriptionTitleSubscribed: "I have a JobShout subscription",
  subscriptionBody: "All frontier models included, no keys to manage.",
  upgradeBody: (plan: string, model: string) => `Your plan doesn't include ${model}. ${plan} does.`,
  subscriptionCta: "Get JobShout subscription",
  upgradeCta: "Upgrade plan",
  selfHostedBody: (plan: string) => `${plan} covers JobShout's own AI models, at a lower price than the frontier plans.`,
  selfHostedNoKey:
    "JobShout's own models run on our servers, so there's no API key to add. To use your own key, pick a model from Anthropic, OpenAI, Google or xAI instead.",
  bedrockNoKey:
    "Claude on AWS Bedrock runs on JobShout's AWS account, so there's no API key to add. To use your own key, pick a Claude model from Anthropic instead.",
  freeUsedUp: (limit: number) => `You've used this month's ${limit} free credits.`,
  switchToSubscription: "Use my subscription",
  ownKeyTitle: "Use my own API key",
  ownKeyBody: (account: string) => `Use your ${account} account. You pay the provider directly.`,
  keyLabel: (account: string) => `${account} API key`,
  keyHint: (prefix: string) => `Keys start with "${prefix}".`,
  keyStored: "Stored encrypted. Only the last 4 characters are ever shown.",
  saveAndTest: "Save and test",
  testing: "Testing…",
  testConnection: "Test connection",
  keyWorks: "Connected.",
  successKey: (account: string) => `You're all set. Your ${account} key is working.`,
  successSubscription: "You're all set. Your JobShout subscription covers this model.",
  keySaved: (last4: string) => `Saved key ••••${last4}`,
  keyRejected: "The provider didn't accept this key. Check it and try again.",
  notAdmin: "Only an organization admin can change model access. Ask an admin to set this up.",
  getKey: "Get key",
  getKeyTooltip: (account: string) => `Opens ${account} in a new tab`,
  notNow: "Not now",
  close: "Close",
} as const;

/** Headline per normalized error code (server: internal/modelerr). */
export const CHAT_ACCESS = {
  modelLabel: "Model",
  freeAllowance: (used: number, limit: number) => `Free plan: ${used} of ${limit} credits used this month.`,
  note: "Choose a JobShout subscription or add your own API key to start chatting.",
  setUp: "Set up access",
} as const;

export const MODEL_ERROR_TITLE: Record<string, string> = {
  PLAN_LIMIT_REACHED: "You've reached this month's limit for this model",
  PROVIDER_QUOTA_EXCEEDED: "This model's usage limit is reached",
  RATE_LIMITED: "This model is busy right now",
  MODEL_UNAVAILABLE: "This model isn't available right now",
  CONTENT_BLOCKED: "The request was declined",
  SUBSCRIPTION_REQUIRED: "This model needs a JobShout subscription",
  PLAN_UPGRADE_REQUIRED: "This model needs a higher plan",
  OWN_KEY_MISSING: "Add your API key to use this model",
  OWN_KEY_INVALID: "Your API key was turned down",
  MODEL_ERROR: "Something went wrong with this model",
};

export const MODEL_ERROR = {
  ownQuota: "Your account with this provider is out of credit.",
  resetsOn: (date: string) => `It resets on ${date}.`,
  retryIn: (seconds: number) => `You can try again in about ${seconds} second${seconds === 1 ? "" : "s"}.`,
  continueWith: (model: string) => `Continue with ${model}`,
  alternativesLabel: "Try another model",
  noAlternatives: "No other model is available to you right now.",
  upgrade: "Upgrade plan",
  addKey: "Add your own key",
  retry: "Try again",
  switched: (model: string) => `Switched to ${model}. Resending your message…`,
  fallback: "Something went wrong. Please try again.",
} as const;

export const USAGE = {
  title: "This month's usage",
  subtitle: "Credits used on JobShout's keys, one per request. Your own keys aren't counted.",
  meter: (used: number, limit: number) => `${used.toLocaleString()} of ${limit.toLocaleString()}`,
  warn80: "You've used over 80% of this allowance.",
  warn95: "Almost used up. Consider another model or upgrading.",
  full: "Used up for this month.",
  resets: (date: string) => `Resets ${date}`,
  scope: (kind: string, provider: string, model: string) => {
    const who =
      provider === "*" ? "All providers" : provider === "ollama" || provider === "mflux"
          ? "JobShout (self-hosted)"
          : provider === "bedrock"
            ? "Claude on AWS Bedrock"
            : provider;
    const which = model === "*" ? "" : ` · ${model.replace(/\*/g, "")}`;
    return `${kind === "image" ? "Images" : "Text"} · ${who}${which}`;
  },
  none: "",
} as const;

export const BADGES = {
  yourKey: "Your key",
  included: "Included",
  free: "Free",
  locked: "Locked",
  internal: "Included (internal access)",
} as const;

export function formatResetDate(iso?: string): string {
  if (!iso) return "";
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? "" : d.toLocaleDateString(undefined, { day: "numeric", month: "long" });
}
