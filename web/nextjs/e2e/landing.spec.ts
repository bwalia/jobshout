import { test, expect, type Page } from "@playwright/test";

// The marketing page at "/" is static HTML (public/landing). These checks
// guard the layout bugs found on jobshout.co.uk and the SEO plumbing around it.

const WIDTHS = [
  { name: "phone 360", width: 360, height: 800, mobile: true },
  { name: "phone 390", width: 390, height: 844, mobile: true },
  { name: "tablet 768", width: 768, height: 1024, mobile: true },
  { name: "desktop 1440", width: 1440, height: 900, mobile: false },
];

/** Scroll the whole page so every scroll-driven act and reveal has run. */
async function scrollThrough(page: Page) {
  const height = await page.evaluate(() => document.documentElement.scrollHeight);
  for (let y = 0; y < height; y += 400) {
    await page.evaluate((top) => window.scrollTo(0, top), y);
    await page.waitForTimeout(25);
  }
  await page.evaluate(() => window.scrollTo(0, 0));
}

for (const vp of WIDTHS) {
  test.describe(`landing at ${vp.name}`, () => {
    test.use({
      viewport: { width: vp.width, height: vp.height },
      isMobile: vp.mobile,
      hasTouch: vp.mobile,
    });

    test("never scrolls sideways and keeps the header inside the screen", async ({ page }) => {
      const errors: string[] = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.goto("/");
      await scrollThrough(page);

      const widths = await page.evaluate(() => ({
        viewport: document.documentElement.clientWidth,
        scroll: document.documentElement.scrollWidth,
      }));
      expect(widths.scroll).toBeLessThanOrEqual(widths.viewport);

      const cta = await page.locator(".bar__nav .btn").boundingBox();
      expect(cta).not.toBeNull();
      expect(cta!.x + cta!.width).toBeLessThanOrEqual(widths.viewport);
      expect(errors).toEqual([]);
    });

    test("the beta notice stays on one line inside its bar", async ({ page }) => {
      await page.goto("/");
      const bar = page.getByRole("complementary", { name: "Beta notice" });
      const barBox = await bar.boundingBox();
      const copy = bar.locator(vp.width <= 980 ? ".beta-bar__short" : ".beta-bar__long");
      await expect(copy).toBeVisible();
      const copyBox = await copy.boundingBox();
      expect(copyBox!.y).toBeGreaterThanOrEqual(barBox!.y);
      expect(copyBox!.y + copyBox!.height).toBeLessThanOrEqual(barBox!.y + barBox!.height);
    });

    test("FAQ toggles sit beside the first line of each question", async ({ page }) => {
      await page.goto("/#faq");
      const rows = await page.locator(".faq__list summary").evaluateAll((els) =>
        // Two grid columns, top-aligned: question text, then the +/– icon.
        els.map((el) => ({
          columns: getComputedStyle(el).gridTemplateColumns.split(" ").length,
          align: getComputedStyle(el).alignItems,
          content: getComputedStyle(el, "::after").content,
        }))
      );
      expect(rows.length).toBe(8);
      for (const r of rows) {
        expect(r.columns).toBe(2);
        expect(r.align).toBe("start");
        expect(r.content).toBe('"+"');
      }
    });
  });
}

test("hero copy, proof strip and model list are current", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1, name: "Meet JobShout" })).toBeVisible();
  const proof = page.getByRole("list", { name: "At a glance" });
  await expect(proof).toContainText("Self-host");
  await expect(proof).not.toContainText("specialists built in");
  await expect(page.locator("#faq")).toContainText("Google Gemini");
  await expect(page.locator("#platform")).toContainText("Google Gemini");
});

test("social preview and canonical tags are absolute and resolve", async ({ page, request }) => {
  await page.goto("/");
  const meta = (sel: string) => page.locator(sel).getAttribute("content");
  await expect(page.locator('link[rel="canonical"]')).toHaveAttribute("href", "https://jobshout.co.uk/");
  expect(await meta('meta[property="og:image"]')).toBe("https://jobshout.co.uk/og-image.png");
  expect(await meta('meta[name="twitter:image"]')).toBe("https://jobshout.co.uk/og-image.png");
  expect(await meta('meta[name="twitter:card"]')).toBe("summary_large_image");
  // The headline and the search snippet tell the same story.
  expect(await meta('meta[name="description"]')).toContain("open-source");
  await expect(page).toHaveTitle(/open-source agent orchestration platform/);

  const img = await request.get("/og-image.png");
  expect(img.status()).toBe(200);
  expect(img.headers()["content-type"]).toContain("image/png");
});

test("robots and sitemap: production hosts are indexable", async ({ request }) => {
  const headers = { "x-forwarded-host": "jobshout.co.uk" };
  const robots = await request.get("/robots.txt", { headers });
  expect(robots.status()).toBe(200);
  const body = await robots.text();
  expect(body).toContain("Allow: /");
  expect(body).toContain("Disallow: /panel/");
  expect(body).toContain("Sitemap: https://jobshout.co.uk/sitemap.xml");

  const sitemap = await request.get("/sitemap.xml", { headers });
  expect(sitemap.status()).toBe(200);
  const xml = await sitemap.text();
  expect(xml).toContain("<loc>https://jobshout.co.uk/</loc>");
  expect(xml).toContain("<loc>https://jobshout.co.uk/changelog</loc>");
});

test("robots and sitemap: other rings are kept out of search", async ({ request }) => {
  const headers = { "x-forwarded-host": "int.jobshout.co.uk" };
  const robots = await (await request.get("/robots.txt", { headers })).text();
  expect(robots).toMatch(/Disallow: \/\s*$/m);
  expect(robots).not.toContain("Sitemap:");
  const xml = await (await request.get("/sitemap.xml", { headers })).text();
  expect(xml).not.toContain("<loc>");
});

test.describe("header on a phone", () => {
  test.use({ viewport: { width: 360, height: 800 }, isMobile: true, hasTouch: true });

  test("keeps Sign in and opens a sections menu", async ({ page }) => {
    await page.goto("/");
    await expect(page.locator("[data-js-signin]")).toBeVisible();
    const menu = page.getByRole("button", { name: "Sections menu" });
    await expect(menu).toHaveAttribute("aria-expanded", "false");
    await menu.click();
    await expect(menu).toHaveAttribute("aria-expanded", "true");
    const sections = page.getByRole("navigation", { name: "Sections" });
    await sections.getByRole("link", { name: "Agents" }).click();
    await expect(menu).toHaveAttribute("aria-expanded", "false");
    // The closed menu is display:none, so check the link itself, not its role.
    await expect(page.locator('.bar__sections a[href="#jobs"]')).toHaveAttribute("aria-current", "location");
  });

  test("a dismissed beta notice stays dismissed", async ({ page }) => {
    await page.goto("/");
    const notice = page.getByRole("complementary", { name: "Beta notice" });
    await page.getByRole("button", { name: "Dismiss beta notice" }).click();
    await expect(notice).toBeHidden();
    await page.reload();
    await expect(notice).toBeHidden();
    // The header moves up into the space the notice left.
    expect((await page.locator(".bar").boundingBox())!.y).toBe(0);
  });

  test("a typed brief goes along to Sign in", async ({ page }) => {
    await page.goto("/");
    await page.locator("#brief").fill("Watch pricing pages");
    const signin = page.locator(".shout__alt a");
    await signin.click();
    await expect(page).toHaveURL(/\/login\?brief=Watch%20pricing%20pages/);
  });
});
