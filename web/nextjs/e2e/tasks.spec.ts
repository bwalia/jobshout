import { test, expect, type Page, type Route } from "@playwright/test";
import { signIn, world } from "./model-access-fixtures";

/**
 * The Jobs menu (formerly "Tasks"). Every API call is answered from fixtures, so these
 * check the page's behaviour: tabs and counts, buttons per status, confirms,
 * optimistic updates and rollback, bulk actions, details, and the old board
 * links being sent on to Projects.
 */

const now = () => new Date().toISOString();
const minsAgo = (m: number) => new Date(Date.now() - m * 60_000).toISOString();

type J = Record<string, unknown> & { id: string; status: string; actions: string[] };

function job(over: Partial<J> & Pick<J, "id" | "status" | "actions">): J {
  return {
    org_id: "o1",
    user_id: "u1",
    title: "Untitled",
    source: "Video Producer",
    type: "video_generation",
    can_pause: false,
    can_stop: true,
    has_checkpoint: false,
    created_at: minsAgo(5),
    updated_at: now(),
    started_at: minsAgo(5),
    ...over,
  };
}

function fixtures(): J[] {
  return [
    job({
      id: "j-run",
      title: "Generating video: Summer Hiring Promo",
      status: "running",
      progress: 60,
      progress_message: "Rendering scene 3 of 5",
      can_pause: true,
      actions: ["pause", "stop", "delete"],
    }),
    job({
      id: "j-paused",
      title: "Course: Kubernetes networking",
      source: "Course Generator",
      type: "agent_run",
      status: "paused",
      progress: 40,
      paused_at: minsAgo(2),
      actions: ["resume", "stop", "delete"],
    }),
    job({
      id: "j-done",
      title: "Weekly hiring report",
      source: "Reports",
      type: "report",
      status: "completed",
      completed_at: minsAgo(1),
      result: { url: "https://cdn.example.test/report.pdf", label: "Open report" },
      actions: ["delete"],
    }),
    job({
      id: "j-failed",
      title: "Article: Remote work trends",
      source: "Article Writer",
      type: "agent_run",
      status: "failed",
      error_message: "Gemini quota exceeded (HTTP 429)",
      completed_at: minsAgo(3),
      actions: ["retry", "delete"],
      input: { agent_id: "a1", values: { topic: "Remote work trends", words: "1200" } },
    }),
  ];
}

interface JobsWorld {
  jobs: J[];
  calls: string[];
  failNext?: string;
  empty?: boolean;
}

function counts(jobs: J[]) {
  const c: Record<string, number> = { all: jobs.length, running: 0, pending: 0, paused: 0, completed: 0, failed: 0, stopped: 0 };
  for (const j of jobs) c[j.status] = (c[j.status] ?? 0) + 1;
  return c;
}

async function mockJobs(page: Page, w: JobsWorld) {
  const json = (r: Route, body: unknown, status = 200) => r.fulfill({ status, json: body });
  await page.route(/\/api\/v1\/jobs(\?|$)/, (r) => {
    const url = new URL(r.request().url());
    const status = url.searchParams.get("status");
    const q = (url.searchParams.get("search") ?? "").toLowerCase();
    const data = w.jobs.filter(
      (j) => (!status || j.status === status) && (!q || String(j.title).toLowerCase().includes(q))
    );
    return json(r, {
      data,
      total: data.length,
      page: 1,
      limit: 25,
      total_pages: 1,
      counts: counts(w.jobs),
      sources: ["Article Writer", "Course Generator", "Reports", "Video Producer"],
    });
  });
  await page.route("**/api/v1/jobs/summary**", (r) =>
    json(r, { running: w.jobs.filter((j) => j.status === "running").length, counts: counts(w.jobs), finished: [] })
  );
  await page.route(/\/api\/v1\/jobs\/[^/]+\/events/, (r) =>
    json(r, {
      data: [
        { id: 1, kind: "status", status: "running", message: "Started", actor_name: "Test User", created_at: minsAgo(5) },
        { id: 2, kind: "progress", progress: 60, message: "Rendering scene 3 of 5", created_at: minsAgo(1) },
      ],
    })
  );
  await page.route("**/api/v1/jobs/bulk", async (r) => {
    const body = r.request().postDataJSON() as { action: string; ids: string[] };
    w.calls.push(`bulk:${body.action}:${body.ids.join(",")}`);
    for (const id of body.ids) {
      const j = w.jobs.find((x) => x.id === id);
      if (j && body.action === "stop") Object.assign(j, { status: "stopped", actions: ["delete"] });
    }
    if (body.action === "delete") w.jobs = w.jobs.filter((j) => !body.ids.includes(j.id));
    return json(r, { results: body.ids.map((id) => ({ id, ok: true })), succeeded: body.ids.length, failed: 0 });
  });
  await page.route(/\/api\/v1\/jobs\/(?!bulk|summary|clear-completed)([^/?]+)(\/(pause|resume|stop|retry))?$/, async (r) => {
    const m = new URL(r.request().url()).pathname.match(/\/jobs\/([^/]+)(?:\/(\w+))?$/)!;
    const id = m[1];
    const method = r.request().method();
    const action = method === "DELETE" ? "delete" : m[2];
    const j = w.jobs.find((x) => x.id === id);
    if (method === "GET") return j ? json(r, j) : json(r, { error: "Task not found." }, 404);
    w.calls.push(`${action}:${id}`);
    if (w.failNext === action) {
      w.failNext = undefined;
      return json(r, { error: "This task has already finished." }, 409);
    }
    if (!j) return json(r, { error: "Task not found." }, 404);
    switch (action) {
      case "pause":
        Object.assign(j, { control_requested: "pause", actions: ["stop", "delete"] });
        return json(r, j);
      case "resume":
        Object.assign(j, { status: "running", actions: ["stop", "delete"] });
        return json(r, j);
      case "stop":
        Object.assign(j, { status: "stopped", actions: ["delete"] });
        return json(r, j);
      case "retry": {
        const nj = job({ id: "j-retry", title: j.title as string, status: "running", actions: ["stop", "delete"], retry_of: id });
        w.jobs.unshift(nj);
        return json(r, nj, 201);
      }
      case "delete":
        w.jobs = w.jobs.filter((x) => x.id !== id);
        return r.fulfill({ status: 204, body: "" });
    }
    return json(r, {}, 400);
  });
}

async function openTasks(page: Page, w: JobsWorld, path = "/panel/tasks") {
  await signIn(page, world());
  await mockJobs(page, w);
  await page.goto(path);
  await expect(page.getByRole("heading", { name: "Jobs", level: 1 })).toBeVisible();
}

const row = (page: Page, id: string) => page.locator(`[data-job-id="${id}"]`);

test.describe("Tasks menu", () => {
  test("tabs show counts, and each status gets the right buttons", async ({ page }) => {
    const w: JobsWorld = { jobs: fixtures(), calls: [] };
    await openTasks(page, w);

    await expect(page.getByRole("tab", { name: /Running\s*1/ })).toBeVisible();
    await expect(page.getByRole("tab", { name: /All\s*4/ })).toBeVisible();

    const running = row(page, "j-run");
    await expect(running).toContainText("From: Video Producer");
    await expect(running.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "60");
    await expect(running).toContainText("Rendering scene 3 of 5");
    await expect(running.getByRole("button", { name: /^Pause:/ })).toBeVisible();
    await expect(running.getByRole("button", { name: /^Stop:/ })).toBeVisible();

    await expect(row(page, "j-paused").getByRole("button", { name: /^Resume:/ })).toBeVisible();
    await expect(row(page, "j-done").getByRole("link", { name: "Open report" })).toHaveAttribute(
      "href",
      "https://cdn.example.test/report.pdf"
    );
    await expect(row(page, "j-failed")).toContainText("Gemini quota exceeded");
    await expect(row(page, "j-failed").getByRole("button", { name: /^Retry:/ })).toBeVisible();
    await expect(row(page, "j-done").getByRole("button", { name: /^Pause:|^Stop:/ })).toHaveCount(0);

    await page.getByRole("tab", { name: /Failed/ }).click();
    await expect(page).toHaveURL(/status=failed/);
    await expect(page.locator("[data-job-id]")).toHaveCount(1);
  });

  test("pause shows Pausing…, stop asks first and updates the badge", async ({ page }) => {
    const w: JobsWorld = { jobs: fixtures(), calls: [] };
    await openTasks(page, w);
    const running = row(page, "j-run");

    await running.getByRole("button", { name: /^Pause:/ }).click();
    await expect(running).toContainText("Pausing…");
    await expect(page.getByText(/Pausing — it stops at its next step/)).toBeVisible();

    await running.getByRole("button", { name: /^Stop:/ }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toContainText("Are you sure? This can't be undone.");
    await dialog.getByRole("button", { name: "Cancel" }).click();
    expect(w.calls).not.toContain("stop:j-run");

    await running.getByRole("button", { name: /^Stop:/ }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Stop job" }).click();
    await expect(running.locator("[data-status]")).toHaveAttribute("data-status", "stopped");
    expect(w.calls).toContain("stop:j-run");
  });

  test("a refused action rolls back and says why", async ({ page }) => {
    const w: JobsWorld = { jobs: fixtures(), calls: [], failNext: "stop" };
    await openTasks(page, w);
    const running = row(page, "j-run");
    await running.getByRole("button", { name: /^Stop:/ }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Stop job" }).click();
    await expect(page.getByText(/Couldn't stop the job: This task has already finished/)).toBeVisible();
    await expect(running.locator("[data-status]")).toHaveAttribute("data-status", "running");
  });

  test("retry starts a new task; delete removes one after confirming", async ({ page }) => {
    const w: JobsWorld = { jobs: fixtures(), calls: [] };
    await openTasks(page, w);
    await row(page, "j-failed").getByRole("button", { name: /^Retry:/ }).click();
    await expect(page.getByText("Started again.")).toBeVisible();
    await expect(row(page, "j-retry")).toBeVisible();

    await row(page, "j-done").getByRole("button", { name: /^Delete:/ }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Delete job" }).click();
    await expect(row(page, "j-done")).toHaveCount(0);
    expect(w.calls).toEqual(["retry:j-failed", "delete:j-done"]);
  });

  test("bulk stop and delete go to the server in one call", async ({ page }) => {
    const w: JobsWorld = { jobs: fixtures(), calls: [] };
    await openTasks(page, w);
    await row(page, "j-run").getByRole("checkbox").check();
    await row(page, "j-paused").getByRole("checkbox").check();
    await expect(page.getByText("2 selected")).toBeVisible();
    await page.getByRole("button", { name: "Stop selected" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Stop jobs" }).click();
    await expect(page.getByText("Stopped 2 jobs.")).toBeVisible();
    expect(w.calls).toContain("bulk:stop:j-run,j-paused");
  });

  test("details panel shows what was asked, the history and the error", async ({ page }) => {
    const w: JobsWorld = { jobs: fixtures(), calls: [] };
    await openTasks(page, w);
    await row(page, "j-failed").getByRole("button", { name: "Article: Remote work trends", exact: true }).click();
    const panel = page.getByTestId("job-details");
    await expect(panel).toBeVisible();
    await expect(panel).toContainText("What went wrong");
    await expect(panel).toContainText("Gemini quota exceeded");
    await expect(panel).toContainText("Remote work trends");
    await expect(panel).toContainText("Rendering scene 3 of 5");
    await expect(page).toHaveURL(/job=j-failed/);
    await page.keyboard.press("Escape");
    await expect(panel).toHaveCount(0);
  });

  test("empty state, and old board links go to Projects", async ({ page }) => {
    const w: JobsWorld = { jobs: [], calls: [] };
    await openTasks(page, w);
    await expect(page.getByText("No jobs yet.")).toBeVisible();
    await expect(page.getByText("Anything you start in JobShout will appear here")).toBeVisible();

    await page.goto("/panel/tasks?task=11111111-1111-1111-1111-111111111111");
    await page.waitForURL(/\/panel\/projects\?.*board=1/);
    await expect(page).toHaveURL(/task=11111111-1111-1111-1111-111111111111/);
  });

  test("Home counts the same jobs as the Jobs page and the menu", async ({ page }) => {
    const w: JobsWorld = { jobs: fixtures(), calls: [] };
    await signIn(page, world());
    await mockJobs(page, w);
    await page.goto("/panel/dashboard");
    // 4 jobs, 1 running, 1 completed: the same numbers as the Jobs page tabs.
    const jobsCard = page.getByRole("link", { name: /^Jobs 4 1 running now/ });
    await expect(jobsCard).toHaveAttribute("href", "/panel/tasks");
    await expect(page.getByRole("link", { name: /^Jobs completed 1 / })).toHaveAttribute("href", "/panel/tasks?status=completed");
    const nav = page.getByRole("navigation", { name: "Main" });
    await expect(nav.getByRole("link", { name: "Jobs", exact: true })).toHaveAccessibleDescription("1 running");
    // Project tasks are counted separately and link to the board, not to Jobs.
    await expect(page.getByRole("link", { name: /^Project tasks / })).toHaveAttribute("href", /\/panel\/projects\?board=1/);
  });

  test("the menu shows how many tasks are running", async ({ page }) => {
    const w: JobsWorld = { jobs: fixtures(), calls: [] };
    await openTasks(page, w);
    const nav = page.getByRole("navigation", { name: "Main" });
    await expect(nav.getByRole("link", { name: "Jobs", exact: true })).toHaveAccessibleDescription("1 running");
  });
});
