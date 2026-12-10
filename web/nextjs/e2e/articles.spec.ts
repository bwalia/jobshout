import { test, expect } from "@playwright/test";
import { createProjectViaAPI, registerViaAPI, loginViaUI, navigateTo } from "./helpers";

const API_URL = process.env.E2E_API_URL ?? "http://localhost:8090/api/v1";

let creds: { email: string; password: string; token: string };

test.describe("Articles", () => {
  test.beforeAll(async () => {
    creds = await registerViaAPI("articles");
    // Each article launched from the dialog is a task filed under a project.
    await createProjectViaAPI(creds.token);
  });

  test.beforeEach(async ({ page }) => {
    await loginViaUI(page, creds.email, creds.password);
  });

  // The Article Writer is seeded for every new organization, so a brand-new
  // account has something on the dashboard rather than an empty state.
  test("a new org gets the built-in Article Writer agent", async ({ page }) => {
    await expect(page.getByText("Article Writer").first()).toBeVisible({
      timeout: 5_000,
    });

    const res = await fetch(`${API_URL}/agents`, {
      headers: { Authorization: `Bearer ${creds.token}` },
    });
    const body = await res.json();
    const writer = body.data.find(
      (a: { metadata?: Record<string, string> }) =>
        a.metadata?.builtin === "article_writer",
    );
    expect(writer).toBeTruthy();
    // 'active' is what puts it in the dashboard's Active Agents grid.
    expect(writer.status).toBe("active");
  });

  test("articles page loads with an empty state", async ({ page }) => {
    await navigateTo(page, "/articles");
    // The Article Writer's workspace tab on its agent profile.
    await page.waitForURL(/\/panel\/agents\/[0-9a-f-]{36}\?tab=workspace/, { timeout: 15_000 });
    await expect(page.locator("h1")).toContainText("Article Writer");
    await expect(page.getByText("No articles yet.")).toBeVisible({
      timeout: 5_000,
    });
  });

  test("the generate dialog takes one brief per article", async ({ page }) => {
    await navigateTo(page, "/articles");
    await page.getByRole("button", { name: "Write articles" }).first().click();

    // Nothing typed yet, so there is nothing to write.
    const submit = page.getByRole("button", { name: "Write", exact: true });
    await expect(submit).toBeDisabled();

    // One box per article, each with its own topic and context, rather than
    // one textarea split on newlines.
    await page.getByLabel("Topic").first().fill("First topic");
    await page
      .getByLabel("Context (optional)")
      .first()
      .fill("For platform engineers.");
    await expect(page.getByText("1 article", { exact: true })).toBeVisible();
    await expect(submit).toBeEnabled();

    await page.getByRole("button", { name: "+ Add another article" }).click();
    await page.getByLabel("Topic").nth(1).fill("Second topic");
    await expect(page.getByText("2 articles")).toBeVisible();

    // A row can be taken back out.
    await page.getByRole("button", { name: "Remove article 2" }).click();
    await expect(page.getByText("1 article", { exact: true })).toBeVisible();
  });

  // Generation needs a reachable LLM, so this drives the run through the API
  // and asserts the UI renders what came back — the parts that are ours.
  test("a completed run renders both the article and its markdown", async ({
    page,
  }) => {
    // Real generation against a real model; well past the default 60s.
    test.setTimeout(180_000);

    const start = await fetch(`${API_URL}/blogs/generate`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        Authorization: `Bearer ${creds.token}`,
      },
      body: JSON.stringify({
        briefs: [{ topic: "End to end article test" }],
      }),
    });
    expect(start.status).toBe(202);
    const run = await start.json();

    // The run is asynchronous; wait for it to settle before asserting. The
    // budget is generous because a large model that is not already resident
    // has to load before it emits anything.
    let final = run;
    for (let i = 0; i < 120 && final.status === "running"; i++) {
      await new Promise((r) => setTimeout(r, 1_000));
      final = await fetch(`${API_URL}/blogs/runs/${run.id}`, {
        headers: { Authorization: `Bearer ${creds.token}` },
      }).then((r) => r.json());
    }
    test.skip(
      final.status !== "completed",
      `generation did not complete (${final.status}) — needs a reachable LLM`,
    );

    await page.goto(`/articles/${run.id}`);

    await expect(page.getByText("End to end article test").first()).toBeVisible({
      timeout: 10_000,
    });
    // Every step in the trace should have finished.
    await expect(page.getByText("Queued")).toBeVisible();
    await expect(page.getByText(/Generated \d+ article/)).toBeVisible();

    // The rendered view produces real headings, not escaped markdown.
    await expect(page.locator("article h1").first()).toBeVisible();
    await expect(page.getByText("# End to end")).toHaveCount(0);

    // The raw view shows the markdown source verbatim.
    await page.getByRole("button", { name: "Markdown" }).click();
    await expect(page.locator("pre").first()).toContainText("#");
  });

  test("publish is unavailable when the CMS is not configured", async ({
    page,
  }) => {
    const config = await fetch(`${API_URL}/blogs/config`, {
      headers: { Authorization: `Bearer ${creds.token}` },
    }).then((r) => r.json());
    test.skip(config.can_publish, "The CMS is configured on this server");

    const start = await fetch(`${API_URL}/blogs/generate`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        Authorization: `Bearer ${creds.token}`,
      },
      body: JSON.stringify({ briefs: [{ topic: "Publish gating test" }] }),
    });
    const run = await start.json();

    await page.goto(`/articles/${run.id}`);
    await expect(
      page.getByText("Publishing is unavailable"),
    ).toBeVisible({ timeout: 10_000 });
    await expect(
      page.getByRole("button", { name: /Send to CMS/ }),
    ).toBeDisabled();
  });
});
