import { test, expect } from "@playwright/test";
import { signIn, world } from "./model-access-fixtures";

/**
 * The org chart shows every agent, not the server's default page of 20.
 * Answered from fixtures: no backend.
 */
const agents = Array.from({ length: 31 }, (_, i) => ({
  id: `00000000-0000-0000-0000-${String(i + 1).padStart(12, "0")}`,
  org_id: "o1",
  name: `Agent ${i + 1}`,
  role: "Helper",
  status: "idle",
  manager_id: null,
  metadata: {},
  created_at: "2026-12-01T00:00:00Z",
  updated_at: "2026-12-01T00:00:00Z",
}));

test("org chart asks for every agent and counts them all", async ({ page }) => {
  await signIn(page, world());
  const asked: string[] = [];
  await page.route(/\/api\/v1\/agents(\?|$)/, (r) => {
    const url = new URL(r.request().url());
    asked.push(url.searchParams.get("per_page") ?? "");
    const per = Number(url.searchParams.get("per_page") || 20);
    return r.fulfill({ json: { data: agents.slice(0, per), total: agents.length, page: 1, per_page: per, total_pages: 1 } });
  });
  await page.goto("/org-builder");
  await expect(page.getByText("31 agents")).toBeVisible();
  // Every agent is on the chart, not the first 20.
  await expect(page.locator(".react-flow__node")).toHaveCount(31);
  expect(asked).toContain("200");
});

test("org chart: hierarchy on top, loose agents in a grid, fitted, Save only with changes", async ({ page }) => {
  await signIn(page, world());
  // Agent 1 manages 2 and 3; the other 28 have no manager.
  const withManagers = agents.map((a, i) => (i === 1 || i === 2 ? { ...a, manager_id: agents[0].id } : a));
  await page.route(/\/api\/v1\/agents(\?|$)/, (r) =>
    r.fulfill({ json: { data: withManagers, total: 31, page: 1, per_page: 200, total_pages: 1 } })
  );
  await page.goto("/org-builder");
  const node = (n: number) => page.locator(`.react-flow__node[data-id="${agents[n - 1].id}"]`);
  await expect(page.locator(".react-flow__node")).toHaveCount(31);

  const box = async (n: number) => (await node(n).boundingBox())!;
  const [boss, report, loose1, loose2] = [await box(1), await box(2), await box(4), await box(5)];
  expect(report.y).toBeGreaterThan(boss.y); // reports sit below their manager
  expect(loose1.y).toBeGreaterThan(report.y); // the unlinked agents come after
  expect(Math.abs(loose1.y - loose2.y)).toBeLessThan(2); // side by side in a row
  expect(loose2.x).toBeGreaterThan(loose1.x);
  // Fitted: the whole chart is inside the canvas once loaded.
  const canvas = (await page.locator(".react-flow").boundingBox())!;
  const last = await box(31);
  expect(last.y + last.height).toBeLessThanOrEqual(canvas.y + canvas.height + 1);

  await expect(page.getByRole("button", { name: "Save" })).toBeDisabled();
});
