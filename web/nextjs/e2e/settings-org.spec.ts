import { test, expect } from "@playwright/test";
import { signIn, world } from "./model-access-fixtures";

test("Settings shows the organisation's real name, not a placeholder", async ({ page }) => {
  await signIn(page, world());
  await page.route(/\/api\/v1\/organizations\/o1\/?$/, (r) => r.fulfill({ json: { id: "o1", name: "Northwind Studio", slug: "northwind" } }));
  await page.goto("/panel/settings");
  await expect(page.getByLabel("Organisation Name")).toHaveValue("Northwind Studio");
  await expect(page.getByText("Acme Corp")).toHaveCount(0);
});
