import { expect, type Page, type Route } from "@playwright/test";

/**
 * Fixtures for the model-access UI (Ask AI, chat access pop-up, limit
 * messages). Every API call is answered here, so no backend is needed. These
 * are test fixtures, not real data.
 */

export const SESSION = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee";

type Decision = {
  allowed: boolean;
  reason?: string;
  required_plan?: string;
  access_type: string;
  key_source?: string;
  limit?: number;
  used?: number;
  free_allowance?: boolean;
};

export interface World {
  decisions: Record<string, Decision>;
  enforcement: "off" | "log" | "on";
  streamBodies: Record<string, unknown>[];
  /** What the next chat turns answer: an error code, or "ok". */
  turns: string[];
  alternatives: { provider: string; model: string; kind: string; key_source: string }[];
  keySaved: boolean;
  subscription?: { plan_code: string; status: string; source: string; active: boolean } | null;
}

const MODELS = {
  auto: { available: false, label: "Auto" },
  providers: [
    { provider: "claude", is_default: false, source: "static", models: [m("claude-opus-5-5"), m("claude-sonnet-5-5")] },
    { provider: "openai", is_default: false, source: "static", models: [m("gpt-5.5")] },
    { provider: "bedrock", is_default: false, source: "configured", models: [m("eu.anthropic.claude-haiku-4-5-20251001-v1:0")] },
    {
      provider: "ollama",
      is_default: true,
      source: "discovered",
      // Only the first is a chat model: an embedder, an agent's own tag and
      // a raw registry path must not reach a chat picker.
      models: [
        m("qwen3-coder:30b"),
        { ...m("nomic-embed-text:latest"), capabilities: ["embedding"] },
        { ...m("careerops:32k"), internal: true },
        m("hf.co/unsloth/Some-Model-GGUF:Q4_K_M"),
      ],
    },
  ],
};

function m(name: string) {
  return { name, context_tokens: 200000, parameter_size: "", capabilities: ["completion"], supports_tools: true, supports_vision: false };
}

const ERRORS: Record<string, { message: string } & Record<string, unknown>> = {
  PLAN_LIMIT_REACHED: { message: "This month's use of this model in your plan is used up. It resets on 1 January.", reset_at: "2027-01-01T00:00:00Z", limit: 300, used: 300 },
  PROVIDER_QUOTA_EXCEEDED: { message: "Your account with this provider has run out of credit. Add credit with the provider, or pick another model.", own_key: true },
  RATE_LIMITED: { message: "This model is busy right now. Try again in a moment, or pick another model.", retry_after_seconds: 7 },
  MODEL_UNAVAILABLE: { message: "This model isn't available right now." },
};

function sse(events: object[]): string {
  return events.map((e) => `event: ${(e as { type: string }).type}\ndata: ${JSON.stringify(e)}\n\n`).join("");
}

export async function mockApi(page: Page, w: World) {
  const json = (r: Route, body: unknown, status = 200) => r.fulfill({ status, json: body });
  // Fallback first: later routes win.
  await page.route("**/api/v1/**", (r) =>
    json(r, r.request().method() === "GET" ? { data: [], total: 0, page: 1, per_page: 20, total_pages: 0 } : {})
  );
  await page.route("**/api/v1/metrics/task-completion**", (r) => json(r, []));
  // Launch schemas are a plain list (GET /agent-schemas).
  await page.route(/\/api\/v1\/agent-schemas(\?|$)/, (r) => json(r, []));
  // The Jobs list (menu count, toasts) always carries counts.
  await page.route(/\/api\/v1\/jobs(\?|$)/, (r) =>
    json(r, { data: [], total: 0, counts: { running: 0, pending: 0, paused: 0, completed: 0, failed: 0, stopped: 0 } })
  );
  await page.route("**/api/v1/agents/board**", (r) => json(r, []));
  await page.route("**/api/v1/metrics/summary**", (r) =>
    json(r, { total_tasks: 0, tasks_completed: 0, total_projects: 0, total_agents: 0, active_agents: 0 })
  );
  await page.route("**/api/v1/auth/me", (r) =>
    json(r, { id: "u1", email: "tester@example.test", full_name: "Test User", org_id: "o1", role: "admin" })
  );
  await page.route("**/api/v1/llm-providers/models**", (r) => json(r, MODELS));
  await page.route("**/api/v1/model-access", (r) =>
    json(r, {
      enforcement: w.enforcement,
      is_platform_admin: false,
      internal_org: false,
      subscription: w.subscription ?? null,
      plans: [
        { code: "basic", name: "JobShout Basic", rank: 5, description: "" },
        { code: "pro", name: "JobShout Pro", rank: 10, description: "" },
        { code: "pro_plus", name: "JobShout Pro Plus", rank: 20, description: "" },
      ],
      providers: [
        { provider: "claude", access_mode: "own_key", has_key: w.keySaved, key_last4: w.keySaved ? "wxyz" : undefined },
        { provider: "openai", access_mode: "platform_subscription", has_key: false },
      ],
      rules: [],
      billing: { checkout_enabled: false, portal_enabled: false },
    })
  );
  await page.route("**/api/v1/model-access/check", async (r) => {
    const { items } = r.request().postDataJSON() as { items: { kind: string; provider: string; model: string }[] };
    json(r, {
      results: items.map((i) => ({
        ...i,
        decision: w.decisions[`${i.provider}/${i.model}`] ?? { allowed: true, access_type: "free", key_source: "platform" },
      })),
    });
  });
  await page.route("**/api/v1/model-access/usage", (r) =>
    json(r, { meters: [{ kind: "text", provider: "openai", model: "*", limit: 1000, used: 850, reset_at: "2027-01-01T00:00:00Z" }] })
  );
  await page.route("**/api/v1/model-access/providers/*/mode", (r) => json(r, {}));
  await page.route("**/api/v1/model-access/providers/*/key", (r) => {
    w.keySaved = true;
    return json(r, {});
  });
  await page.route("**/api/v1/model-access/providers/*/test", (r) => {
    // The key works: the model is unlocked from now on.
    w.decisions["claude/claude-opus-5-5"] = { allowed: true, access_type: "subscription", key_source: "customer" };
    return json(r, { ok: true, key_status: "valid" });
  });
  await page.route("**/api/v1/models/available-alternatives**", (r) => json(r, { alternatives: w.alternatives }));
  await page.route("**/api/v1/chat/sessions", (r) =>
    r.request().method() === "POST"
      ? json(r, { id: SESSION, title: "", created_at: new Date().toISOString(), updated_at: new Date().toISOString() })
      : json(r, { data: [], total: 0, page: 1, per_page: 20, total_pages: 0 })
  );
  await page.route(`**/api/v1/chat/sessions/${SESSION}/messages**`, (r) => {
    if (r.request().method() !== "POST") return json(r, []);
    const body = r.request().postDataJSON() as Record<string, unknown>;
    w.streamBodies.push(body);
    const outcome = w.turns.shift() ?? "ok";
    const model = (body.model as string) || "qwen3-coder:30b";
    const provider = (body.provider as string) || "ollama";
    const events: object[] = [{ type: "model", model, provider }];
    if (outcome === "ok") {
      events.push({ type: "token", token: "Here is your answer." });
      events.push({ type: "done", response: { message: "Here is your answer.", actions: [] } });
    } else {
      // A raw provider error must never reach the screen: only the code and message do.
      const me = { code: outcome, provider, model, suggest_alternatives: true, ...ERRORS[outcome] } as { message?: string };
      events.push({ type: "error", error: me.message, model_error: me });
    }
    return r.fulfill({ status: 200, headers: { "Content-Type": "text/event-stream" }, body: sse(events) });
  });
}

export function world(over: Partial<World> = {}): World {
  return {
    decisions: {
      "claude/claude-opus-5-5": { allowed: false, reason: "OWN_KEY_MISSING", access_type: "subscription" },
    },
    enforcement: "log",
    streamBodies: [],
    turns: [],
    alternatives: [
      { provider: "openai", model: "gpt-5.5", kind: "text", key_source: "platform" },
      { provider: "claude", model: "claude-sonnet-5-5", kind: "text", key_source: "customer" },
      { provider: "ollama", model: "qwen3-coder:30b", kind: "text", key_source: "platform" },
    ],
    keySaved: false,
    ...over,
  };
}

export async function signIn(page: Page, w: World, init?: () => void) {
  await mockApi(page, w);
  await page.addInitScript(() => {
    localStorage.setItem("access_token", "fixture-token");
  });
  if (init) await page.addInitScript(init);
}

export { expect };
