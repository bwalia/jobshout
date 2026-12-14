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
