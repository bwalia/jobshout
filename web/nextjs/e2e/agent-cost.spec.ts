import { test, expect, type Page, type Route } from "@playwright/test";
import { signIn, world } from "./model-access-fixtures";

/**
 * The models-and-cost panel on an agent's page. Every API call is answered
 * from fixtures (no backend): these check what the user sees.
 */

const AGENT_ID = "aaaaaaaa-1111-2222-3333-444444444444";
const TASK_ID = "tttttttt-1111-2222-3333-444444444444".replace(/t/g, "b");
const money = (usd: number, gbp: number) => ({ usd, gbp });

const AGENT = {
  id: AGENT_ID,
  org_id: "o1",
  name: "Promo Video Maker",
  role: "Makes short videos",
  description: null,
  avatar_url: null,
  status: "idle",
  model_provider: "openai",
  model_name: "gpt-5.4-mini",
  system_prompt: null,
  performance_score: 0,
  manager_id: null,
  created_by: null,
  engine_type: "go_native",
  engine_config: {},
  metadata: {},
  created_at: "2026-12-01T00:00:00Z",
  updated_at: "2026-12-01T00:00:00Z",
};

const price = (p: Record<string, unknown>) => ({ known: true, self_hosted: false, ...p });

const MODELS = {
  agent_id: AGENT_ID,
  agent_name: AGENT.name,
  steps: [
    { key: "video_script", label: "Script", does: "Writes the script and plans each shot", kind: "text", provider: "openai",
      model: "gpt-5.4-mini", off: false, price: price({ input_per_m: 0.75, output_per_m: 4.5 }), choosable: true },
    { key: "voice", label: "Voice", does: "Reads the script aloud as the voice-over", kind: "audio", provider: "workstation",
      model: "mlx-community/Kokoro-82M-bf16", off: false, price: price({ self_hosted: true }), choosable: false },
    { key: "video_render", label: "Video", does: "Animates the pictures and puts the video together", kind: "video",
      provider: "runway", model: "gen-3", off: false, price: price({ unit_price: 0.05, unit_type: "second" }), choosable: false },
  ],
  choices: [
    { provider: "openai", model: "gpt-5.4-nano", tier: "fast", label: "Fast & cheap", price: price({}), typical_run_cost: money(0.01, 0.008), current: false },
    { provider: "openai", model: "gpt-5.4-mini", tier: "fast", label: "Fast & cheap", price: price({}), typical_run_cost: money(0.03, 0.024), current: true },
    { provider: "claude", model: "claude-opus-5-5", tier: "frontier", label: "Best quality", price: price({}), typical_run_cost: money(0.6, 0.48), current: false },
  ],
  show_cost: true,
  is_admin: false,
  fx_usd_gbp: 0.8,
  credits: false,
  credit_gbp: null,
};

const ESTIMATE = {
  models: [
    { step: "video_script", label: "Script", kind: "text", provider: "openai", model: "gpt-5.4-mini", estimated_units: 5000, unit_type: "token",
      estimated_cost: money(0.02, 0.016), self_hosted: false, basis: "price" },
    { step: "video_render", label: "Video", kind: "video", provider: "runway", model: "gen-3", estimated_units: 60, unit_type: "second",
      estimated_cost: money(0.55, 0.44), self_hosted: false, basis: "price" },
  ],
  estimated_total: money(0.5625, 0.45),
  range_low: money(0.375, 0.3),
  range_high: money(0.75, 0.6),
  estimated_total_gbp: 0.45,
  range_low_gbp: 0.3,
  range_high_gbp: 0.6,
  estimated_credits: null,
  past_runs: 0,
  partial: false,
  free: false,
  confirm_above_gbp: 1,
};

const RUN_MODELS = [
  { provider: "openai", model: "gpt-5.4-mini", model_type: "text", stage: "video_script", step: "video_script", step_label: "Script",
    calls: 1, input_tokens: 1000, output_tokens: 240, units: 0, cost: money(0.0125, 0.01), unpriced_calls: 0, self_hosted: false,
    last_at: "2026-12-09T10:00:30Z" },
  { provider: "runway", model: "gen-3", model_type: "video", stage: "video_render", step: "video_render", step_label: "Video",
    calls: 1, input_tokens: 0, output_tokens: 0, units: 30, unit_type: "second", cost: money(0.375, 0.3), unpriced_calls: 0,
    self_hosted: false, last_at: "2026-12-09T10:01:30Z" },
];

const RUNNING = {
  event_id: "e1", task_id: TASK_ID, title: "Summer promo", status: "running", started_at: "2026-12-09T10:00:00Z",
  calls: 1, cost: money(0.15, 0.12), unpriced_calls: 0, credits: null, models: [RUN_MODELS[0]],
  current: { ...RUN_MODELS[1], step_label: "Voice", model: "mlx-community/Kokoro-82M-bf16", provider: "workstation" },
};

const DONE = {
  ...RUNNING, status: "success", ended_at: "2026-12-09T10:02:00Z", duration_ms: 120_000, calls: 2,
  cost: money(0.5375, 0.43), models: [RUN_MODELS[1], RUN_MODELS[0]], current: null,
};

const today = new Date();
const iso = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;

const USAGE = {
  from: "2026-11-09T00:00:00Z", to: "2026-12-09T00:00:00Z", runs: 6, failed_runs: 0,
  total_cost: money(3, 2.4), average_cost: money(0.5, 0.4), last_run_cost: money(0.5375, 0.43), last_run_at: "2026-12-09T10:02:00Z",
  cost_today: money(0.5375, 0.43), cost_this_month: money(3, 2.4), runs_this_month: 6, unpriced_calls: 0,
  by_model: [], daily: [{ day: iso(today), runs: 2, cost: money(1, 0.8) }], credits_this_month: null,
};

interface CostWorld {
  models?: Record<string, unknown>;
  estimate?: Record<string, unknown>;
  runs?: unknown[];
  usage?: Record<string, unknown>;
  estimateBodies: unknown[];
  agentUpdates: unknown[];
}

async function mockAgent(page: Page, w: CostWorld) {
  const json = (r: Route, body: unknown, status = 200) => r.fulfill({ status, json: body });
  await page.route(`**/api/v1/agents/${AGENT_ID}`, (r) => {
    if (r.request().method() === "PUT") {
      w.agentUpdates.push(r.request().postDataJSON());
      return json(r, { ...AGENT, ...(r.request().postDataJSON() as object) });
    }
    return json(r, AGENT);
  });
  await page.route(`**/api/v1/agents/${AGENT_ID}/cost/models`, (r) => json(r, w.models ?? MODELS));
  await page.route(`**/api/v1/agents/${AGENT_ID}/estimate`, (r) => {
    w.estimateBodies.push(r.request().postDataJSON());
    return json(r, w.estimate ?? ESTIMATE);
  });
  let n = 0;
  await page.route(`**/api/v1/agents/${AGENT_ID}/cost/runs/**`, (r) => {
    const runs = w.runs ?? [DONE];
    const run = runs[Math.min(n++, runs.length - 1)];
    return run ? json(r, run) : r.fulfill({ status: 204, body: "" });
  });
  await page.route(`**/api/v1/agents/${AGENT_ID}/usage**`, (r) => json(r, w.usage ?? USAGE));
}

async function openAgent(page: Page, over: Partial<CostWorld> = {}) {
  const w: CostWorld = { estimateBodies: [], agentUpdates: [], ...over };
  await signIn(page, world());
  await mockAgent(page, w);
  await page.goto(`/panel/agents/${AGENT_ID}`);
  await expect(page.getByTestId("agent-cost-panel")).toBeVisible();
  return w;
}

test.describe("Agent page: models and cost", () => {
  test("Powered by names each step's model, explains it and says what it costs", async ({ page }) => {
    await openAgent(page);
    const badges = page.getByTestId("powered-by");
    await expect(badges).toContainText("Script: GPT-5.4 mini · OpenAI");
    await expect(badges).toContainText("Voice: Kokoro · Self-hosted");
    // Raw ids never show.
    await expect(badges).not.toContainText("mlx-community");
    await page.getByRole("button", { name: "About Script: GPT-5.4 mini" }).click();
    const tip = page.getByRole("dialog");
    await expect(tip).toContainText("Writes the script and plans each shot");
    // $4.50 per 1M out × 1,333 tokens per 1,000 words × 0.8 = £0.0048.
    await expect(tip).toContainText("about £0.0048 per 1,000 words");
    await page.keyboard.press("Escape");
    await page.getByRole("button", { name: "About Video: gen-3" }).click();
    await expect(page.getByRole("dialog")).toContainText("£0.40 per 10 seconds of video");
    await page.keyboard.press("Escape");
    await page.getByRole("button", { name: "About Voice: Kokoro" }).click();
    await expect(page.getByRole("dialog")).toContainText("Free · runs on JobShout's own hardware");
  });

  test("the estimate shows before a run, with its range, in £ or $", async ({ page }) => {
    await openAgent(page);
    const line = page.getByTestId("agent-cost-panel").getByTestId("estimate-line");
    await expect(line).toContainText("Estimated cost: ~£0.45");
    await expect(line).toContainText("£0.30 – £0.60");
    await page.getByRole("button", { name: "$ dollars" }).click();
    await expect(line).toContainText("~$0.56");
  });

  test("a running run ticks up, then becomes a receipt", async ({ page }) => {
    await openAgent(page, { runs: [RUNNING, DONE] });
    const live = page.getByTestId("live-run-cost");
    await expect(live).toContainText("Cost so far: £0.12");
    await expect(live).toContainText("Now using: Kokoro for voice");
    // The next poll finds it finished.
    const receipt = page.getByTestId("run-receipt");
    await expect(receipt).toContainText("£0.43", { timeout: 10_000 });
    await expect(receipt).not.toContainText("gen-3 · Video"); // collapsed to one line
    await receipt.getByRole("button", { name: "View breakdown" }).click();
    await expect(receipt).toContainText("gen-3 · Video · 30 seconds");
    await expect(receipt).toContainText("GPT-5.4 mini · Script · 1,240 tokens");
    await expect(receipt).toContainText("2 min");
    await expect(receipt.getByRole("link", { name: "See all usage" })).toHaveAttribute(
      "href",
      `/panel/usage?tab=activity&agent=${encodeURIComponent(AGENT.name)}`
    );
  });

  test("my usage of this agent: this month, average, last run, allowance", async ({ page }) => {
    await openAgent(page);
    const mine = page.getByTestId("agent-usage-summary");
    await expect(mine).toContainText("Runs this month6");
    await expect(mine).toContainText("Spent this month£2.40");
    await expect(mine).toContainText("Average per run£0.40");
    await expect(mine).toContainText("Last run£0.43");
    await expect(mine.getByRole("img", { name: /Cost per day over the last 30 days/ })).toBeVisible();
    // 850 of 1000 used: amber from 80%.
    await expect(mine.getByRole("meter")).toHaveAttribute("aria-valuenow", "850");
  });

  test("the model picker compares models by what a run costs, and switches", async ({ page }) => {
    const w = await openAgent(page);
    await page.getByTestId("model-picker").click();
    const list = page.getByRole("listbox", { name: "Models" });
    await expect(list.getByRole("option")).toHaveCount(3);
    await expect(list.getByRole("option").first()).toContainText("GPT-5.4 nano");
    await expect(list.getByRole("option").first()).toContainText("~£0.008");
    await expect(list.getByRole("option", { selected: true })).toContainText("GPT-5.4 mini");
    await list.getByRole("option", { name: /Claude Opus 5.5/ }).click();
    await expect.poll(() => w.agentUpdates.length).toBe(1);
    expect(w.agentUpdates[0]).toMatchObject({ model_provider: "claude", model_name: "claude-opus-5-5" });
  });

  test("hidden cost: members see credits, never money", async ({ page }) => {
    await openAgent(page, {
      models: { ...MODELS, show_cost: false, credits: true, credit_gbp: 0.1 },
      estimate: { ...ESTIMATE, estimated_total: { usd: null, gbp: null }, range_low: { usd: null, gbp: null },
        range_high: { usd: null, gbp: null }, estimated_total_gbp: null, estimated_credits: 4.5 },
    });
    const line = page.getByTestId("agent-cost-panel").getByTestId("estimate-line");
    await expect(line).toContainText("≈ 4.5 credits");
    await expect(line).not.toContainText("£");
    await expect(page.getByRole("group", { name: "Currency" })).toHaveCount(0);
  });

  test("an agent with no AI models says so", async ({ page }) => {
    await openAgent(page, { models: { ...MODELS, steps: [], choices: null }, runs: [null], usage: { ...USAGE, runs: 0, runs_this_month: 0 } });
    await expect(page.getByTestId("powered-by-none")).toContainText("No AI models");
  });

  test("on a phone the models fold into one chip and the receipt opens as a sheet", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await openAgent(page);
    await page.getByRole("button", { name: "AI models this agent uses: 3" }).click();
    await expect(page.getByRole("dialog")).toContainText("Reads the script aloud as the voice-over");
    await page.keyboard.press("Escape");
    await page.getByTestId("run-receipt").getByRole("button", { name: "View breakdown" }).click();
    const sheet = page.getByRole("dialog", { name: "Run summary" });
    await expect(sheet).toContainText("gen-3 · Video · 30 seconds");
  });
});
