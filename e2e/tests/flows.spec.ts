import { test, expect } from "@playwright/test";

test.describe("TriageDeck Core Demo Flows", () => {
  test("Deck view renders Salesforce first with P1 cases and supports Inbox toggle", async ({ page }) => {
    await page.goto("/");
    const columns = page.locator(".column .column-title strong");
    await expect(columns.first()).toHaveText("Salesforce");
    await expect(page.locator(".column").first().locator(".priority.critical").first()).toBeVisible();
    await expect(page).toHaveTitle(/\(\d+ · \d+ P1\) TriageDeck/);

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

  test("Focus, Quick Todos, Item Inspector, and disabled-service ghost column work", async ({ page }) => {
    await page.goto("/");
    const focusToggle = page.locator("#focus-toggle");
    await expect(focusToggle).toHaveAttribute("aria-pressed", "true");
    await expect(page.locator("#focus-panel")).toBeVisible();

    await focusToggle.click();
    await expect(focusToggle).toHaveAttribute("aria-pressed", "false");
    await expect(page.locator("#focus-panel")).toBeHidden();
    await page.reload();
    await expect(focusToggle).toHaveAttribute("aria-pressed", "false");
    await expect(page.locator("#focus-panel")).toBeHidden();
    await focusToggle.click();
    await expect(page.locator("#focus-panel")).toBeVisible();

    const ghostTile = page.locator("#focus-services-section .ghost-plugin").first();
    await expect(page.locator("#focus-services-section")).toContainText("Add a service");
    await expect(ghostTile).toBeVisible();
    const serviceName = await ghostTile.locator(".ghost-plugin-name").innerText();
    await Promise.all([
      page.waitForResponse((response) => response.url().includes("/api/plugins/") && response.url().endsWith("/enabled") && response.request().method() === "POST" && response.ok()),
      ghostTile.click(),
    ]);
    await expect(page.locator("#toast")).toContainText(`${serviceName} enabled`);
    await expect(page.locator(".column .column-title strong", { hasText: serviceName })).toBeVisible();

    const title = `Persisted quick todo ${Date.now()}`;
    await page.locator("#todo-input").fill(title);
    await page.locator("#todo-priority").selectOption("high");
    await Promise.all([
      page.waitForResponse((response) => response.url().endsWith("/api/todos") && response.request().method() === "POST" && response.status() === 201),
      page.locator("#todo-form button[type=submit]").click(),
    ]);
    const todo = page.locator(".todo-row", { hasText: title });
    await expect(todo).toBeVisible();
    await todo.locator("[data-todo-toggle]").check();
    await expect(todo).toHaveClass(/completed/);
    await page.reload();
    const persistedTodo = page.locator(".todo-row", { hasText: title });
    await expect(persistedTodo).toBeVisible();
    await expect(persistedTodo.locator("[data-todo-toggle]")).toBeChecked();
    await persistedTodo.locator("[data-todo-delete]").click();

    const card = page.locator(".card").first();
    const cardTitle = await card.locator(".card-title").innerText();
    await card.locator("[data-inspect-card]").click();
    const inspector = page.locator("#inspector-panel");
    await expect(inspector).toBeVisible();
    await expect(inspector.locator(".inspector-title")).toHaveText(cardTitle);
    await expect(inspector.locator(".inspector-actions")).toContainText("Open");
    await expect(inspector.locator(".inspector-actions")).toContainText("Dispatch");
    await page.keyboard.press("Escape");
    await expect(inspector).toBeHidden();
  });
});
