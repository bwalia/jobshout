import { test, expect } from "@playwright/test";
import { signIn, world } from "./model-access-fixtures";

/** The all-projects board moves cards between status columns. Fixtures only. */
const task = (id: string, title: string, status: string, project: string) => ({
  id, title, status, project_id: project, org_id: "o1", priority: "medium", position: 0,
  description: "", created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z",
});

test("drag a card to another column on the all-projects board", async ({ page }) => {
  await signIn(page, world());
  const tasks = [task("t1", "Write the launch post", "todo", "p1"), task("t2", "Fix the footer", "todo", "p2")];
  const moves: unknown[] = [];
  await page.route(/\/api\/v1\/tasks(\?|$)/, (r) =>
    r.fulfill({ json: { data: tasks, total: tasks.length, page: 1, per_page: 100, total_pages: 1 } })
  );
  await page.route(/\/api\/v1\/tasks\/t1\/transition$/, async (r) => {
    moves.push(r.request().postDataJSON());
    tasks[0] = { ...tasks[0], status: "in_progress" };
    await r.fulfill({ json: tasks[0] });
  });
  await page.route(/\/api\/v1\/projects(\?|$)/, (r) =>
    r.fulfill({ json: { data: [{ id: "p1", name: "Blog" }, { id: "p2", name: "Site" }], total: 2, page: 1, per_page: 100, total_pages: 1 } })
  );
  await page.goto("/panel/projects?board=1");
  const card = page.locator('[data-task-id="t1"]');
  await expect(card).toBeVisible();
  await expect(page.getByText("Drag a card to change its status")).toBeVisible();

  await card.dragTo(page.getByRole("region", { name: "In Progress" }));
  await expect(page.getByRole("region", { name: "In Progress" }).locator('[data-task-id="t1"]')).toBeVisible();
  expect(moves).toEqual([{ status: "in_progress" }]);
  await expect(page.getByRole("region", { name: "Todo" }).locator('[data-task-id="t2"]')).toBeVisible();
});
