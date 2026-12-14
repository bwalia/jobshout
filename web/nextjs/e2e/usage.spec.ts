import { test, expect, type Page, type Route } from "@playwright/test";
import { signIn, world } from "./model-access-fixtures";

/**
 * The Usage dashboard. Every API call is answered from fixtures (no backend),
 * so these check the UI's behaviour, not a server's data.
 */

const EVENT_ID = "11111111-2222-3333-4444-555555555555";
const TASK_ID = "99999999-8888-7777-6666-555555555555";

const money = (usd: number, gbp: number) => ({ usd, gbp });

const CONTEXT = {
  is_admin: false,
  is_platform_admin: false,
  show_cost: true,
  fx_usd_gbp: 0.79,
  fx_updated_at: "2026-12-08T00:00:00Z",
  features: ["Tasks", "Video Producer"],
  default_scope: "me",
};

const SUMMARY = {
  from: "2026-11-09T00:00:00Z",
  to: "2026-12-09T00:00:00Z",
  total_actions: 42,
  videos_generated: 3,
  agent_runs: 12,
  tasks_run: 9,
  failed_actions: 2,
  ai_calls: 88,
  ai_cost: money(12.5, 9.87),
  unpriced_calls: 0,
  most_used_model: { provider: "openai", model: "gpt-5.4-mini", calls: 60, cost: money(2.1, 1.66) },
  most_expensive_model: { provider: "claude", model: "claude-sonnet-5-5", calls: 20, cost: money(9.4, 7.43) },
  by_feature: [
    { feature: "Video Producer", actions: 30, failed: 1, cost: money(10, 7.9) },
    { feature: "Tasks", actions: 12, failed: 1, cost: money(2.5, 1.97) },
  ],
  previous: { total_actions: 28, videos_generated: 3, agent_runs: 6, tasks_run: 0, ai_cost: money(10, 7.9) },
};

const EVENT = {
  id: EVENT_ID,
  created_at: new Date().toISOString(),
  feature: "Video Producer",
  action: "agent_run",
  description: "Ran “Summer Hiring Promo”",
  agent_name: "Video Producer",
  resource_type: "task",
  resource_id: TASK_ID,
  resource_name: "Summer Hiring Promo",
  link: `/panel/tasks?task=${TASK_ID}`,
  task_id: TASK_ID,
  status: "success",
  duration_ms: 95_000,
  source: "web",
  models: ["gpt-5.4-mini", "ltx-2"],
  ai_calls: 2,
  cost: money(0.0031, 0.0024),
  cost_unknown: false,
};

const DETAIL = {
  ...EVENT,
  calls: [
    {
      id: "c1",
      created_at: EVENT.created_at,
      provider: "openai",
      model: "gpt-5.4-mini",
      model_type: "text",
      stage: "video_script",
      input_tokens: 2000,
      output_tokens: 500,
      cached_tokens: 1000,
      units: null,
      cost: money(0.0031, 0.0024),
      cost_source: "calculated",
      input_price_per_m: 0.75,
      output_price_per_m: 4.5,
      status: "success",
      latency_ms: 1200,
      key_source: "platform",
    },
    {
      id: "c2",
      created_at: EVENT.created_at,
      provider: "workstation",
      model: "ltx-2",
      model_type: "video",
      input_tokens: null,
      output_tokens: null,
      cached_tokens: null,
      units: 30,
      unit_type: "second",
      cost: money(0, 0),
      cost_source: "self_hosted",
      status: "success",
      latency_ms: 90_000,
    },
  ],
};

const MODELS = {
  models: [
    {
      provider: "claude", model: "claude-sonnet-5-5", model_type: "text", calls: 20, failed: 0,
      input_tokens: 900_000, output_tokens: 300_000, cached_tokens: 0, units: 0,
      cost: money(9.4, 7.43), avg_cost: money(0.47, 0.37), unpriced_calls: 0, self_hosted: false,
    },
    {
      provider: "openai", model: "gpt-5.4-mini", model_type: "text", calls: 60, failed: 1,
      input_tokens: 1_000_000, output_tokens: 200_000, cached_tokens: 100_000, units: 0,
      cost: money(2.1, 1.66), avg_cost: money(0.035, 0.028), unpriced_calls: 0, self_hosted: false,
    },
    {
      provider: "workstation", model: "ltx-2", model_type: "video", calls: 3, failed: 0,
      input_tokens: 0, output_tokens: 0, cached_tokens: 0, units: 270, unit_type: "second",
      cost: money(0, 0), avg_cost: money(0, 0), unpriced_calls: 0, self_hosted: true,
    },
  ],
  by_feature: SUMMARY.by_feature,
  by_agent: [{ agent: "Video Producer", runs: 3, cost: money(10, 7.9) }],
};

interface UsageWorld {
  empty?: boolean;
  unpriced?: number;
}

async function mockUsage(page: Page, u: UsageWorld = {}) {
  const json = (r: Route, body: unknown) => r.fulfill({ status: 200, json: body });
  const empty = !!u.empty;
  await page.route("**/api/v1/usage/context", (r) => json(r, CONTEXT));
  await page.route("**/api/v1/usage/summary**", (r) =>
    json(
      r,
      empty
        ? { ...SUMMARY, total_actions: 0, videos_generated: 0, agent_runs: 0, tasks_run: 0, ai_calls: 0, ai_cost: money(0, 0),
            most_used_model: null, most_expensive_model: null, by_feature: [], previous: undefined }
        : { ...SUMMARY, unpriced_calls: u.unpriced ?? 0 }
    )
  );
  await page.route(/\/api\/v1\/usage\/events(\?|$)/, (r) =>
    json(r, { data: empty ? [] : [EVENT], total: empty ? 0 : 1, page: 1, per_page: 25 })
  );
  await page.route(`**/api/v1/usage/events/${EVENT_ID}**`, (r) => json(r, DETAIL));
  await page.route("**/api/v1/usage/chart**", (r) =>
    json(r, empty ? [] : [{ start: "2026-12-07T00:00:00Z", actions: 40, failed: 2, by_feature: { "Video Producer": 30, Tasks: 10 } }])
  );
  await page.route("**/api/v1/usage/costs**", (r) =>
    json(r, empty ? [] : [{ start: "2026-12-07T00:00:00Z", total: money(12.5, 9.87), by_model: { "claude-sonnet-5-5": money(9.4, 7.43), "gpt-5.4-mini": money(2.1, 1.66) } }])
  );
  await page.route("**/api/v1/usage/models**", (r) => json(r, empty ? { models: [], by_feature: [], by_agent: [] } : MODELS));
  await page.route("**/api/v1/usage/prices", (r) => json(r, []));
}

async function openUsage(page: Page, u: UsageWorld = {}) {
  await signIn(page, world());
  await mockUsage(page, u);
  await page.goto("/panel/usage");
  await expect(page.getByRole("heading", { name: "Usage", level: 1 })).toBeVisible();
}

test.describe("Usage dashboard", () => {
  test("summary cards show the period's totals and the change", async ({ page }) => {
    await openUsage(page);
    await expect(page.getByTestId("usage-card-actions")).toContainText("42");
    await expect(page.getByTestId("usage-card-actions")).toContainText("↑ 50% vs previous period");
    await expect(page.getByTestId("usage-card-agent-runs")).toContainText("12");
    await expect(page.getByTestId("usage-card-videos")).toContainText("Same as previous period");
    await expect(page.getByTestId("usage-total-cost")).toHaveText("£9.87");
    await expect(page.getByTestId("usage-card-most-used")).toContainText("GPT-5.4 mini");
    await expect(page.getByTestId("usage-card-most-expensive")).toContainText("Claude Sonnet 5.5");
    // 850 of 1000: over 80%, so the allowance warns.
    await expect(page.getByTestId("usage-card-allowance")).toContainText("850 used · 150 left");
    await expect(page.getByTestId("usage-card-allowance")).toContainText("Plan resets on");
  });

  test("calls without a price say why, on hover or focus", async ({ page }) => {
    await openUsage(page, { unpriced: 8 });
    const why = page.getByRole("button", { name: "Why aren't these calls priced?" });
    await expect(page.getByText("8 calls without a price not included")).toBeVisible();
    await expect(page.getByRole("tooltip")).toBeHidden();
    await why.focus();
    await expect(page.getByRole("tooltip")).toContainText("no price on file");
    await expect(why).toHaveAccessibleDescription(/no price on file/);
  });

  test("tabs switch views, also with the keyboard", async ({ page }) => {
    await openUsage(page);
    await expect(page.getByRole("heading", { name: "Usage over time" })).toBeVisible();
    await page.getByRole("tab", { name: "Activity" }).click();
    await expect(page.getByRole("tab", { name: "Activity" })).toHaveAttribute("aria-selected", "true");
    await expect(page.getByRole("button", { name: "Ran “Summer Hiring Promo”" })).toBeVisible();
    await page.getByRole("tab", { name: "Activity" }).press("ArrowRight");
    await expect(page.getByRole("tab", { name: "AI Models & Costs" })).toHaveAttribute("aria-selected", "true");
    const table = page.getByTestId("usage-models-table");
    await expect(table).toBeVisible();
    // Sorted by cost, highest first.
    await expect(table.locator("tbody tr").first()).toContainText("Claude Sonnet 5.5");
    await expect(table).toContainText("4 min 30 s of video");
    await expect(table).toContainText("1.2M tokens");
  });

  test("an activity row opens its details", async ({ page }) => {
    await openUsage(page);
    await page.getByRole("tab", { name: "Activity" }).click();
    await page.getByTestId("usage-event-row").first().click();
    const details = page.getByTestId("usage-event-details");
    await expect(details).toBeVisible();
    await expect(details.getByRole("heading", { name: "Ran “Summer Hiring Promo”" })).toBeVisible();
    await expect(details).toContainText("AI models used (2)");
    await expect(details).toContainText("GPT-5.4 mini");
    await expect(details).toContainText("1,000 cached");
    await expect(details).toContainText("Self-hosted · no provider bill");
    await expect(details).toContainText("30 s of video");
    await expect(details.getByRole("link", { name: /Open/ })).toHaveAttribute("href", `/panel/tasks?task=${TASK_ID}`);
    await page.keyboard.press("Escape");
    await expect(details).toHaveCount(0);
  });

  test("the currency toggle switches £ to $ and is remembered", async ({ page }) => {
    await openUsage(page);
    await expect(page.getByTestId("usage-total-cost")).toHaveText("£9.87");
    await page.getByRole("radio", { name: "$ USD" }).click();
    await expect(page.getByTestId("usage-total-cost")).toHaveText("$12.50");
    await page.reload();
    await expect(page.getByTestId("usage-total-cost")).toHaveText("$12.50");
  });

  test("with no activity, a friendly empty state", async ({ page }) => {
    await openUsage(page, { empty: true });
    await expect(page.getByText("No activity yet. Try generating your first video!")).toBeVisible();
    await expect(page.getByRole("link", { name: "Open the Video Producer" })).toBeVisible();
    await page.getByRole("tab", { name: "Activity" }).click();
    await expect(page.getByText("No activity yet. Try generating your first video!")).toBeVisible();
  });
});
