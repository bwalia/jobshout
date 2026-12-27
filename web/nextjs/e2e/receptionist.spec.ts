import { test, expect, type Page } from "@playwright/test";
import { signIn, world } from "./model-access-fixtures";

/** AI Receptionist tab: drafts apart from approved, businesses apart from each
 *  other, and nothing shown where the server refuses. Fixtures only. */
const biz = (id: string, name: string) => ({
  id, name, enabled: false, greeting: "", timezone: "Europe/London", hours: [], special_days: [], emergency_info: "", voice: "",
  max_call_seconds: 600, transcript_days: 30, call_days: 90, crm_website: "", alerts: { channels: [], on: ["message", "urgent"], details: false }, greet_by_name: true,
});
const entry = (id: string, title: string, approved: boolean) => ({ id, kind: "service", title, body: "", offered: true, price_pence: 8550, price_kind: "fixed", approved, updated_at: "2026-12-01T00:00:00Z" });

async function open(page: Page, refuse?: number) {
  const entries: Record<string, ReturnType<typeof entry>[]> = { b1: [entry("e1", "Boiler service", false), entry("e2", "Leak repair", true)], b2: [] };
  const puts: { url: string; body: Record<string, unknown> }[] = [];
  await signIn(page, world());
  await page.route(/\/api\/v1\/agents\/a1$/, (r) =>
    r.fulfill({ json: { id: "a1", name: "AI Receptionist", role: "Receptionist", status: "active", metadata: { builtin: "ai_receptionist" } } })
  );
  // The profile shows an agent's screen once its launch schema has loaded.
  await page.route(/\/api\/v1\/agent-schemas(\?|$)/, (r) => r.fulfill({ json: [{ builtin: "ai_receptionist", fields: [] }] }));
  await page.route(/\/api\/v1\/receptionist\//, (r) => {
    const path = new URL(r.request().url()).pathname.split("/receptionist/")[1];
    if (refuse) return r.fulfill({ status: refuse, json: { error: "no" } });
    if (path === "businesses") return r.fulfill({ json: [biz("b1", "Harbour Lane"), biz("b2", "Second Shop")] });
    if (path === "usage") return r.fulfill({ json: { month: "2026-12", businesses: [] } });
    const [, id, part, item] = path.split("/");
    if (r.request().method() === "PUT") {
      const body = r.request().postDataJSON();
      puts.push({ url: path, body });
      if (part === "entries") entries[id] = entries[id].map((e) => (e.id === item ? { ...e, ...body } : e));
      return r.fulfill({ json: body });
    }
    if (r.request().method() === "POST") {
      puts.push({ url: path, body: r.request().postDataJSON() });
      return r.fulfill({ json: {} });
    }
    if (part === "entries") return r.fulfill({ json: entries[id] });
    if (part === "setup") {
      const on = entries[id].filter((e) => e.approved);
      return r.fulfill({ json: { checks: [], drafts: entries[id].length - on.length, knows: on.map((e) => `${e.title}: we offer this.`), greeting: "Hello" } });
    }
    return r.fulfill({ json: [] });
  });
  await page.goto("/panel/agents/a1?tab=workspace");
  return puts;
}

test("drafts and approved entries are separate, and approving is a choice", async ({ page }) => {
  const puts = await open(page);
  await page.getByRole("tab", { name: /Services, FAQs and quotes/ }).click();
  const drafts = page.getByRole("region", { name: "Drafts" });
  const approved = page.getByRole("region", { name: "Approved" });
  const told = page.getByRole("region", { name: "Everything callers can be told" });
  await expect(drafts).toContainText("Boiler service");
  await expect(drafts).not.toContainText("Leak repair");
  await expect(approved).toContainText("Leak repair");
  await expect(approved).not.toContainText("Boiler service");
  await expect(told).not.toContainText("Boiler service");

  await drafts.getByRole("button", { name: "Approve" }).click();
  await expect(approved).toContainText("Boiler service");
  await expect(told).toContainText("Boiler service");
  // What was approved is what was on screen.
  expect(puts).toEqual([{ url: "businesses/b1/entries/e1", body: expect.objectContaining({ title: "Boiler service", price_pence: 8550, approved: true }) }]);
});

test("choosing another business shows none of the first one's", async ({ page }) => {
  await open(page);
  await page.getByRole("tab", { name: "Setup" }).click();
  await page.getByLabel(/What to tell a caller/).fill("Unsaved words for Harbour Lane");
  await page.getByRole("combobox", { name: "Business" }).selectOption({ label: "Second Shop" });
  await page.getByRole("tab", { name: "Setup" }).click();
  await expect(page.getByLabel(/What to tell a caller/)).toHaveValue("");
  await page.getByRole("tab", { name: /Services, FAQs and quotes/ }).click();
  await expect(page.getByText("No drafts.")).toBeVisible();
  await expect(page.getByText("Boiler service")).toHaveCount(0);
});

for (const [status, says] of [[404, /not switched on/], [403, /personal data/]] as const) {
  test(`refused by the server (${status}): says why, shows nothing`, async ({ page }) => {
    await open(page, status);
    await expect(page.getByText(says)).toBeVisible();
    await expect(page.getByRole("tab", { name: "Calls" })).toHaveCount(0);
  });
}

test("a quote is saved as typed, in pence, and only approved by choice", async ({ page }) => {
  const sent = await open(page);
  await page.getByRole("tab", { name: /Services, FAQs and quotes/ }).click();
  await page.getByRole("button", { name: "Add a quote" }).click();
  const form = page.getByRole("form", { name: "Add a quote" });
  await form.getByLabel("What is it for?").fill("Move-out clean");
  await form.getByLabel("Starting price in pounds").fill("200");
  const save = form.getByRole("button", { name: "Save as draft" });
  await expect(save).toBeDisabled(); // nothing to ask yet
  await form.getByLabel("Question 1: name").fill("bedroom");
  await form.getByLabel("Question 1: pounds for each").fill("30.5x");
  await expect(save).toBeDisabled();
  await form.getByLabel("Question 1: pounds for each").fill("30.50");
  await form.getByRole("button", { name: "Add a question" }).click();
  await form.getByLabel("Question 2: kind").selectOption("discount");
  await form.getByLabel("Question 2: name").fill("weekly visits");
  await form.getByLabel("Question 2: percent off").fill("10");
  await expect(save).toBeDisabled(); // a discount needs its question
  await form.getByLabel("Question 2: what to ask").fill("Would you like us every week?");
  await save.click();
  expect(sent).toEqual([{ url: "businesses/b1/quotes", body: {
    title: "Move-out clean", base_pence: 20000, plus_vat: false, approved: false,
    items: [
      { kind: "count", label: "bedroom", ask: "", pence: 3050, included: 0, most: 20 },
      { kind: "discount", label: "weekly visits", ask: "Would you like us every week?", percent: 10 },
    ],
  } }]);
});

test("a file is imported as drafts, saying which rows were left out", async ({ page }) => {
  const sent = await open(page);
  await page.getByRole("tab", { name: /Services, FAQs and quotes/ }).click();
  await page.getByRole("button", { name: "Import a file" }).click();
  const card = page.getByRole("region", { name: "Import a file" });
  const csv = [
    "kind,title,details,price,price_kind,plus_vat,offered",
    'faq,Are you open on Saturday?,"Yes, from 10am\nto 2pm.",,,,',
    'service,Call-out,,"£1,065.50",from,yes,yes',
    "service,leak repair,,,,,", // already there
    "service,Broken,,cheap,,,",
    "faq,No answer,,,,,",
  ].join("\r\n");
  // Excel on Windows: £ as one byte, not UTF-8.
  await card.getByLabel("CSV file").setInputFiles({ name: "list.csv", mimeType: "text/csv", buffer: Buffer.from(csv, "latin1") });
  await expect(card).toContainText("2 to import, 1 already here and skipped.");
  await expect(card).toContainText('Row 5: the price "cheap" must be a number');
  await expect(card).toContainText("Row 6: the answer is missing.");
  await card.getByRole("button", { name: "Import as drafts" }).click();
  await expect(card).toHaveCount(0);
  expect(sent).toEqual([
    { url: "businesses/b1/entries", body: { kind: "faq", title: "Are you open on Saturday?", body: "Yes, from 10am to 2pm.", offered: true, approved: false } },
    { url: "businesses/b1/entries", body: { kind: "service", title: "Call-out", body: "", offered: true, approved: false, price_pence: 106550, price_kind: "from", plus_vat: true } },
  ]);
});

test("a file too long for the receptionist cannot be imported", async ({ page }) => {
  await open(page);
  await page.getByRole("tab", { name: /Services, FAQs and quotes/ }).click();
  await page.getByRole("button", { name: "Import a file" }).click();
  const card = page.getByRole("region", { name: "Import a file" });
  await card.getByLabel("CSV file").setInputFiles({ name: "l.csv", mimeType: "text/csv", buffer: Buffer.from(`Question,Answer\nLong?,${"x".repeat(6000)}`) });
  await expect(card).toContainText("The most is 6000");
  await expect(card.getByRole("button", { name: "Import as drafts" })).toBeDisabled();
});

test("approving all drafts asks first", async ({ page }) => {
  const sent = await open(page);
  await page.getByRole("tab", { name: /Services, FAQs and quotes/ }).click();
  const drafts = page.getByRole("region", { name: "Drafts" });
  const approved = page.getByRole("region", { name: "Approved" });
  await approved.getByRole("button", { name: "Move to drafts" }).click();
  const all = drafts.getByRole("button", { name: "Approve all 2" });
  page.once("dialog", (d) => d.dismiss());
  await all.click();
  expect(sent).toHaveLength(1);
  page.once("dialog", (d) => d.accept());
  await all.click();
  await expect(approved).toContainText("Boiler service");
  await expect(approved).toContainText("Leak repair");
  await expect(drafts).toContainText("No drafts.");
});
