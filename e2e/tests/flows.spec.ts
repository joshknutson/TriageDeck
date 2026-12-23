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
    await expect(focusToggle).toHaveAttribute("aria-pressed", "false");
    await expect(page.locator("#focus-panel")).toBeHidden();

    await focusToggle.click();
    await expect(focusToggle).toHaveAttribute("aria-pressed", "true");
    await expect(page.locator("#focus-panel")).toBeVisible();
    await page.reload();
    await expect(focusToggle).toHaveAttribute("aria-pressed", "true");
    await expect(page.locator("#focus-panel")).toBeVisible();
    await page.locator("#focus-close").click();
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

test.describe("Setup authentication links", () => {
  test("URL and site fields appear before token fields", async ({ page }) => {
    await page.goto("/setup");
    for (const [pluginId, expectedOrder] of [
      ["salesforce", ["SALESFORCE_INSTANCE_URL", "SALESFORCE_ACCESS_TOKEN", "SALESFORCE_QUEUE_FILTER"]],
      ["ado", ["ADO_ORG_URL", "ADO_PAT", "ADO_PROJECT"]],
      ["datadog", ["DATADOG_SITE", "DATADOG_API_KEY", "DATADOG_APP_KEY"]],
    ]) {
      const inputs = page.locator(`#plugin-${pluginId} input[data-env]`);
      await expect(inputs).toHaveCount(expectedOrder.length);
      await expect.poll(() => inputs.evaluateAll((elements) => elements.map((input) => input.dataset.env))).toEqual(expectedOrder);
    }
  });

  test("invalid URL input keeps the provider default setup link", async ({ page }) => {
    await page.goto("/setup");
    const card = page.locator("#plugin-salesforce");
    const link = card.locator('[data-deep-link="primary"]');
    const defaultURL = "https://login.salesforce.com/lightning/setup/SetupOneHome/home";
    await expect(link).toHaveAttribute("href", defaultURL);

    await card.locator('input[data-env="SALESFORCE_INSTANCE_URL"]').fill("not a url");
    await expect(link).toHaveAttribute("href", defaultURL);
    await expect(link).toHaveAttribute("title", "Open Salesforce Setup");
  });

  test("valid setup URLs update links live without saving", async ({ page }) => {
    await page.goto("/setup");

    const salesforce = page.locator("#plugin-salesforce");
    const salesforceInput = salesforce.locator('input[data-env="SALESFORCE_INSTANCE_URL"]');
    const salesforceLink = salesforce.locator('[data-deep-link="primary"]');
    await salesforceInput.fill("https://acme.my.salesforce.com/path/");
    await expect(salesforceLink).toHaveAttribute("href", "https://acme.my.salesforce.com/lightning/setup/SetupOneHome/home");
    await expect(salesforceLink).toHaveText("Open your Salesforce Setup →");
    await expect(salesforceLink).toHaveAttribute("title", "Open your Salesforce Setup");
    await expect(salesforceInput).toBeFocused();

    const ado = page.locator("#plugin-ado");
    await ado.locator('input[data-env="ADO_ORG_URL"]').fill("https://dev.azure.com/my-org/");
    await expect(ado.locator('[data-deep-link="primary"]')).toHaveAttribute("href", "https://dev.azure.com/my-org/_usersSettings/tokens");
    await expect(ado.locator('[data-deep-link="primary"]')).toHaveText("Create your Azure DevOps PAT →");

    const datadog = page.locator("#plugin-datadog");
    await datadog.locator('input[data-env="DATADOG_SITE"]').fill("https://app.us3.datadoghq.com");
    await expect(datadog.locator('[data-deep-link="primary"]')).toHaveAttribute("href", "https://app.us3.datadoghq.com/organization-settings/api-keys");
    await expect(datadog.locator('[data-deep-link="primary"]')).toHaveText("Open Datadog API Keys (us3.datadoghq.com) →");
    await expect(datadog.locator('[data-deep-link="extra-0"]')).toHaveAttribute("href", "https://app.us3.datadoghq.com/organization-settings/application-keys");
    await expect(datadog.locator('[data-deep-link="extra-0"]')).toHaveText("Open Datadog Application Keys (us3.datadoghq.com) →");

    const forgejoSwitch = page.locator('input[data-toggle-plugin="forgejo"]');
    if (!(await forgejoSwitch.isChecked())) {
      await Promise.all([
        page.waitForResponse((response) => response.url().endsWith("/api/plugins/forgejo/enabled") && response.request().method() === "POST" && response.ok()),
        forgejoSwitch.check(),
      ]);
    }
    const forgejo = page.locator("#plugin-forgejo");
    const forgejoInput = forgejo.locator('input[data-env="FORGEJO_BASE_URL"]');
    await forgejoInput.fill("https://git.example.com/team/");
    await expect(forgejo.locator('[data-deep-link="primary"]')).toHaveAttribute("href", "https://git.example.com/team/user/settings/applications");
    await expect(forgejo.locator('[data-deep-link="primary"]')).toHaveText("Open your Forgejo Token Settings →");
    await expect(forgejoInput).toBeFocused();

    if (await forgejoSwitch.isChecked()) {
      await Promise.all([
        page.waitForResponse((response) => response.url().endsWith("/api/plugins/forgejo/enabled") && response.request().method() === "POST" && response.ok()),
        forgejoSwitch.uncheck(),
      ]);
    }
  });

  test("GitHub token setup link uses the current month and year", async ({ page }) => {
    await page.goto("/setup");
    const link = page.locator('#plugin-github [data-deep-link="primary"]');
    const monthYear = await page.evaluate(() => {
      const now = new Date();
      return `${String(now.getMonth() + 1).padStart(2, "0")}${String(now.getFullYear()).slice(-2)}`;
    });
    await expect.poll(() => link.evaluate((anchor) => new URL(anchor.href).searchParams.get("name"))).toBe(`triageDeck_${monthYear}`);
  });
});

test.describe("Plugin logs and Phase 1 stubs", () => {
  test("Setup cards open plugin logs", async ({ page }) => {
    await page.goto("/setup");
    const logsLink = page.locator('#plugin-github a[href="/plugins/github/logs"]');
    await expect(logsLink).toHaveAttribute("target", "_blank");
    await expect(logsLink).toHaveAttribute("rel", "noopener");
    const [logsPage] = await Promise.all([
      page.waitForEvent("popup"),
      logsLink.click(),
    ]);
    await expect(logsPage).toHaveURL(/\/plugins\/github\/logs$/);
    await expect(logsPage.getByRole("heading", {name: "GitHub Logs"})).toBeVisible();
    await logsPage.close();
  });

  test("GitHub log page streams sync log entries", async ({ page }) => {
    await page.goto("/plugins/github/logs");
    await expect(page.getByRole("heading", {name: "GitHub Logs"})).toBeVisible();
    await expect(page.locator("#stream-status")).toHaveText("Live stream connected");
    await Promise.all([
      page.waitForResponse((response) => response.url().endsWith("/api/plugins/github/sync") && response.ok()),
      page.getByRole("button", {name: "Fast Sync"}).click(),
    ]);
    await expect(page.locator("#log-list")).toContainText("plugin sync skipped: not configured");
  });

  test("Phase 1 stub plugins are clearly labeled and have Logs links", async ({ page }) => {
    await page.goto("/setup");
    const adoCard = page.locator("#plugin-ado");
    await expect(adoCard.locator(".badge.stub")).toHaveText("Phase 1 Stub");
    const logsLink = adoCard.locator('a[href="/plugins/ado/logs"]');
    await expect(logsLink).toHaveAttribute("target", "_blank");
    await expect(logsLink).toHaveAttribute("rel", "noopener");
  });
});
