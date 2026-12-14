import { test, expect } from "@playwright/test";
import { readFile } from "fs/promises";
import { registerViaAPI, loginViaUI, navigateTo } from "./helpers";

let creds: { email: string; password: string; token: string };

test.describe("Agents (All agents + profile)", () => {
  test.beforeAll(async () => {
    creds = await registerViaAPI("agents");
  });

  test.beforeEach(async ({ page }) => {
    await loginViaUI(page, creds.email, creds.password);
  });

  test("old /agents route lands on All agents", async ({ page }) => {
    await navigateTo(page, "/agents");
    await page.waitForURL("**/panel/agents**", { timeout: 10_000 });
    await expect(page.locator("h1")).toContainText("Agents");
  });

  test("create agent via dialog", async ({ page }) => {
    await navigateTo(page, "/panel/agents");

    await page.click('button:has-text("New agent")');
    await expect(page.locator('[role="dialog"]')).toBeVisible();

    await page.fill("#agent-name", "Playwright Test Agent");
    await page.fill("#agent-role", "e2e-tester");
    await page.fill("#agent-description", "Created by Playwright E2E test");
    // The model list is environment-dependent; assert on structure and pick
    // the last real option.
    const modelPicker = page.locator("#agent-model");
    await expect(modelPicker).toBeVisible();
    const optionCount = await modelPicker.locator("option").count();
    expect(optionCount).toBeGreaterThan(0);
    await modelPicker.selectOption({ index: optionCount - 1 });

    await page.fill(
      "#agent-system-prompt",
      "You are a test agent for E2E testing.",
    );

    await page.click('button[type="submit"]:has-text("Create Agent")');

    await expect(page.locator('[role="dialog"]')).not.toBeVisible({
      timeout: 5_000,
    });

    // Agent should appear on the Agents page
    await expect(
      page.locator("text=Playwright Test Agent").first(),
    ).toBeVisible({ timeout: 5_000 });
  });

  test("agent row opens its profile", async ({ page }) => {
    await navigateTo(page, "/panel/agents");
    await expect(page.locator("text=e2e-tester").first()).toBeVisible({
      timeout: 5_000,
    });

    await page.getByRole("link", { name: "Playwright Test Agent" }).first().click();
    await page.waitForURL("**/panel/agents/**", { timeout: 5_000 });
    await expect(page.getByRole("button", { name: "Overview" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Export" })).toBeVisible();
    await expect(page.getByRole("navigation", { name: "Breadcrumb" })).toContainText(
      "Playwright Test Agent"
    );
  });

  test("profile primary actions: Run, Ask in chat, New task", async ({ page }) => {
    await navigateTo(page, "/panel/agents");
    await page.getByRole("link", { name: "Playwright Test Agent" }).first().click();
    await page.waitForURL("**/panel/agents/**", { timeout: 5_000 });

    const actions = page.getByRole("group", { name: "Primary agent actions" });
    await expect(actions.getByRole("button", { name: "Run" })).toBeVisible();
    await expect(actions.getByRole("link", { name: "Ask in chat" })).toBeVisible();
    await expect(actions.getByRole("link", { name: "New task" })).toBeVisible();
    // Custom agents have no Workspace product UI — that CTA is for builtins.
    await expect(actions.getByRole("link", { name: "Workspace" })).toHaveCount(0);

    await expect(page.getByRole("navigation", { name: "Configure agent" })).toBeVisible();
    await expect(
      page.getByRole("navigation", { name: "Configure agent" }).getByRole("button", { name: "Models" }),
    ).toBeVisible();
  });

  test("Ask in chat prefills the composer", async ({ page }) => {
    await navigateTo(page, "/panel/agents");
    await page.getByRole("link", { name: "Playwright Test Agent" }).first().click();
    await page.waitForURL("**/panel/agents/**", { timeout: 5_000 });

    await page.getByRole("group", { name: "Primary agent actions" })
      .getByRole("link", { name: "Ask in chat" })
      .click();
    await page.waitForURL("**/chat**", { timeout: 10_000 });
    await expect(page.locator("#chat-composer")).toHaveValue(
      /Help me work with Playwright Test Agent/,
    );
  });

  test("specialist with a Workspace client opens on Workspace", async ({ page }) => {
    const res = await fetch(
      `${process.env.E2E_API_URL ?? "http://localhost:8090/api/v1"}/agents?per_page=100`,
      { headers: { Authorization: `Bearer ${creds.token}` } },
    );
    const mail = (await res.json()).data.find(
      (a: { metadata?: { builtin?: string } }) => a.metadata?.builtin === "mail",
    );
    expect(mail?.id).toBeTruthy();

    await navigateTo(page, "/panel/agents");
    await page.getByRole("link", { name: mail.name }).first().click();
    await page.waitForURL(new RegExp(`/panel/agents/${mail.id}\\?tab=workspace`), {
      timeout: 10_000,
    });
    const actions = page.getByRole("group", { name: "Primary agent actions" });
    await expect(actions.getByRole("link", { name: "Workspace" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Workspace", exact: true })).toHaveAttribute(
      "aria-current",
      "page",
    );
  });

  test("create agent validation - empty name shows error", async ({
    page,
  }) => {
    await navigateTo(page, "/panel/agents");

    await page.click('button:has-text("New agent")');
    await expect(page.locator('[role="dialog"]')).toBeVisible();

    await page.fill("#agent-role", "tester");
    await page.click('button[type="submit"]:has-text("Create Agent")');

    // Dialog should remain open (validation failed)
    await expect(page.locator('[role="dialog"]')).toBeVisible();
  });

  test("import is on All agents, export on the profile", async ({ page }) => {
    await navigateTo(page, "/panel/agents");
    await expect(page.getByRole("button", { name: "Import", exact: true })).toBeVisible();

    await page.getByRole("link", { name: "Playwright Test Agent" }).first().click();
    await expect(page.getByRole("button", { name: "Export" })).toBeVisible();
  });

  test("agents page: cards, categories, search, pins and list view", async ({ page }) => {
    await navigateTo(page, "/panel/agents");
    await expect(page.getByRole("navigation", { name: "Breadcrumb" })).toContainText("Home");
    await expect(page.getByRole("navigation", { name: "Breadcrumb" })).toContainText("Agents");
    // The top bar is the same as on every page (+ New, Run a task); the page adds New agent.
    await expect(page.getByRole("button", { name: "New: chat, agent or task" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Run a task" })).toHaveCount(1);

    // Seeded agents are categorised from their names: the Article Writer is Content.
    const chips = page.getByRole("group", { name: "Categories" });
    await expect(chips.getByRole("button", { name: /^All \d+$/ })).toHaveAttribute("aria-pressed", "true");
    await chips.getByRole("button", { name: /^Content \d+$/ }).click();
    await expect(page.getByRole("link", { name: "Article Writer", exact: true })).toBeVisible();

    // An empty result offers Clear filters, which resets search and category.
    await page.getByPlaceholder('Search agents, e.g. "invoices" or "blog post"').fill("zzz-no-such-agent");
    await expect(page.getByText("No agents match that.")).toBeVisible();
    await page.getByRole("button", { name: "Clear filters" }).click();
    await expect(page.getByText(/^\d+ of \d+ agents$/)).toBeVisible();
    await expect(chips.getByRole("button", { name: /^All \d+$/ })).toHaveAttribute("aria-pressed", "true");

    // A never-run agent invites a first try.
    await expect(page.getByText("✨ New — try it").first()).toBeVisible();

    // Pinning moves an agent into the Pinned section, and it survives a reload.
    await page.getByRole("button", { name: "Pin Playwright Test Agent" }).click();
    const pinnedSection = page.getByRole("region", { name: "⭐ Pinned" });
    await expect(pinnedSection.getByRole("link", { name: "Playwright Test Agent" })).toBeVisible();
    await page.reload();
    await expect(pinnedSection.getByRole("link", { name: "Playwright Test Agent" })).toBeVisible();
    await page.getByRole("button", { name: "Unpin Playwright Test Agent" }).click();
    await expect(pinnedSection).toHaveCount(0);

    // List view shows the same agents, one row each.
    await page.getByRole("button", { name: "List" }).click();
    await expect(page.getByRole("link", { name: "Playwright Test Agent" }).first()).toBeVisible();
    await page.getByRole("button", { name: "Cards" }).click();
  });

  test("export downloads a package without org_id or secrets", async ({
    page,
  }) => {
    await navigateTo(page, "/panel/agents");
    await page.getByRole("link", { name: "Playwright Test Agent" }).first().click();
    await expect(page.getByRole("button", { name: "Export" })).toBeVisible();

    const [download] = await Promise.all([
      page.waitForEvent("download"),
      page.getByRole("button", { name: "Export" }).click(),
    ]);
    expect(download.suggestedFilename()).toMatch(/\.jobshout-agent\.json$/);
    const path = await download.path();
    expect(path).toBeTruthy();
    const raw = await readFile(path!, "utf8");
    expect(raw).not.toContain('"org_id"');
    const pkg = JSON.parse(raw) as {
      kind: string;
      schema_version: number;
      agent: { name: string; engine_config?: Record<string, unknown> };
      warnings?: string[];
    };
    expect(pkg.kind).toBe("jobshout.agent");
    expect(pkg.schema_version).toBe(1);
    expect(pkg.agent.name).toBe("Playwright Test Agent");
    expect(JSON.stringify(pkg.agent.engine_config ?? {})).not.toMatch(
      /api_key|secret|token|password/i,
    );
    expect(pkg.warnings?.length).toBeGreaterThan(0);
  });

  test("import rejects invalid files then creates a custom agent", async ({
    page,
  }) => {
    await navigateTo(page, "/panel/agents");
    await page.getByRole("button", { name: "Import", exact: true }).click();
    await expect(page.getByRole("dialog", { name: "Import agent" })).toBeVisible();

    await page.locator("#agent-pack-file").setInputFiles({
      name: "broken.json",
      mimeType: "application/json",
      buffer: Buffer.from("{"),
    });
    await expect(
      page.getByRole("dialog").getByText("That file is not valid JSON."),
    ).toBeVisible();

    await page.locator("#agent-pack-file").setInputFiles({
      name: "wrong-kind.json",
      mimeType: "application/json",
      buffer: Buffer.from(
        JSON.stringify({
          kind: "nope",
          schema_version: 1,
          agent: { name: "X", role: "Y" },
        }),
      ),
    });
    await expect(
      page.getByRole("dialog").getByText("not a JobShout agent package"),
    ).toBeVisible();

    const name = `Imported Pack Agent ${Date.now()}`;
    await page.locator("#agent-pack-file").setInputFiles({
      name: "pack.jobshout-agent.json",
      mimeType: "application/json",
      buffer: Buffer.from(
        JSON.stringify({
          kind: "jobshout.agent",
          schema_version: 1,
          agent: {
            name,
            role: "QA",
            description: "Imported by Playwright",
            system_prompt: "You verify imports.",
          },
          tools: ["http_request"],
        }),
      ),
    });
    await expect(page.getByRole("dialog").getByText(name)).toBeVisible({
      timeout: 10_000,
    });
    await expect(
      page.getByRole("dialog").getByRole("button", { name: "Import", exact: true }),
    ).toBeEnabled();
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "Import", exact: true })
      .click();
    await expect(page.getByRole("dialog", { name: "Import agent" })).not.toBeVisible({
      timeout: 10_000,
    });
    await expect(page).toHaveURL(/\/panel\/agents\/[0-9a-f-]{36}/);
    await expect(page.getByRole("heading", { name })).toBeVisible({
      timeout: 5_000,
    });
    await expect(page.getByRole("button", { name: "Remove" })).toBeVisible();
    page.once("dialog", (dialog) => dialog.accept());
    await page.getByRole("button", { name: "Remove" }).click();
    await expect(page.getByRole("heading", { name })).not.toBeVisible({
      timeout: 8_000,
    });
  });

  test("import of a seeded specialist shows overlay confirm copy", async ({
    page,
  }) => {
    await navigateTo(page, "/panel/agents");
    await page.getByRole("button", { name: "Import", exact: true }).click();
    await page.locator("#agent-pack-file").setInputFiles({
      name: "mail.jobshout-agent.json",
      mimeType: "application/json",
      buffer: Buffer.from(
        JSON.stringify({
          kind: "jobshout.agent",
          schema_version: 1,
          agent: {
            name: "Mail Agent",
            role: "Mail",
            builtin: "mail",
            system_prompt: "You draft mail after import.",
          },
        }),
      ),
    });
    await expect(
      page.getByRole("dialog").getByText(/already has Mail Agent/i).first(),
    ).toBeVisible({ timeout: 10_000 });
    await expect(
      page.getByRole("dialog").getByText(/cannot be undone from this dialog/i).first(),
    ).toBeVisible();
    await expect(page.getByRole("button", { name: "Update agent" })).toBeEnabled();
    await page.getByRole("button", { name: "Cancel" }).click();
  });

  test("old Task Manager link opens the specialist's workspace, with export and no remove", async ({ page }) => {
    await navigateTo(page, "/panel/task-manager?agent=mail");
    await page.waitForURL(/\/panel\/agents\/[0-9a-f-]{36}\?tab=workspace/, { timeout: 15_000 });
    await expect(page.getByRole("heading", { name: "Mail Agent" })).toBeVisible({
      timeout: 10_000,
    });
    await expect(page.getByRole("button", { name: "Export" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Remove" })).toHaveCount(0);
  });
});
