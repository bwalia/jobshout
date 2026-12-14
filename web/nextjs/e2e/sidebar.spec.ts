import { test, expect } from "@playwright/test";
import { signIn, world } from "./model-access-fixtures";

/**
 * The menu has the same sections on every page, a Chat item, and the
 * current page's item is always in view, even on a short laptop screen
 * where the lower sections scroll. Answered from fixtures: no backend.
 */
test.use({ viewport: { width: 1280, height: 640 } });

/** Pages beyond the menu need a few more answers than the shared fixtures give. */
async function pageApis(page: import("@playwright/test").Page) {
  await page.route(/\/api\/v1\/jobs(\?|$)/, (r) =>
    r.fulfill({ json: { data: [], total: 0, counts: { running: 0, pending: 0, completed: 0, failed: 0 } } })
  );
  await page.route(/\/api\/v1\/agent-schemas/, (r) => r.fulfill({ json: { data: [] } }));
}

// The menu is one config for every page; these render on the shared fixtures.
const PAGES = ["/panel/dashboard", "/panel/workflows", "/panel/settings", "/help"];

for (const path of PAGES) {
  test(`same menu on ${path}, current item in view`, async ({ page }) => {
    await signIn(page, world());
    await pageApis(page);
    await page.goto(path);
    const nav = page.getByRole("navigation", { name: "Main" });
    for (const name of ["Home", "Chat", "Projects", "Jobs", "All agents", "Marketplace", "Workflows", "Schedules"]) {
      await expect(nav.getByRole("link", { name, exact: true })).toHaveCount(1);
    }
    // Settings and Help are pinned below the scrolling menu; either place counts.
    const current = page.locator('#app-sidebar [aria-current="page"]');
    await expect(current).toHaveCount(1);
    await expect(current).toBeInViewport();
  });
}

test("Chat item opens chat", async ({ page }) => {
  await signIn(page, world());
  await page.goto("/panel/dashboard");
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Chat", exact: true }).click();
  await expect(page).toHaveURL(/\/chat$/);
});
