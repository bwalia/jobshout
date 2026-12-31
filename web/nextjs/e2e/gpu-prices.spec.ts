import { test, expect, type Page } from "@playwright/test";
import { signIn, world } from "./model-access-fixtures";

/** GPU Price Agent tab: what is shown, and that only a click on Approve sends an approval. Fixtures only. */
const source = (name: string, price: number | null, used: boolean, why: string | null = null) => ({
  name, url: `https://${name}.example/gpu`, price_ex_vat_minor: price, availability: "in_stock", fetched_at: "2026-12-30T08:00:00Z", used, excluded_reason: why,
});
const item = (over: Record<string, unknown>) => ({
  product_uuid: "p", sku: "S", name: "GPU", current_price_minor: 0, outcome: "unchanged", reason: "", median_minor: null, target_minor: null,
  change_pct: null, market_diff_pct: null, sources: [], alerts: [], impact: [], ...over,
});
const impact = [{ product_uuid: "t1", name: "AI Tower", from_price_minor: 1879900, new_from_price_minor: 1853400 }];

async function open(page: Page, refuse?: string) {
  const sent: { url: string; body: unknown }[] = [];
  let status = "pending";
  await signIn(page, world());
  await page.route(/\/api\/v1\/agents\/a1$/, (r) =>
    r.fulfill({ json: { id: "a1", name: "GPU Price Agent", role: "Pricing Analyst", status: "active", metadata: { builtin: "gpu_price_agent" } } })
  );
  await page.route(/\/api\/v1\/agent-schemas(\?|$)/, (r) => r.fulfill({ json: [{ builtin: "gpu_price_agent", fields: [] }] }));
  await page.route(/\/api\/v1\/scheduled-tasks(\?|$)/, (r) => {
    if (r.request().method() === "POST") {
      sent.push({ url: "schedule", body: r.request().postDataJSON() });
      return r.fulfill({ json: { id: "s1", name: "Daily GPU price check" } });
    }
    return r.fulfill({ json: { data: [], total: 0, page: 1, per_page: 100, total_pages: 0 } });
  });
  await page.route(/\/api\/v1\/gpu-prices\//, (r) => {
    const path = new URL(r.request().url()).pathname.split("/gpu-prices/")[1];
    if (r.request().method() === "POST") {
      sent.push({ url: path, body: r.request().postDataJSON() });
      if (refuse) return r.fulfill({ status: 409, json: { error: refuse } });
      if (path.endsWith("/approve")) status = "approved";
      return r.fulfill({ json: {} });
    }
    if (path === "latest")
      return r.fulfill({ json: { run: { id: "r1", source: "schedule", status: "completed", created_at: "2026-12-30T09:00:00Z", report: {
        summary: { products: 3, proposed: 1, unchanged: 0, needs_attention: 1, quote_only: 1 },
        items: [
          item({ product_uuid: "p1", name: "RTX PRO 6000 Max-Q", outcome: "propose", current_price_minor: 1379900, median_minor: 1230309, target_minor: 1353400, change_pct: -1.92, market_diff_pct: 12.2, reason: "Median + 10%", impact }),
          item({ product_uuid: "p2", name: "RTX 5090", outcome: "insufficient_data", current_price_minor: 594900, reason: "Price kept: no usable market prices.", sources: [source("nvidia", 149917, false, "maker's list price")] }),
          item({ product_uuid: "p3", name: "L40S", outcome: "quote_only" }),
        ] } } } });
    if (path === "changes")
      return r.fulfill({ json: { changes: [{ uuid: "c1", product_uuid: "p1", product_name: "RTX PRO 6000 Max-Q", old_price_minor: 1379900, new_price_minor: 1353400, change_pct: -1.92,
        status, reason: "Median of 2 retailers £12,303.09 + 10% = £13,534.00.", decided_by: status === "approved" ? "Asha" : null, decided_at: null, decision_note: null, created_at: "2026-12-30T09:00:00Z",
        details: { median_minor: 1230309, sources: [source("scan", 1249999, true), source("lambda", 1210618, true)], alerts: [], impact } }] } });
    if (path === "runs") return r.fulfill({ json: { runs: [] } });
    return r.fulfill({ json: { points: [{ at: "2026-12-29T09:00:00Z", current_price_minor: 594900, median_minor: null, target_minor: null }] } });
  });
  await page.goto("/panel/agents/a1?tab=workspace");
  return sent;
}

test("shows prices, the sum, sources, affected systems and alerts, and approves on a click", async ({ page }) => {
  const sent = await open(page);
  const waiting = page.getByRole("region", { name: /Waiting for approval/ });
  await expect(waiting).toContainText("£13,799 → £13,534");
  await expect(waiting).toContainText("Median of 2 retailers");
  await expect(waiting).toContainText("AI Tower: £18,799 → £18,534");
  await expect(page.getByRole("region", { name: /Needs attention/ })).toContainText("RTX 5090");
  const table = page.getByRole("region", { name: "GPU prices", exact: true });
  await expect(table.getByRole("row", { name: /Max-Q/ })).toContainText("£12,303.09");
  await expect(table.getByRole("row", { name: /L40S/ })).toHaveCount(0);
  await table.getByRole("button", { name: "RTX 5090" }).click();
  await expect(table).toContainText("not used: maker's list price");
  await page.screenshot({ path: process.env.GPU_SHOT ?? "test-results/gpu-prices.png", fullPage: true });
  expect(sent).toEqual([]);
  await waiting.getByLabel(/Note about/).fill("matches Scan");
  await waiting.getByRole("button", { name: /Approve/ }).click();
  await expect(page.getByRole("region", { name: "Past decisions" })).toContainText("Approved");
  expect(sent).toEqual([{ url: "changes/c1/approve", body: { note: "matches Scan" } }]);
});

test("a refusal from the shop is shown, and the daily check can be switched on", async ({ page }) => {
  const sent = await open(page, "Not applied: the price has changed since this was proposed.");
  await page.getByRole("button", { name: /Approve £/ }).click();
  await expect(page.getByText("the price has changed since")).toBeVisible();
  await page.getByRole("button", { name: "Check every day" }).click();
  await expect.poll(() => sent.find((s) => s.url === "schedule")?.body).toMatchObject({ task_type: "agent", agent_id: "a1", cron_expression: "0 9 * * *" });
});
