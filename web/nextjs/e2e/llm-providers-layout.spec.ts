import { test, expect } from "@playwright/test";
import { signIn, world } from "./model-access-fixtures";

/** Models & providers uses the page's width and its button stays on one line. */
test("providers page: full width, Add provider on one line", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await signIn(page, world());
  await page.route(/\/api\/v1\/llm-providers(\/builtin)?\/?(\?|$)/, (r) => r.fulfill({ json: [] }));
  await page.route(/\/api\/v1\/llm-routing$/, (r) => r.fulfill({ json: { chain: [], effective: [], enabled: false, source: "env", mode: "fallback" } }));
  // Cards this check doesn't need: unavailable, as when the server has none.
  await page.route(/\/api\/v1\/images\//, (r) => r.fulfill({ status: 404, json: { error: "not found" } }));
  await page.goto("/llm-providers");
  // The first one; the image routing card has its own further down.
  const add = page.getByRole("button", { name: "Add provider" }).first();
  await expect(add).toBeVisible();
  // One line, and the page's content as wide as its title row.
  const m = await add.evaluate((el) => {
    const content = el.parentElement!.parentElement!.getBoundingClientRect();
    const header = document.querySelector("h1")!.parentElement!.parentElement!.getBoundingClientRect();
    return { height: el.getBoundingClientRect().height, content: content.width, header: header.width };
  });
  expect(m.height).toBeLessThanOrEqual(40);
  expect(m.content).toBeGreaterThanOrEqual(m.header - 2);
});
