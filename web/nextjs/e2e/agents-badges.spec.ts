import { test, expect } from "@playwright/test";
import { signIn, world } from "./model-access-fixtures";

/**
 * "New — try it" is for agents added recently that you haven't run; last use
 * comes from the jobs table, the same record as Jobs and Runs. Fixtures only.
 */
const ago = (days: number) => new Date(Date.now() - days * 86_400_000).toISOString();
const agent = (id: string, name: string, role: string, created: string) => ({
  id: `00000000-0000-0000-0000-00000000000${id}`,
  org_id: "o1",
  name,
  role,
  status: "idle",
  metadata: {},
  created_at: created,
  updated_at: created,
});

test("New only for recently added agents nobody has run; last use from jobs", async ({ page }) => {
  await signIn(page, world());
  const agents = [
    agent("1", "Old Unused", "Helper", ago(90)),
    agent("2", "Fresh Agent", "Helper", ago(1)),
    agent("3", "Busy Agent", "Recruiter", ago(90)),
  ];
  await page.route(/\/api\/v1\/agents(\?|$)/, (r) =>
    r.fulfill({ json: { data: agents, total: agents.length, page: 1, per_page: 100, total_pages: 1 } })
  );
  await page.route(/\/api\/v1\/jobs\/agents/, (r) =>
    r.fulfill({ json: { data: [{ agent_id: agents[2].id, last_at: ago(0.1), last_status: "completed", runs: 4, failed: 0 }] } })
  );
  await page.goto("/panel/agents");
  const card = (name: string) => page.getByRole("listitem").filter({ has: page.getByRole("link", { name, exact: true }) });
  await expect(card("Fresh Agent")).toContainText("New — try it");
  await expect(card("Old Unused")).not.toContainText("New — try it");
  await expect(card("Busy Agent")).toContainText(/Used /);
  await expect(card("Busy Agent")).not.toContainText("New — try it");
  // The role shows when it says something the name doesn't.
  await expect(card("Busy Agent")).toContainText("Recruiter");
});

for (const hide of [false, true]) {
  test(`infra agents: grouped under Admin / Infra, hidden when the org says so (hide=${hide})`, async ({ page }) => {
    await signIn(page, world());
    const infra = { ...agent("4", "Linux Patch Agent", "Linux Patch Specialist", ago(90)), metadata: { builtin: "linux_patch", category: "Admin / Infra" } };
    const agents = [agent("1", "Content Writer", "Content Writer", ago(90)), infra];
    await page.route(/\/api\/v1\/agents(\?|$)/, (r) =>
      r.fulfill({ json: { data: agents, total: agents.length, page: 1, per_page: 100, total_pages: 1 } })
    );
    await page.route(/\/api\/v1\/organizations\/o1\/?$/, (r) =>
      r.fulfill({ json: { id: "o1", name: "Org", slug: "org", settings: { hide_admin_agents: hide } } })
    );
    await page.goto("/panel/agents");
    await expect(page.getByRole("link", { name: "Content Writer", exact: true })).toBeVisible();
    const chips = page.getByRole("group", { name: "Categories" });
    if (hide) {
      await expect(page.getByRole("link", { name: "Linux Patch Agent", exact: true })).toHaveCount(0);
      await expect(chips.getByRole("button", { name: /^Admin \/ Infra/ })).toHaveCount(0);
    } else {
      await expect(chips.getByRole("button", { name: /^Admin \/ Infra 1$/ })).toBeVisible();
    }
  });
}
