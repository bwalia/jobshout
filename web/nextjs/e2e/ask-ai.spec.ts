import { test, expect, type Page, type Route } from "@playwright/test";

/**
 * Ask AI, the access pop-up, limit messages and one-click alternatives.
 * Every API call is answered from fixtures (no backend), so these check the
 * UI's behaviour, not a server's data.
 */

const SESSION = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee";

type Decision = { allowed: boolean; reason?: string; required_plan?: string; access_type: string; key_source?: string };

interface World {
  decisions: Record<string, Decision>;
  enforcement: "off" | "log" | "on";
  streamBodies: Record<string, unknown>[];
  /** What the next chat turns answer: an error code, or "ok". */
  turns: string[];
  alternatives: { provider: string; model: string; kind: string; key_source: string }[];
  keySaved: boolean;
}

const MODELS = {
  auto: { available: false, label: "Auto" },
  providers: [
    { provider: "claude", is_default: false, source: "static", models: [m("claude-opus-5-5"), m("claude-sonnet-5-5")] },
    { provider: "openai", is_default: false, source: "static", models: [m("gpt-5.5")] },
    { provider: "ollama", is_default: true, source: "discovered", models: [m("qwen3-coder:30b")] },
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

async function mockApi(page: Page, w: World) {
  const json = (r: Route, body: unknown, status = 200) => r.fulfill({ status, json: body });
  // Fallback first: later routes win.
  await page.route("**/api/v1/**", (r) =>
    json(r, r.request().method() === "GET" ? { data: [], total: 0, page: 1, per_page: 20, total_pages: 0 } : {})
  );
  await page.route("**/api/v1/metrics/task-completion**", (r) => json(r, []));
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
      subscription: null,
      plans: [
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

function world(over: Partial<World> = {}): World {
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

async function openDashboard(page: Page, w: World) {
  await mockApi(page, w);
  await page.addInitScript(() => {
    localStorage.setItem("access_token", "fixture-token");
  });
  await page.goto("/panel/dashboard");
  await expect(page.getByTestId("ask-ai")).toBeVisible();
}

async function pick(page: Page, provider: string, model: string) {
  await page.getByLabel("Model", { exact: true }).selectOption(`${provider}\u0000${model}`);
}

test.describe("Ask AI", () => {
  test("lists models grouped by provider, with a manage link", async ({ page }) => {
    const w = world();
    await openDashboard(page, w);
    const select = page.getByLabel("Model", { exact: true });
    await expect(select.locator("optgroup")).toHaveCount(3);
    await expect(select.locator('optgroup[label="Anthropic · Claude"] option')).toHaveCount(2);
    await expect(select.locator("option", { hasText: "Locked · claude-opus-5-5" })).toHaveCount(1);
    await expect(page.getByRole("link", { name: "Manage models & keys" })).toHaveAttribute("href", "/panel/llm-providers");
  });

  test("a model with access sends straight to Chat on that model, no pop-up", async ({ page }) => {
    const w = world({ turns: ["ok"] });
    await openDashboard(page, w);
    await page.getByLabel("Your question").fill("What is a sprint?");
    await pick(page, "openai", "gpt-5.5");
    await page.getByRole("button", { name: "Send" }).click();
    await expect(page).toHaveURL(/\/chat/);
    await expect(page.getByText("Here is your answer.").first()).toBeVisible();
    expect(w.streamBodies[0]).toMatchObject({ content: "What is a sprint?", provider: "openai", model: "gpt-5.5" });
    await expect(page.getByTestId("access-dialog")).toHaveCount(0);
  });

  test("remembers the last model used", async ({ page }) => {
    const w = world();
    await openDashboard(page, w);
    await pick(page, "openai", "gpt-5.5");
    await page.reload();
    await expect(page.getByLabel("Model", { exact: true })).toHaveValue("openai\u0000gpt-5.5");
  });

  test("pop-up only without access, keeps the text, once per session", async ({ page }) => {
    const w = world();
    await openDashboard(page, w);
    await page.getByLabel("Your question").fill("Summarise my week");
    await pick(page, "claude", "claude-opus-5-5");
    await page.getByRole("button", { name: "Send" }).click();

    const dialog = page.getByTestId("access-dialog");
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole("heading", { name: "Unlock claude-opus-5-5" })).toBeVisible();
    await expect(dialog.getByText("Get a JobShout subscription")).toBeVisible();
    await expect(dialog.getByText("Use my own API key")).toBeVisible();
    // ESC closes; the typed text is still there.
    await page.keyboard.press("Escape");
    await expect(dialog).toHaveCount(0);
    await expect(page.getByLabel("Your question")).toHaveValue("Summarise my week");

    // Second time this session: an inline note, not the pop-up.
    await page.getByRole("button", { name: "Send" }).click();
    await expect(page.getByRole("status").filter({ hasText: "You don't have access to claude-opus-5-5 yet" })).toBeVisible();
    await expect(dialog).toHaveCount(0);
    expect(w.streamBodies).toHaveLength(0);
  });

  test("adding a working key unlocks and sends the kept message", async ({ page }) => {
    const w = world({ turns: ["ok"] });
    await openDashboard(page, w);
    await page.getByLabel("Your question").fill("Draft a release note");
    await pick(page, "claude", "claude-opus-5-5");
    await page.getByRole("button", { name: "Send" }).click();
    const dialog = page.getByTestId("access-dialog");
    await dialog.getByLabel("Anthropic (Claude) API key").fill(["sk", "ant", "fixture", "wxyz"].join("-"));
    await dialog.getByRole("button", { name: "Save and test" }).click();
    await expect(page).toHaveURL(/\/chat/);
    await expect.poll(() => w.streamBodies.length).toBe(1);
    expect(w.streamBodies[0]).toMatchObject({ content: "Draft a release note", provider: "claude", model: "claude-opus-5-5" });
  });

  test("Get key link opens the provider in a new tab safely", async ({ page }) => {
    const w = world();
    await openDashboard(page, w);
    await pick(page, "claude", "claude-opus-5-5");
    const link = page.getByTestId("get-key-claude");
    await expect(link).toHaveAttribute("href", "https://platform.claude.com/settings/keys");
    await expect(link).toHaveAttribute("target", "_blank");
    await expect(link).toHaveAttribute("rel", "noopener noreferrer");
    await link.hover();
    await expect(page.getByRole("tooltip")).toContainText('Keys start with "sk-ant-"');
  });

  test("bottom sheet on a phone", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const w = world();
    await openDashboard(page, w);
    await page.getByLabel("Your question").fill("Hi");
    await pick(page, "claude", "claude-opus-5-5");
    await page.getByRole("button", { name: "Send" }).click();
    const box = await page.getByTestId("access-dialog").boundingBox();
    expect(box).not.toBeNull();
    expect(Math.round(box!.y + box!.height)).toBe(844);
    expect(Math.round(box!.width)).toBe(390);
  });
});

test.describe("Limit messages and alternatives", () => {
  for (const [code, title] of [
    ["PLAN_LIMIT_REACHED", "You've reached this month's limit for this model"],
    ["PROVIDER_QUOTA_EXCEEDED", "This model's usage limit is reached"],
    ["RATE_LIMITED", "This model is busy right now"],
    ["MODEL_UNAVAILABLE", "This model isn't available right now"],
  ] as const) {
    test(`${code}: plain message, never a raw error`, async ({ page }) => {
      const w = world({ turns: [code] });
      await openDashboard(page, w);
      await page.getByLabel("Your question").fill("Hello");
      await pick(page, "openai", "gpt-5.5");
      await page.getByRole("button", { name: "Send" }).click();
      const notice = page.getByTestId("model-error");
      await expect(notice).toBeVisible();
      await expect(notice).toHaveAttribute("data-code", code);
      await expect(notice).toContainText(title);
      if (code === "PLAN_LIMIT_REACHED") await expect(notice).toContainText("It resets on");
      if (code === "RATE_LIMITED") await expect(notice).toContainText("about 7 seconds");
      if (code === "PROVIDER_QUOTA_EXCEEDED") await expect(notice).toContainText("Your account with this provider is out of credit");
      const body = await page.locator("body").innerText();
      expect(body).not.toMatch(/rate_limit_error|insufficient_quota|HTTP \d{3}|status \d{3}/i);
      await expect(notice.getByTestId("continue-with")).toHaveCount(3);
    });
  }

  test("one click switches the model and resends the message", async ({ page }) => {
    const w = world({ turns: ["PLAN_LIMIT_REACHED", "ok"] });
    await openDashboard(page, w);
    await page.getByLabel("Your question").fill("Plan my sprint");
    await pick(page, "openai", "gpt-5.5");
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("button", { name: "Continue with Claude · claude-sonnet-5-5" }).click();
    await expect.poll(() => w.streamBodies.length).toBe(2);
    expect(w.streamBodies[1]).toMatchObject({ content: "Plan my sprint", provider: "claude", model: "claude-sonnet-5-5" });
    await expect(page.getByText("Here is your answer.").first()).toBeVisible();
    await expect(page.getByTestId("model-error")).toHaveCount(0);
  });

  test("no alternatives: offers upgrade or adding a key", async ({ page }) => {
    const w = world({ turns: ["PLAN_LIMIT_REACHED"], alternatives: [] });
    await openDashboard(page, w);
    await page.getByLabel("Your question").fill("Hello");
    await pick(page, "openai", "gpt-5.5");
    await page.getByRole("button", { name: "Send" }).click();
    const notice = page.getByTestId("model-error");
    await expect(notice).toContainText("No other model is available to you right now.");
    await expect(notice.getByRole("link", { name: "Upgrade plan" })).toBeVisible();
    await expect(notice.getByRole("link", { name: "Add your own key" })).toBeVisible();
  });

  test("usage warning from 80%", async ({ page }) => {
    const w = world();
    await openDashboard(page, w);
    await pick(page, "openai", "gpt-5.5");
    await expect(page.getByTestId("ask-ai").getByText("You've used over 80% of this allowance.")).toBeVisible();
  });
});
