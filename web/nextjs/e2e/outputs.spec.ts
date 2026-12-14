import { test, expect } from "@playwright/test";
import { signIn, world } from "./model-access-fixtures";

/** Outputs: article cards with an excerpt, cover and agent; finished videos
 *  have their own tab; one "New output" for every kind. Fixtures only. */
const writer = { id: "a0000000-0000-0000-0000-000000000001", org_id: "o1", name: "Article Writer", role: "Content Writer", status: "idle", metadata: { builtin: "blog" }, created_at: "2026-01-01T00:00:00Z", updated_at: "2026-01-01T00:00:00Z" };
const video = { ...writer, id: "a0000000-0000-0000-0000-000000000002", name: "Video Producer", role: "Video Creator", metadata: { builtin: "video_producer" } };

test("articles show an excerpt, cover and agent; videos have a tab", async ({ page }) => {
  await signIn(page, world());
  await page.route(/\/api\/v1\/agents(\?|$)/, (r) => r.fulfill({ json: { data: [writer, video], total: 2, page: 1, per_page: 200, total_pages: 1 } }));
  await page.route(/\/api\/v1\/blogs\/runs(\?|$)/, (r) =>
    r.fulfill({
      json: {
        data: [{
          id: "r1", org_id: "o1", agent_id: writer.id, triggered_by: null, source: "api", status: "completed",
          topics: ["Hiring"], steps: [], options: {}, created_at: "2026-12-10T10:00:00Z",
          articles: [{ id: "x1", topic: "Hiring", title: "Hiring in 2026", slug: "h", path: "/h", word_count: 1200, reference_count: 8,
            excerpt: "Small teams are hiring differently this year.", cover_image_url: "/api/v1/images/file/cover.png" }],
        }],
        total: 1, page: 1, per_page: 50, total_pages: 1,
      },
    })
  );
  await page.route(/\/api\/v1\/videos\/runs/, (r) =>
    r.fulfill({ json: { data: [{ id: "v1", org_id: "o1", agent_id: video.id, topic: "Launch teaser", title: "Launch teaser", brief: {}, shots: [], status: "done", stage: "", progress: 100, message: "", notes: [], duration_seconds: 30, estimate_minutes: 1, is_public: false, share_views: 0, created_at: "2026-12-11T10:00:00Z" }] } })
  );
  await page.goto("/panel/artifacts");
  const article = page.getByRole("link", { name: /Hiring in 2026/ });
  await expect(article).toContainText("Small teams are hiring differently this year.");
  await expect(article).toContainText("Article Writer");
  await expect(article.locator("img")).toHaveCount(1);

  await page.getByRole("button", { name: "Videos" }).click();
  const clip = page.getByRole("link", { name: /Launch teaser/ });
  await expect(clip).toHaveAttribute("href", `/panel/agents/${video.id}?tab=workspace&run=v1`);
  await expect(clip).toContainText("Video Producer");

  await page.getByText("New output").click();
  await expect(page.getByRole("menuitem")).toHaveText(["Article", "Image", "Video"]);
});
