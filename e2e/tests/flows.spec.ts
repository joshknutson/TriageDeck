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

  test("Snoozing and dismissing an item persists across page reload", async ({ page }) => {
    await page.goto("/");
    const firstCard = page.locator(".card").first();
    const itemId = await firstCard.getAttribute("data-id");
    expect(itemId).toBeTruthy();

    // Snooze -> switch to Snoozed pill and verify visible
    await Promise.all([
      page.waitForResponse((res) => res.url().includes("/triage") && res.ok()),
      firstCard.locator(".snooze-select").selectOption("30"),
    ]);
    await page.locator('#state-pills button[data-state="snoozed"]').click();
    await expect(page.locator(`.card[data-id="${itemId}"]`)).toBeVisible();

    // Restore -> back to Active, then Dismiss and verify persistence after reload
    await Promise.all([
      page.waitForResponse((res) => res.url().includes("/triage") && res.ok()),
      page.locator(`.card[data-id="${itemId}"] [data-action="restore"]`).click(),
    ]);
    await page.locator('#state-pills button[data-state="active"]').click();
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
    await expect(inspector.locator(".inspector-actions")).toContainText("Dismiss");
    await expect(inspector.locator('[data-action="dispatch"]')).toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(inspector).toBeHidden();
  });
});

test.describe("Release updates", () => {
  test("Version badge checks for updates and opens release notes", async ({ page }) => {
    await page.route("**/api/bootstrap", async (route) => {
      const response = await route.fetch();
      const data = await response.json();
      data.update = {
        current_version: "0.4.0",
        latest_version: "v0.4.1",
        update_available: false,
        release_notes: "",
      };
      await route.fulfill({response, json: data});
    });
    await page.route("**/api/updates?force=1", async (route) => {
      expect(route.request().method()).toBe("GET");
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          current_version: "v0.4.0",
          latest_version: "v0.4.1",
          update_available: true,
          release_url: "https://github.com/example/triagedeck/releases/tag/v0.4.1",
          release_notes: "## Improvements\n\n- Fresh update check.",
          published_at: "2026-01-02T03:04:05Z",
          can_self_update: false,
        }),
      });
    });
    await page.goto("/");
    const badge = page.locator("#version-badge");
    await expect(badge).toHaveText("v0.4.0");
    await expect(badge).toHaveAttribute("aria-label", "TriageDeck v0.4.0 — check for updates");
    await badge.click();
    await expect(page.getByRole("dialog", {name: "Update Available: v0.4.1"})).toBeVisible();
  });

  test("Release notes are safe, Update & Restart applies, and the modal closes on Escape", async ({ page }) => {
    let currentVersion = "v1.0.0";
    await page.route("**/api/bootstrap", async (route) => {
      const response = await route.fetch();
      const data = await response.json();
      data.update = {
        current_version: currentVersion,
        latest_version: "v1.2.0",
        update_available: currentVersion !== "v1.2.0",
        release_url: "https://github.com/example/triagedeck/releases/tag/v1.2.0",
        release_notes: "## What's new\n\n- **Fast** updates\n\n<script>window.__releaseNotesXSS = true</script>",
        published_at: "2026-01-02T03:04:05Z",
        can_self_update: currentVersion !== "v1.2.0",
      };
      await route.fulfill({response, json: data});
    });

    await page.route("**/api/updates/apply", async (route) => {
      expect(route.request().method()).toBe("POST");
      currentVersion = "v1.2.0";
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          updated_version: "v1.2.0",
          previous_version: "v1.0.0",
          executable_path: "triagedeck",
          updated_files: ["triagedeck"],
          restart_scheduled: true,
        }),
      });
    });

    await page.goto("/");
    const badge = page.locator("#update-badge");
    await expect(badge).toBeVisible();
    await badge.click();
    const modal = page.getByRole("dialog", {name: "Update Available: v1.2.0"});
    await expect(modal).toBeVisible();
    await expect(modal.locator(".update-version-comparison")).toHaveText("v1.0.0 → v1.2.0");
    await expect(modal.locator(".md-heading")).toHaveText("What's new");
    await expect(modal.locator(".update-release-notes strong")).toHaveText("Fast");
    await expect(modal.locator(".update-release-notes script, .update-release-notes img")).toHaveCount(0);
    expect(await page.evaluate(() => (window as any).__releaseNotesXSS || false)).toBe(false);
    await expect(modal.getByRole("button", {name: "Update & Restart"})).toBeVisible();

    const applyResponse = page.waitForResponse((response) =>
      response.url().endsWith("/api/updates/apply") && response.request().method() === "POST",
    );
    await modal.getByRole("button", {name: "Update & Restart"}).click();
    expect((await applyResponse).ok()).toBe(true);
    await expect(modal.locator("#update-status")).toHaveText("Restarting TriageDeck...");
    await page.keyboard.press("Escape");
    await expect(page.locator("#update-modal")).toBeHidden();
  });
});

test.describe("Microsoft 365 sign-in", () => {
  test("Setup provides Microsoft SSO and completes a mocked device-code flow", async ({ page }) => {
    await page.route("**/api/bootstrap", async (route) => {
      const response = await route.fetch();
      const data = await response.json();
      const plugin = data.plugins.find((item: {id: string}) => item.id === "microsoft365");
      plugin.enabled = true;
      await route.fulfill({response, json: data});
    });
    await page.route("**/api/plugins/microsoft365/signin", async (route) => {
      if (route.request().method() === "POST") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            status: "pending",
            user_code: "ABCD1234",
            verification_uri: "https://microsoft.com/devicelogin",
            message: "Waiting for Microsoft sign-in...",
            expires_at: "2026-12-24T10:00:00Z",
          }),
        });
        return;
      }
      if (route.request().method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({status: "complete", message: "Connected to Microsoft."}),
        });
        return;
      }
      await route.fulfill({status: 204});
    });
    await page.goto("/setup");
    const card = page.locator("#plugin-microsoft365");
    await expect(card.getByRole("button", {name: "Sign in with Microsoft"})).toBeVisible();
    await expect(card.getByRole("button", {name: /Use Azure CLI/})).toBeVisible();
    await card.getByRole("button", {name: "Sign in with Microsoft"}).click();
    await expect(card.locator("[data-m365-user-code]")).toHaveText("ABCD1234");
    await expect(card.locator("[data-m365-verification]")).toHaveAttribute("href", "https://microsoft.com/devicelogin");
    await expect(card.locator("[data-m365-verification]")).toHaveAttribute("target", "_blank");
    await expect(page.locator("#toast")).toContainText("Connected to Microsoft 365!", {timeout: 5000});
    await expect(page.locator("#plugin-microsoft365")).toBeVisible();
  });
});

test.describe("Detected CLI SSO", () => {
  test("Setup offers detected CLI SSO for Salesforce, Azure DevOps, GitHub, and Microsoft 365", async ({ page }) => {
    await page.route("**/api/bootstrap", async (route) => {
      const response = await route.fetch();
      const data = await response.json();
      data.detected_clis = {az: true, sf: true, gh: true};
      for (const plugin of data.plugins) {
        if (["salesforce", "ado", "github", "microsoft365"].includes(plugin.id)) plugin.enabled = true;
        if (plugin.id === "ado") plugin.field_values = {...plugin.field_values, ADO_ORG_URL: "https://dev.azure.com/demo-org"};
      }
      await route.fulfill({response, json: data});
    });

    const calls: string[] = [];
    await page.route("**/api/plugins/salesforce/sfcli", async (route) => {
      expect(route.request().method()).toBe("POST");
      expect(route.request().postDataJSON()).toEqual({target_org: ""});
      calls.push("salesforce");
      await route.fulfill({status: 200, contentType: "application/json", body: JSON.stringify({ok: true, org: {alias: "work"}})});
    });
    await page.route("**/api/plugins/ado/azcli", async (route) => {
      expect(route.request().method()).toBe("POST");
      expect(route.request().postDataJSON()).toEqual({org_url: "https://dev.azure.com/demo-org"});
      calls.push("ado");
      await route.fulfill({status: 200, contentType: "application/json", body: JSON.stringify({ok: true, mode: "az_cli"})});
    });
    await page.route("**/api/plugins/github/ghcli", async (route) => {
      expect(route.request().method()).toBe("POST");
      calls.push("github");
      await route.fulfill({status: 200, contentType: "application/json", body: JSON.stringify({ok: true, mode: "gh_cli"})});
    });
    await page.route("**/api/plugins/microsoft365/azcli", async (route) => {
      expect(route.request().method()).toBe("POST");
      calls.push("microsoft365");
      await route.fulfill({status: 200, contentType: "application/json", body: JSON.stringify({ok: true, mode: "az_cli"})});
    });

    await page.goto("/setup");
    const salesforce = page.locator("#plugin-salesforce");
    const ado = page.locator("#plugin-ado");
    const github = page.locator("#plugin-github");
    const microsoft365 = page.locator("#plugin-microsoft365");
    const salesforceButton = salesforce.getByRole("button", {name: "Connect via Salesforce CLI"});
    const adoButton = ado.getByRole("button", {name: "Use Azure CLI SSO"});
    const githubButton = github.getByRole("button", {name: "Use GitHub CLI (gh)"});
    const m365Button = microsoft365.getByRole("button", {name: "Use Azure CLI (az detected)"});
    await expect(salesforce).toContainText("Salesforce CLI");
    await expect(ado).toContainText("Azure CLI");
    await expect(github).toContainText("GitHub CLI");
    await expect(m365Button).toBeVisible();

    await Promise.all([page.waitForRequest((request) => request.url().endsWith("/salesforce/sfcli")), salesforceButton.click()]);
    await Promise.all([page.waitForRequest((request) => request.url().endsWith("/ado/azcli")), adoButton.click()]);
    await Promise.all([page.waitForRequest((request) => request.url().endsWith("/github/ghcli")), githubButton.click()]);
    await Promise.all([page.waitForRequest((request) => request.url().endsWith("/microsoft365/azcli")), m365Button.click()]);
    expect(calls).toEqual(["salesforce", "ado", "github", "microsoft365"]);
  });
});

test.describe("Setup authentication links", () => {
  test("URL and site fields appear before token fields", async ({ page }) => {
    await page.goto("/setup");
    for (const [pluginId, expectedOrder] of [
      ["salesforce", ["SALESFORCE_INSTANCE_URL", "SALESFORCE_ACCESS_TOKEN", "SALESFORCE_QUEUE_FILTER"]],
      ["ado", ["ADO_ORG_URL", "ADO_PAT", "ADO_PROJECT", "ADO_EXCLUDE_STATES", "ADO_INCLUDE_STATES"]],
      ["datadog", ["DATADOG_SITE", "DATADOG_API_KEY", "DATADOG_APP_KEY"]],
    ]) {
      const inputs = page.locator(`#plugin-${pluginId} input[data-env]`);
      await expect(inputs).toHaveCount(expectedOrder.length);
      await expect.poll(() => inputs.evaluateAll((elements) => elements.map((input) => input.dataset.env))).toEqual(expectedOrder);
    }
  });

  test("invalid URL input keeps the provider default setup link and shows inline error", async ({ page }) => {
    await page.goto("/setup");
    const card = page.locator("#plugin-salesforce");
    const input = card.locator('input[data-env="SALESFORCE_INSTANCE_URL"]');
    const errorText = card.locator('[data-field-error="SALESFORCE_INSTANCE_URL"]');
    const link = card.locator('[data-deep-link="primary"]');
    const defaultURL = "https://login.salesforce.com/lightning/setup/SetupOneHome/home";
    await expect(link).toHaveAttribute("href", defaultURL);
    await expect(errorText).toBeHidden();

    await input.fill("not a url");
    await expect(link).toHaveAttribute("href", defaultURL);
    await expect(link).toHaveAttribute("title", "Open Salesforce Setup");
    await expect(input).toHaveAttribute("aria-invalid", "true");
    await expect(errorText).toBeVisible();

    await input.fill("https://imagetrend.atlassian.net");
    await expect(link).toHaveAttribute("href", defaultURL);
    await expect(input).toHaveAttribute("aria-invalid", "true");
    await expect(errorText).toContainText("Salesforce HTTPS URL");

    await input.fill("https://acme.my.salesforce.com");
    await expect(input).toHaveAttribute("aria-invalid", "false");
    await expect(errorText).toBeHidden();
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

  test("Pickable setup fields support Browse checkbox multi-select", async ({ page }) => {
    await page.route("**/api/plugins/salesforce/options?field=SALESFORCE_QUEUE_FILTER", async (route) => {
      await route.fulfill({
        status: 200,
        json: {
          field: "SALESFORCE_QUEUE_FILTER",
          options: [
            {value: "PR Dev", label: "PR Dev", hint: "PR_Dev"},
            {value: "Escalations", label: "Escalations", hint: "Escalations"},
            {value: "Tier 1", label: "Tier 1", hint: "Tier_1"},
          ],
        },
      });
    });

    await page.goto("/setup");
    const card = page.locator("#plugin-salesforce");
    const input = card.locator('input[data-env="SALESFORCE_QUEUE_FILTER"]');
    await card.locator('[data-browse-field="SALESFORCE_QUEUE_FILTER"]').click();

    const picker = card.locator('[data-picker-for="SALESFORCE_QUEUE_FILTER"]');
    await expect(picker).toBeVisible();
    await picker.locator('input[data-picker-value="PR Dev"]').check();
    await picker.locator('input[data-picker-value="Escalations"]').check();
    await expect(input).toHaveValue("PR Dev, Escalations");

    await picker.locator(".picker-search").fill("tier");
    await expect(picker.locator('.picker-option:not(.hidden)')).toHaveCount(1);
    await picker.locator('input[data-picker-value="Tier 1"]').check();
    await expect(input).toHaveValue("PR Dev, Escalations, Tier 1");

    await picker.locator(".picker-search").fill("");
    await picker.locator('input[data-picker-value="Escalations"]').uncheck();
    await expect(input).toHaveValue("PR Dev, Tier 1");
    await picker.locator(".picker-done").click();
    await expect(picker).toBeHidden();
  });

  test("Phase 1 stub plugins are clearly labeled and have Logs links", async ({ page }) => {
    await page.goto("/setup");
    const stubCard = page.locator("#plugin-confluence");
    await expect(stubCard.locator(".badge.stub")).toHaveText("Phase 1 Stub");
    const logsLink = stubCard.locator('a[href="/plugins/confluence/logs"]');
    await expect(logsLink).toHaveAttribute("target", "_blank");
    await expect(logsLink).toHaveAttribute("rel", "noopener");
  });
});
