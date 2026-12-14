import { test, expect } from "@playwright/test";
import { signIn, world } from "./model-access-fixtures";

/**
 * The menu and top bar persist: a fresh load shows them at once with a
 * skeleton in the content area (not a blank full-screen "Loading…"), and
 * moving between pages never reloads the app. Answered from fixtures.
 */
test("while the session loads, the shell is there and only the content is a skeleton", async ({ page }) => {
  await signIn(page, world());
  let release!: () => void;
  const held = new Promise<void>((r) => (release = r));
  await page.route("**/api/v1/auth/me", async (route) => {
    await held;
    await route.fallback();
  });
  await page.goto("/panel/workflows");
  await expect(page.getByTestId("content-skeleton")).toBeVisible();
  await expect(page.getByRole("navigation", { name: "Main" })).toBeVisible();
  await expect(page.getByText("Loading...", { exact: true })).toHaveCount(0);
  release();
  await expect(page.getByRole("heading", { name: "Workflows", level: 1 })).toBeVisible();
  await expect(page.getByTestId("content-skeleton")).toHaveCount(0);
});

test("moving around the menu keeps the same page (no reload)", async ({ page }) => {
  await signIn(page, world());
  await page.goto("/panel/dashboard");
  await expect(page.getByRole("navigation", { name: "Main" })).toBeVisible();
  await page.evaluate(() => ((window as unknown as { __kept: boolean }).__kept = true));
  const nav = page.getByRole("navigation", { name: "Main" });
  for (const name of ["Workflows", "Org chart", "Projects"]) {
    await nav.getByRole("link", { name, exact: true }).click();
    await expect(nav.getByRole("link", { name, exact: true })).toHaveAttribute("aria-current", "page");
  }
  expect(await page.evaluate(() => (window as unknown as { __kept?: boolean }).__kept)).toBe(true);
});

test("the top bar and the page frame are the same everywhere", async ({ page }) => {
  await signIn(page, world());
  await page.route(/\/api\/v1\/jobs(\?|$)/, (r) =>
    r.fulfill({ json: { data: [], total: 0, counts: { running: 0, pending: 0, completed: 0, failed: 0 } } })
  );
  await page.route(/\/api\/v1\/agent-schemas/, (r) => r.fulfill({ json: { data: [] } }));
  await page.route(/\/api\/v1\/llm-routing/, (r) => r.fulfill({ json: { mode: "fallback", chain: [], source: "env" } }));
  const lefts: Record<string, number> = {};
  for (const [path, title] of [
    ["/panel/workflows", "Workflows"],
    ["/panel/settings", "Settings"],
    ["/help", "Help"],
    ["/panel/agents", "Agents"],
  ] as const) {
    await page.goto(path);
    const h1 = page.getByRole("heading", { name: title, level: 1 });
    await expect(h1).toBeVisible();
    const topBar = page.locator("header.sticky");
    await expect(topBar.getByRole("button", { name: "New: chat, agent or task" })).toBeVisible();
    await expect(topBar.getByRole("button", { name: "Run a task" })).toBeVisible();
    lefts[path] = Math.round((await h1.boundingBox())!.x);
  }
  // No page is a centred column: every title starts at the same edge.
  expect(new Set(Object.values(lefts)).size, JSON.stringify(lefts)).toBe(1);
});
