import { test, expect, type Page } from "@playwright/test";
import { signIn, world, type World } from "./model-access-fixtures";

/**
 * The access pop-up on /chat: the model picker in the message box, the check
 * on focus, typing and send, and the inline note after dismissing. Every API
 * call is answered from fixtures.
 */

const OPUS = { provider: "claude", model: "claude-opus-5-5" };
const GPT = { provider: "openai", model: "gpt-5.5" };

async function openChat(page: Page, w: World, start: { provider: string; model: string } | null) {
  await signIn(page, w);
  if (start) {
    await page.addInitScript((m) => localStorage.setItem("jobshout.askAi.lastModel", JSON.stringify(m)), start);
  }
  await page.goto("/chat");
  await expect(page.locator("#chat-composer")).toBeVisible();
  // The picker shows the model once access has loaded.
  if (start) await expect(page.locator("#chat-model")).toHaveValue(`${start.provider}\u0000${start.model}`);
}

const composer = (page: Page) => page.locator("#chat-composer");
const dialog = (page: Page) => page.getByTestId("access-dialog");

test.describe("Chat access pop-up", () => {
  test("with access: no pop-up, the message sends on the chosen model", async ({ page }) => {
    const w = world({ turns: ["ok"] });
    await openChat(page, w, GPT);
    await composer(page).click();
    await composer(page).fill("What changed this week?");
    await composer(page).press("Enter");
    await expect(page.getByText("Here is your answer.").first()).toBeVisible();
    expect(w.streamBodies[0]).toMatchObject({ content: "What changed this week?", ...GPT });
    await expect(dialog(page)).toHaveCount(0);
  });

  test("the default model never asks for access", async ({ page }) => {
    const w = world({ turns: ["ok"] });
    await openChat(page, w, null);
    await composer(page).fill("Hello");
    await composer(page).press("Enter");
    await expect(page.getByText("Here is your answer.").first()).toBeVisible();
    expect(w.streamBodies[0]).not.toHaveProperty("provider");
    await expect(dialog(page)).toHaveCount(0);
  });

  test("without access: pop-up on focus, text kept, Esc returns focus", async ({ page }) => {
    const w = world();
    await openChat(page, w, OPUS);
    await composer(page).click();
    await expect(dialog(page)).toBeVisible();
    await expect(dialog(page).getByRole("heading", { name: "How would you like to chat with AI?" })).toBeVisible();
    await expect(dialog(page).getByText("To use claude-opus-5-5, choose one of these options.")).toBeVisible();
    await expect(dialog(page).getByRole("button", { name: "Close" })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(dialog(page)).toHaveCount(0);
    await expect(composer(page)).toBeFocused();
  });

  test("without access: typing and sending open the pop-up instead of sending; text is kept", async ({ page }) => {
    const w = world();
    await openChat(page, w, OPUS);
    // Typing straight away (focus via keyboard shortcut path is the same check).
    await composer(page).fill("Write the release notes");
    await expect(dialog(page)).toBeVisible();
    await dialog(page).getByRole("button", { name: "Not now" }).click();
    await expect(composer(page)).toHaveValue("Write the release notes");

    // Dismissed: no more pop-ups while typing; a note with a way back.
    await composer(page).press("End");
    await composer(page).pressSequentially(" now");
    await expect(dialog(page)).toHaveCount(0);
    const note = page.getByRole("status").filter({ hasText: "Choose a JobShout subscription or add your own API key to start chatting." });
    await expect(note).toBeVisible();

    // Sending still opens the pop-up rather than sending.
    await composer(page).press("Enter");
    await expect(dialog(page)).toBeVisible();
    expect(w.streamBodies).toHaveLength(0);
    await page.keyboard.press("Escape");
    await expect(composer(page)).toHaveValue("Write the release notes now");

    // "Set up access" reopens it.
    await note.getByRole("button", { name: "Set up access" }).click();
    await expect(dialog(page)).toBeVisible();
  });

  test("saving a valid key unlocks the chat and sends the typed message", async ({ page }) => {
    const w = world({ turns: ["ok"] });
    await openChat(page, w, OPUS);
    await composer(page).fill("Plan the sprint");
    await expect(dialog(page)).toBeVisible();
    await page.keyboard.press("Escape");
    await composer(page).press("Enter");
    await dialog(page).getByLabel("Anthropic (Claude) API key").fill(["sk", "ant", "fixture", "wxyz"].join("-"));
    await dialog(page).getByRole("button", { name: "Save and test" }).click();
    await expect(page.getByText("You're all set. Your Anthropic (Claude) key is working.")).toBeVisible();
    await expect(dialog(page)).toHaveCount(0);
    await expect.poll(() => w.streamBodies.length).toBe(1);
    expect(w.streamBodies[0]).toMatchObject({ content: "Plan the sprint", ...OPUS });
  });

  test("switching model checks access again", async ({ page }) => {
    const w = world();
    await openChat(page, w, GPT);
    await composer(page).click();
    await expect(dialog(page)).toHaveCount(0);
    await page.locator("#chat-model").selectOption(`${OPUS.provider}\u0000${OPUS.model}`);
    await expect(dialog(page)).toBeVisible();
    await page.keyboard.press("Escape");
    await page.locator("#chat-model").selectOption(`${GPT.provider}\u0000${GPT.model}`);
    await composer(page).click();
    await expect(dialog(page)).toHaveCount(0);
  });

  test("subscribed but the model needs a higher plan: says so and offers an upgrade", async ({ page }) => {
    const w = world({
      enforcement: "on",
      subscription: { plan_code: "pro", status: "active", source: "stripe", active: true },
    });
    w.decisions["claude/claude-opus-5-5"] = { allowed: false, reason: "PLAN_UPGRADE_REQUIRED", required_plan: "pro_plus", access_type: "subscription" };
    await openChat(page, w, OPUS);
    await composer(page).click();
    await expect(dialog(page).getByRole("heading", { name: "I have a JobShout subscription" })).toBeVisible();
    await expect(dialog(page)).toContainText("Your plan doesn't include claude-opus-5-5. JobShout Pro Plus does.");
    await expect(dialog(page).getByRole("link", { name: "Upgrade plan" })).toBeVisible();
  });

  test("not subscribed: the benefit line and a way to subscribe; Get key link is safe", async ({ page }) => {
    const w = world();
    await openChat(page, w, OPUS);
    await composer(page).click();
    await expect(dialog(page)).toContainText("All frontier models included, no keys to manage.");
    await expect(dialog(page).getByRole("link", { name: "Get JobShout subscription" })).toBeVisible();
    const link = dialog(page).getByTestId("get-key-claude");
    await expect(link).toHaveAttribute("target", "_blank");
    await expect(link).toHaveAttribute("rel", "noopener noreferrer");
  });

  test("self-hosted default model: free allowance shown, then subscribe only (no key option)", async ({ page }) => {
    // Under the allowance: chat works, with a quiet line under the box.
    const w = world({ enforcement: "on", turns: ["ok"] });
    w.decisions["ollama/"] = { allowed: true, access_type: "subscription", key_source: "platform", free_allowance: true, limit: 50, used: 7 };
    await openChat(page, w, null);
    await expect(page.getByText("Free plan: 7 of 50 requests used this month.")).toBeVisible();
    await composer(page).fill("Hello");
    await composer(page).press("Enter");
    await expect(page.getByText("Here is your answer.").first()).toBeVisible();
    await expect(dialog(page)).toHaveCount(0);
  });

  test("self-hosted allowance used up: pop-up offers JobShout Basic, no API key; text kept", async ({ page }) => {
    const w = world({ enforcement: "on" });
    w.decisions["ollama/"] = {
      allowed: false, reason: "SUBSCRIPTION_REQUIRED", required_plan: "basic", access_type: "subscription", limit: 50, used: 50,
    };
    await openChat(page, w, null);
    await composer(page).fill("Draft the weekly update");
    await expect(dialog(page)).toBeVisible();
    await expect(dialog(page).getByText("To use the JobShout assistant, choose one of these options.")).toBeVisible();
    await expect(dialog(page)).toContainText("JobShout Basic covers JobShout's own AI models");
    await expect(dialog(page)).toContainText("You've used this month's 50 free requests.");
    await expect(dialog(page).getByRole("heading", { name: "Use my own API key" })).toHaveCount(0);
    await expect(dialog(page)).toContainText("there's no API key to add");
    await composer(page).press("Enter").catch(() => undefined);
    expect(w.streamBodies).toHaveLength(0);
    await page.keyboard.press("Escape");
    await expect(composer(page)).toHaveValue("Draft the weekly update");
  });

  test("going to subscribe keeps the typed chat message", async ({ page }) => {
    const w = world({ enforcement: "on" });
    w.decisions["ollama/"] = { allowed: false, reason: "SUBSCRIPTION_REQUIRED", required_plan: "basic", access_type: "subscription" };
    await openChat(page, w, null);
    await composer(page).fill("Keep me");
    await dialog(page).getByRole("link", { name: "Get JobShout subscription" }).click();
    await page.waitForURL(/models|llm|providers/);
    await page.goto("/chat");
    await expect(composer(page)).toHaveValue("Keep me");
  });

  test("Claude on AWS Bedrock is its own provider; its pop-up offers the subscription only", async ({ page }) => {
    const BEDROCK = { provider: "bedrock", model: "eu.anthropic.claude-haiku-4-5-20251001-v1:0" };
    const w = world({ enforcement: "on" });
    w.decisions[`bedrock/${BEDROCK.model}`] = { allowed: false, reason: "SUBSCRIPTION_REQUIRED", required_plan: "pro", access_type: "subscription" };
    await openChat(page, w, null);
    // Listed under its own heading, beside Claude on Anthropic's API.
    await expect(page.locator('#chat-model optgroup[label="AWS Bedrock · Claude"] option')).toHaveCount(1);
    await expect(page.locator('#chat-model optgroup[label="Anthropic · Claude"] option')).toHaveCount(2);
    await page.locator("#chat-model").selectOption(`${BEDROCK.provider}\u0000${BEDROCK.model}`);
    await expect(dialog(page)).toBeVisible();
    await expect(dialog(page).getByRole("heading", { name: "Get JobShout subscription" })).toBeVisible();
    await expect(dialog(page).getByRole("heading", { name: "Use my own API key" })).toHaveCount(0);
    await expect(dialog(page)).toContainText("Claude on AWS Bedrock runs on JobShout's AWS account");
  });
});
