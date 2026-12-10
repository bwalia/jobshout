import { test, expect } from "@playwright/test";
import { registerViaAPI, loginViaUI } from "./helpers";

test.describe("Chat", () => {
  test("home is chat with empty state", async ({ page }) => {
    const creds = await registerViaAPI("chat");
    await loginViaUI(page, creds.email, creds.password);
    await expect(page).toHaveURL(/\/chat/);
    await expect(page.getByRole("link", { name: "JobShout home" })).toBeVisible();
    const composer = page.locator("#chat-composer");
    await expect(composer).toBeVisible();
    const box = await composer.boundingBox();
    const vh = page.viewportSize()?.height ?? 720;
    expect(box).toBeTruthy();
    expect(box!.y).toBeGreaterThan(vh * 0.2);
    expect(box!.y + box!.height).toBeLessThan(vh * 0.85);
    await expect(page.getByRole("heading", { name: "What should we get done?" })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Your specialists" })).toBeVisible();
    // The chat box is the way to run work here: New chat and Recent chats, no Run a task.
    await expect(page.getByRole("button", { name: "New chat" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Recent chats" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Run a task" })).toHaveCount(0);
    await expect(page.getByRole("link", { name: "Dashboard" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Workflows" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Task Board" })).toHaveCount(0);
    await expect(page.locator("[data-chat-layout=hero]")).toBeVisible();
  });

  test("command palette opens with keyboard shortcut", async ({ page }) => {
    const creds = await registerViaAPI("chatdock");
    await loginViaUI(page, creds.email, creds.password);
    await page.keyboard.press("ControlOrMeta+k");
    await expect(
      page.getByRole("dialog", { name: "Command palette" })
    ).toBeVisible({ timeout: 5_000 });
  });

  test("first prompt docks the composer", async ({ page }) => {
    const creds = await registerViaAPI("chatdock2");
    await loginViaUI(page, creds.email, creds.password);
    await expect(page.locator("[data-chat-layout=hero]")).toBeVisible();
    await page.locator("#chat-composer").fill("List my agents");
    await page.getByRole("button", { name: "Send message" }).click();
    await expect(page.locator("[data-chat-layout=docked]")).toBeVisible({
      timeout: 5_000,
    });
  });

  test("a specialist card picks it in the box; help questions are under /", async ({ page }) => {
    const creds = await registerViaAPI("chatpick");
    await loginViaUI(page, creds.email, creds.password);
    const composer = page.locator("#chat-composer");
    await expect(page.getByRole("button", { name: "Send message" })).toBeDisabled();

    const card = page.locator("[aria-labelledby=chat-specialists] li button").first();
    const name = (await card.locator("span.font-semibold").textContent())?.trim() ?? "";
    await card.click();
    await expect(card).toHaveAttribute("aria-pressed", "true");
    await expect(page.getByRole("button", { name: `Remove ${name}` })).toBeVisible();
    await page.getByRole("button", { name: `Remove ${name}` }).click();
    await expect(card).toHaveAttribute("aria-pressed", "false");

    await composer.fill("/");
    await expect(page.getByRole("listbox", { name: "Slash commands" })).toContainText("What am I allowed to do?");

    await expect(page.getByRole("complementary", { name: "Workspace context" })).toContainText(
      "Turns, tokens and cost will show here after your first message."
    );
  });
});
