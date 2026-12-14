import { test, expect } from "@playwright/test";
import { SESSION, signIn, world } from "./model-access-fixtures";

/** A new chat is named after its first message as soon as the turn starts. */
test("a new chat takes its title from the first message", async ({ page }) => {
  await signIn(page, world());
  let titled = false;
  // Registered after the fixtures, so it answers the session list first.
  await page.route("**/api/v1/chat/sessions", (r) => {
    if (r.request().method() === "POST") return r.fallback();
    const data = titled
      ? [{ id: SESSION, metadata: { title: "Write a blog post about remote hiring" }, created_at: "2026-12-14T00:00:00Z", updated_at: "2026-12-14T00:00:00Z" }]
      : [];
    return r.fulfill({ json: { data, total: data.length, page: 1, per_page: 50, total_pages: 1 } });
  });
  page.on("request", (req) => {
    if (req.method() === "POST" && req.url().includes(`/chat/sessions/${SESSION}/messages`)) titled = true;
  });
  await page.goto("/chat");
  await page.locator("#chat-composer").fill("Write a blog post about remote hiring. Make it 800 words.");
  await page.locator("#chat-composer").press("Enter");
  await expect(page.getByRole("heading", { name: "Write a blog post about remote hiring" })).toBeVisible();
});
