import { test, expect } from "@playwright/test";

test.describe("TriageDeck Core Demo Flows", () => {
  test("Deck view renders Salesforce first with P1 cases and supports Inbox toggle", async ({ page }) => {
    await page.goto("/");
    const columns = page.locator(".column .column-title strong");
    await expect(columns.first()).toHaveText("Salesforce");
    await expect(page.locator(".column").first().locator(".priority.critical").first()).toBeVisible();

    await page.locator("#inbox-view").click();
    await expect(page.locator("#inbox-view-panel")).toBeVisible();
    await expect(page.locator(".inbox-row").first()).toBeVisible();
  });

  test("Dismissing an item persists across page reload and Dispatch logs Phase 2 stub", async ({ page }) => {
    await page.goto("/");
    const firstCard = page.locator(".card").first();
    const itemId = await firstCard.getAttribute("data-id");
    expect(itemId).toBeTruthy();

    // Dispatch Phase 2 stub -> wait for API response, then switch to Dispatched pill
    await Promise.all([
      page.waitForResponse((res) => res.url().includes("/dispatch") && res.ok()),
      firstCard.locator('[data-action="dispatch"]').click(),
    ]);
    await page.locator('#state-pills button[data-state="dispatched"]').click();
    await expect(page.locator(`.card[data-id="${itemId}"] .dispatch-banner`)).toBeVisible();

    // Dismiss and verify persistence after reload
    await Promise.all([
      page.waitForResponse((res) => res.url().includes("/triage") && res.ok()),
      page.locator(`.card[data-id="${itemId}"] [data-action="dismiss"]`).click(),
    ]);
    await expect(page.locator(`.card[data-id="${itemId}"]`)).toHaveCount(0);

    await page.reload();
    await page.locator('#state-pills button[data-state="dismissed"]').click();
    await expect(page.locator(`.card[data-id="${itemId}"]`)).toBeVisible();
  });
});
