import { test, expect } from "@playwright/test";
import { signIn, world } from "./model-access-fixtures";

/** Marketplace: built-in templates, chips from the data, the org's hide
 *  setting, and copy-vs-open per template. Fixtures only. */
const row = (over: Record<string, unknown>) => ({
  role: "", description: "", category: "", model_provider: "", model_name: "", author_id: null,
  downloads: 0, rating: 0, is_public: true, created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z",
  ...over,
});
const LISTING = [
  row({ id: "builtin:blog", name: "Article Writer", role: "Content Writer", builtin: "blog", clonable: true, agent_id: "a1" }),
  row({ id: "builtin:linux_patch", name: "Linux Patch Agent", role: "Patch Engineer", category: "Admin / Infra", builtin: "linux_patch", agent_id: "a2" }),
  row({ id: "m1", name: "Community Helper", role: "Recruiter", model_provider: "openai", model_name: "gpt-5.5", downloads: 12, rating: 4.5 }),
];

for (const hide of [false, true]) {
  test(`marketplace lists built-ins with chips from the data (hide infra: ${hide})`, async ({ page }) => {
    await signIn(page, world());
    await page.route(/\/api\/v1\/marketplace(\?|$)/, (r) => r.fulfill({ json: LISTING }));
    await page.route(/\/api\/v1\/organizations\/o1\/?$/, (r) =>
      r.fulfill({ json: { id: "o1", name: "Org", slug: "org", settings: { hide_admin_agents: hide } } })
    );
    let imported = "";
    await page.route(/\/api\/v1\/marketplace\/.+\/import$/, (r) => {
      imported = decodeURIComponent(new URL(r.request().url()).pathname.split("/").slice(-2)[0]);
      return r.fulfill({ status: 201, json: { id: "a9", message: "agent imported successfully" } });
    });
    await page.goto("/marketplace");

    await expect(page.getByRole("heading", { name: "Article Writer" })).toBeVisible();
    const chips = (await page.getByRole("group", { name: "Categories" }).getByRole("button").allTextContents()).map((t) => t.trim());
    expect(chips[0]).toBe("All");
    expect(chips.includes("Admin / Infra")).toBe(!hide);
    expect(chips).not.toContain("Design"); // no fixed chips nothing belongs to

    const writer = page.getByRole("heading", { name: "Article Writer" }).locator("xpath=ancestor::div[contains(@class,'rounded-xl')][1]");
    await expect(writer).toContainText("Built in · on your team");
    await expect(page.getByRole("heading", { name: "Linux Patch Agent" })).toHaveCount(hide ? 0 : 1);
    if (!hide) {
      await expect(page.getByRole("link", { name: "Open" })).toHaveAttribute("href", "/panel/agents/a2");
    }
    await writer.getByRole("button", { name: "Add a copy" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Add a copy" }).click();
    await expect.poll(() => imported).toBe("builtin:blog");
  });
}
