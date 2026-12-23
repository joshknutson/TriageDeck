import { test, expect, Page } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";

const WCAG_TAGS = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"];

async function setTheme(page: Page, mode: "light" | "dark") {
  const btn = page.locator(`[data-theme-set="${mode}"]`);
  await btn.click();
  await expect(page.locator("html")).toHaveAttribute("data-theme", mode);
}

async function expectNoAdaViolations(page: Page, label: string) {
  const results = await new AxeBuilder({ page })
    .withTags(WCAG_TAGS)
    .analyze();

  const summary = results.violations.map((v) => ({
    id: v.id,
    impact: v.impact,
    help: v.help,
    nodes: v.nodes.slice(0, 3).map((n) => ({
      target: n.target,
      failureSummary: n.failureSummary,
    })),
  }));

  expect(summary, `ADA / WCAG 2.1 AA violations on ${label}`).toEqual([]);
}

test.describe("ADA / WCAG 2.1 AA Accessibility Audits", () => {
  test("Dashboard Deck View, Focus panel, and Item Inspector pass WCAG 2.1 AA in Dark and Light modes", async ({ page }) => {
    await page.goto("/");
    await expect(page.locator(".column").first()).toBeVisible();
    await page.locator("#focus-toggle").click();
    await expect(page.locator("#focus-panel")).toBeVisible();

    await setTheme(page, "dark");
    await expectNoAdaViolations(page, "Deck View with Focus panel (dark)");
    await page.locator(".card").first().locator("[data-inspect-card]").click();
    await expect(page.locator("#inspector-panel")).toBeVisible();
    await expectNoAdaViolations(page, "Deck View with Item Inspector (dark)");

    await setTheme(page, "light");
    await expectNoAdaViolations(page, "Deck View with Item Inspector (light)");
    await page.locator("#inspector-panel .inspector-close").click();
    await expect(page.locator("#focus-panel")).toBeVisible();
    await expectNoAdaViolations(page, "Deck View with Focus panel (light)");
    await page.locator(".card").first().locator("[data-inspect-card]").click();
    await expect(page.locator("#inspector-panel")).toBeVisible();
    await expectNoAdaViolations(page, "Deck View with Item Inspector (light)");
  });

  test("Dashboard Unified Inbox View passes WCAG 2.1 AA in Dark and Light modes", async ({ page }) => {
    await page.goto("/");
    await page.locator("#inbox-view").click();
    await expect(page.locator(".inbox-row").first()).toBeVisible();

    await setTheme(page, "dark");
    await expectNoAdaViolations(page, "Unified Inbox (dark)");

    await setTheme(page, "light");
    await expectNoAdaViolations(page, "Unified Inbox (light)");
  });

  test("Setup & Guided Auth page passes WCAG 2.1 AA in Dark and Light modes", async ({ page }) => {
    await page.goto("/setup");
    await expect(page.locator(".plugin-toggle-tile").first()).toBeVisible();
    await expect(page.locator(".setup-card").first()).toBeVisible();

    await setTheme(page, "dark");
    await expectNoAdaViolations(page, "Setup & Auth (dark)");

    await setTheme(page, "light");
    await expectNoAdaViolations(page, "Setup & Auth (light)");
  });

  test("Microsoft 365 sign-in setup passes WCAG 2.1 AA in Dark and Light modes", async ({ page }) => {
    await page.route("**/api/bootstrap", async (route) => {
      const response = await route.fetch();
      const data = await response.json();
      const plugin = data.plugins.find((item: {id: string}) => item.id === "microsoft365");
      plugin.enabled = true;
      await route.fulfill({response, json: data});
    });
    await page.goto("/setup");
    const card = page.locator("#plugin-microsoft365");
    await expect(card).toBeVisible();
    await expect(card.getByRole("button", {name: "Sign in with Microsoft"})).toBeVisible();
    await expect(card.getByRole("button", {name: "Use Azure CLI (az login)"})).toBeVisible();
    await setTheme(page, "dark");
    await expectNoAdaViolations(page, "Microsoft 365 sign-in (dark)");
    await setTheme(page, "light");
    await expectNoAdaViolations(page, "Microsoft 365 sign-in (light)");
  });

  test("Release Notes modal passes WCAG 2.1 AA in Dark and Light modes", async ({ page }) => {
    await page.route("**/api/bootstrap", async (route) => {
      const response = await route.fetch();
      const data = await response.json();
      data.update = {
        current_version: "v1.0.0",
        latest_version: "v1.1.0",
        update_available: true,
        release_url: "https://github.com/example/triagedeck/releases/tag/v1.1.0",
        release_notes: "## Improvements\n\n- A readable release note.",
        published_at: "2026-01-02T03:04:05Z",
        can_self_update: false,
      };
      await route.fulfill({response, json: data});
    });
    await page.goto("/");
    await setTheme(page, "dark");
    await page.locator("#update-badge").click();
    await expect(page.getByRole("dialog", {name: "Update Available: v1.1.0"})).toBeVisible();
    await expectNoAdaViolations(page, "Release Notes modal (dark)");
    await page.getByRole("button", {name: "Later"}).click();

    await setTheme(page, "light");
    await page.locator("#update-badge").click();
    await expect(page.getByRole("dialog", {name: "Update Available: v1.1.0"})).toBeVisible();
    await expectNoAdaViolations(page, "Release Notes modal (light)");
  });

  test("Plugin log viewer passes WCAG 2.1 AA in Dark and Light modes", async ({ page }) => {
    await page.goto("/plugins/github/logs");
    await expect(page.getByRole("heading", {name: "GitHub Logs"})).toBeVisible();

    await setTheme(page, "dark");
    await expectNoAdaViolations(page, "Plugin logs (dark)");

    await setTheme(page, "light");
    await expectNoAdaViolations(page, "Plugin logs (light)");
  });

  test("Keyboard navigation, landmarks, skip link, and ARIA state attributes", async ({ page }) => {
    await page.goto("/");

    // Skip link exists and targets main content
    const skip = page.locator("a.skip-link");
    await expect(skip).toHaveAttribute("href", "#main-content");
    await expect(page.locator("main#main-content")).toBeVisible();

    // Live region for toast notifications
    const toast = page.locator("#toast");
    await expect(toast).toHaveAttribute("role", "status");
    await expect(toast).toHaveAttribute("aria-live", "polite");

    // View toggle buttons expose pressed state
    await expect(page.locator("#deck-view")).toHaveAttribute("aria-pressed", "true");
    await expect(page.locator("#inbox-view")).toHaveAttribute("aria-pressed", "false");
    await page.locator("#inbox-view").click();
    await expect(page.locator("#deck-view")).toHaveAttribute("aria-pressed", "false");
    await expect(page.locator("#inbox-view")).toHaveAttribute("aria-pressed", "true");

    // Theme toggle buttons expose pressed state and default to auto
    await page.evaluate(() => localStorage.removeItem("triagedeck-theme"));
    await page.reload();
    await expect(page.locator('[data-theme-set="auto"]')).toHaveAttribute("aria-pressed", "true");

    // Setup plugin toggle switch is keyboard accessible via Space
    await page.goto("/setup");
    const forgejoSwitch = page.locator('input[data-toggle-plugin="forgejo"]');
    await expect(forgejoSwitch).not.toBeChecked();
    await forgejoSwitch.focus();
    await page.keyboard.press("Space");
    await expect(forgejoSwitch).toBeChecked();
    await expect(page.locator('.setup-card h2', { hasText: "Forgejo" })).toBeVisible();
  });
});
