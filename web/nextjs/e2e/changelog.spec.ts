import { test, expect } from "@playwright/test";
import { signIn, world } from "./model-access-fixtures";

test("What's new in the Beta banner opens the changelog", async ({ page }) => {
  await signIn(page, world());
  await page.goto("/panel/dashboard");
  await page.getByRole("complementary", { name: "Beta notice" }).getByRole("link", { name: "What's new" }).click();
  await expect(page).toHaveURL(/\/changelog$/);
  await expect(page.getByRole("heading", { name: "What's new", level: 1 })).toBeVisible();
  await expect(page.locator("ol > li").first()).toContainText("2026");
});

test("the changelog is public", async ({ page }) => {
  await page.goto("/changelog");
  await expect(page.getByRole("heading", { name: "What's new", level: 1 })).toBeVisible();
});
