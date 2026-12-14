import { test, expect, type Page } from "@playwright/test";
import { mockApi, world, type World } from "./model-access-fixtures";

/**
 * Ask AI, the access pop-up, limit messages and one-click alternatives.
 * Every API call is answered from fixtures (no backend), so these check the
 * UI's behaviour, not a server's data.
 */

async function openDashboard(page: Page, w: World) {
  await mockApi(page, w);
  await page.addInitScript(() => {
    localStorage.setItem("access_token", "fixture-token");
  });
  await page.goto("/panel/dashboard");
  await expect(page.getByTestId("ask-ai")).toBeVisible();
}

async function pick(page: Page, provider: string, model: string) {
  await page.getByLabel("Model", { exact: true }).selectOption(`${provider}\u0000${model}`);
}

test.describe("Ask AI", () => {
  test("lists models grouped by provider, with a manage link", async ({ page }) => {
    const w = world();
    await openDashboard(page, w);
    const select = page.getByLabel("Model", { exact: true });
    await expect(select.locator("optgroup")).toHaveCount(4);
    await expect(select.locator('optgroup[label="Anthropic · Claude"] option')).toHaveCount(2);
    await expect(select.locator("option", { hasText: "Locked · claude-opus-5-5" })).toHaveCount(1);
    await expect(page.getByRole("link", { name: "Manage models & keys" })).toHaveAttribute("href", "/panel/llm-providers");
  });

  test("preview (limits not enforced): no Locked labels, and the banner and sidebar agree on credits", async ({ page }) => {
    const w = world({
      enforcement: "log",
      decisions: {
        "claude/claude-opus-5-5": { allowed: false, reason: "OWN_KEY_MISSING", access_type: "subscription" },
        "openai/gpt-5.5": { allowed: false, reason: "SUBSCRIPTION_REQUIRED", required_plan: "pro", access_type: "subscription" },
        "ollama/": { allowed: false, reason: "PLAN_LIMIT_REACHED", access_type: "subscription", limit: 50, used: 87 },
      },
    });
    await mockApi(page, w);
    await page.route("**/api/v1/model-access/usage", (r) =>
      r.fulfill({ json: { meters: [{ kind: "text", provider: "ollama", model: "*", limit: 50, used: 87, reset_at: "2027-01-01T00:00:00Z" }] } })
    );
    await page.addInitScript(() => localStorage.setItem("access_token", "fixture-token"));
    await page.goto("/panel/dashboard");
    const select = page.getByLabel("Model", { exact: true });
    await expect(select.locator("option", { hasText: "gpt-5.5" })).toHaveCount(1);
    // A plan lock that isn't enforced is not a lock.
    await expect(select.locator("option", { hasText: "Locked · gpt-5.5" })).toHaveCount(0);
    // An own-key lock still is: sending to it really fails.
    await expect(select.locator("option", { hasText: "Locked · claude-opus-5-5" })).toHaveCount(1);
    // Same numbers in both places, and no "used up" while chat still works.
    await expect(page.getByTestId("ask-ai-quota")).toContainText("You've used 87 of this month's 50 Free credits");
    await expect(page.getByTestId("ask-ai-quota")).toContainText("Limits aren't enforced during the preview");
    const card = page.getByTestId("sidebar-credits");
    await expect(card).toContainText("87");
    await expect(card).toContainText("/ 50");
    await expect(card).toContainText("37 over (not enforced)");
  });

  test("enforced: plan locks are labelled, but never the model already chosen", async ({ page }) => {
    const w = world({
      enforcement: "on",
      decisions: {
        "openai/gpt-5.5": { allowed: false, reason: "SUBSCRIPTION_REQUIRED", required_plan: "pro", access_type: "subscription" },
      },
    });
    await openDashboard(page, w);
    const select = page.getByLabel("Model", { exact: true });
    await expect(select.locator("option", { hasText: "Locked · gpt-5.5" })).toHaveCount(1);
    await page.evaluate(() => sessionStorage.setItem("jobshout.askAi.accessPopupShown", "1"));
    await pick(page, "openai", "gpt-5.5");
    await expect(select.locator("option", { hasText: "Locked · gpt-5.5" })).toHaveCount(0);
  });

  test("a model with access sends straight to Chat on that model, no pop-up", async ({ page }) => {
    const w = world({ turns: ["ok"] });
    await openDashboard(page, w);
    await page.getByLabel("Your question").fill("What is a sprint?");
    await pick(page, "openai", "gpt-5.5");
    await page.getByRole("button", { name: "Send" }).click();
    await expect(page).toHaveURL(/\/chat/);
    await expect(page.getByText("Here is your answer.").first()).toBeVisible();
    expect(w.streamBodies[0]).toMatchObject({ content: "What is a sprint?", provider: "openai", model: "gpt-5.5" });
    await expect(page.getByTestId("access-dialog")).toHaveCount(0);
  });

  test("remembers the last model used", async ({ page }) => {
    const w = world();
    await openDashboard(page, w);
    await pick(page, "openai", "gpt-5.5");
    await page.reload();
    await expect(page.getByLabel("Model", { exact: true })).toHaveValue("openai\u0000gpt-5.5");
  });

  test("pop-up only without access, keeps the text, once per session", async ({ page }) => {
    const w = world();
    await openDashboard(page, w);
    await page.getByLabel("Your question").fill("Summarise my week");
    await pick(page, "claude", "claude-opus-5-5");
    await page.getByRole("button", { name: "Send" }).click();

    const dialog = page.getByTestId("access-dialog");
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole("heading", { name: "How would you like to chat with AI?" })).toBeVisible();
    await expect(dialog.getByText("To use claude-opus-5-5, choose one of these options.")).toBeVisible();
    await expect(dialog.getByRole("heading", { name: "Get JobShout subscription" })).toBeVisible();
    await expect(dialog.getByRole("heading", { name: "Use my own API key" })).toBeVisible();
    // ESC closes; the typed text is still there.
    await page.keyboard.press("Escape");
    await expect(dialog).toHaveCount(0);
    await expect(page.getByLabel("Your question")).toHaveValue("Summarise my week");

    // Second time this session: an inline note, not the pop-up.
    await page.getByRole("button", { name: "Send" }).click();
    await expect(page.getByRole("status").filter({ hasText: "You don't have access to claude-opus-5-5 yet" })).toBeVisible();
    await expect(dialog).toHaveCount(0);
    expect(w.streamBodies).toHaveLength(0);
  });

  test("adding a working key unlocks and sends the kept message", async ({ page }) => {
    const w = world({ turns: ["ok"] });
    await openDashboard(page, w);
    await page.getByLabel("Your question").fill("Draft a release note");
    await pick(page, "claude", "claude-opus-5-5");
    await page.getByRole("button", { name: "Send" }).click();
    const dialog = page.getByTestId("access-dialog");
    await dialog.getByLabel("Anthropic (Claude) API key").fill(["sk", "ant", "fixture", "wxyz"].join("-"));
    await dialog.getByRole("button", { name: "Save and test" }).click();
    await expect(page).toHaveURL(/\/chat/);
    await expect.poll(() => w.streamBodies.length).toBe(1);
    expect(w.streamBodies[0]).toMatchObject({ content: "Draft a release note", provider: "claude", model: "claude-opus-5-5" });
  });

  test("Get key link opens the provider in a new tab safely", async ({ page }) => {
    const w = world();
    await openDashboard(page, w);
    await pick(page, "claude", "claude-opus-5-5");
    const link = page.getByTestId("get-key-claude");
    await expect(link).toHaveAttribute("href", "https://platform.claude.com/settings/keys");
    await expect(link).toHaveAttribute("target", "_blank");
    await expect(link).toHaveAttribute("rel", "noopener noreferrer");
    await link.hover();
    await expect(page.getByRole("tooltip")).toContainText('Keys start with "sk-ant-"');
  });

  test("bottom sheet on a phone", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const w = world();
    await openDashboard(page, w);
    await page.getByLabel("Your question").fill("Hi");
    await pick(page, "claude", "claude-opus-5-5");
    await page.getByRole("button", { name: "Send" }).click();
    const box = await page.getByTestId("access-dialog").boundingBox();
    expect(box).not.toBeNull();
    expect(Math.round(box!.y + box!.height)).toBe(844);
    expect(Math.round(box!.width)).toBe(390);
  });
});

test.describe("Limit messages and alternatives", () => {
  for (const [code, title] of [
    ["PLAN_LIMIT_REACHED", "You've reached this month's limit for this model"],
    ["PROVIDER_QUOTA_EXCEEDED", "This model's usage limit is reached"],
    ["RATE_LIMITED", "This model is busy right now"],
    ["MODEL_UNAVAILABLE", "This model isn't available right now"],
  ] as const) {
    test(`${code}: plain message, never a raw error`, async ({ page }) => {
      const w = world({ turns: [code] });
      await openDashboard(page, w);
      await page.getByLabel("Your question").fill("Hello");
      await pick(page, "openai", "gpt-5.5");
      await page.getByRole("button", { name: "Send" }).click();
      const notice = page.getByTestId("model-error");
      await expect(notice).toBeVisible();
      await expect(notice).toHaveAttribute("data-code", code);
      await expect(notice).toContainText(title);
      if (code === "PLAN_LIMIT_REACHED") await expect(notice).toContainText("It resets on");
      if (code === "RATE_LIMITED") await expect(notice).toContainText("about 7 seconds");
      if (code === "PROVIDER_QUOTA_EXCEEDED") await expect(notice).toContainText("Your account with this provider is out of credit");
      const body = await page.locator("body").innerText();
      expect(body).not.toMatch(/rate_limit_error|insufficient_quota|HTTP \d{3}|status \d{3}/i);
      await expect(notice.getByTestId("continue-with")).toHaveCount(3);
    });
  }

  test("one click switches the model and resends the message", async ({ page }) => {
    const w = world({ turns: ["PLAN_LIMIT_REACHED", "ok"] });
    await openDashboard(page, w);
    await page.getByLabel("Your question").fill("Plan my sprint");
    await pick(page, "openai", "gpt-5.5");
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("button", { name: "Continue with Claude · claude-sonnet-5-5" }).click();
    await expect.poll(() => w.streamBodies.length).toBe(2);
    expect(w.streamBodies[1]).toMatchObject({ content: "Plan my sprint", provider: "claude", model: "claude-sonnet-5-5" });
    await expect(page.getByText("Here is your answer.").first()).toBeVisible();
    await expect(page.getByTestId("model-error")).toHaveCount(0);
  });

  test("no alternatives: offers upgrade or adding a key", async ({ page }) => {
    const w = world({ turns: ["PLAN_LIMIT_REACHED"], alternatives: [] });
    await openDashboard(page, w);
    await page.getByLabel("Your question").fill("Hello");
    await pick(page, "openai", "gpt-5.5");
    await page.getByRole("button", { name: "Send" }).click();
    const notice = page.getByTestId("model-error");
    await expect(notice).toContainText("No other model is available to you right now.");
    await expect(notice.getByRole("link", { name: "Upgrade plan" })).toBeVisible();
    await expect(notice.getByRole("link", { name: "Add your own key" })).toBeVisible();
  });

  test("usage warning from 80%", async ({ page }) => {
    const w = world();
    await openDashboard(page, w);
    await pick(page, "openai", "gpt-5.5");
    await expect(page.getByTestId("ask-ai").getByText("You've used over 80% of this allowance.")).toBeVisible();
  });
});
