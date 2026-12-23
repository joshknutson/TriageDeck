import { test, expect } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";

const RENOVATE_MARKDOWN = [
  "This PR contains the following updates:",
  "",
  "| Package | Change | Age | Confidence |",
  "|---|---|---|---|",
  "| [svelte-check](https://github.com/sveltejs/language-tools) | `4.8.0 -> 4.8.2` | [![age](https://developer.mend.io/api/mc/badges/age/npm/svelte-check/4.8.2)](https://docs.renovatebot.com/merge-confidence/) | [![confidence](https://developer.mend.io/api/mc/badges/confidence/npm/svelte-check/4.8.0/4.8.2)](https://docs.renovatebot.com/merge-confidence/) |",
  "",
  "### Release Notes",
  "<details>",
  "<summary>sveltejs/language-tools (svelte-check)</summary>",
  "- Fixed TypeScript diagnostics",
  "- Click [Compare Source](https://github.com/sveltejs/language-tools/compare/v4.8.0...v4.8.2)",
  "</details>",
  "",
  "```sh",
  "npm install svelte-check@4.8.2",
  "```",
  "",
  "> Keep dependencies updated.",
  "",
  '<script>window.__triagedeckXss = 1;</script><img src="x" onerror="window.__triagedeckXss = 2">[evil](javascript:alert(1))',
].join("\n");

test.describe("Markdown Rendering, XSS Safety & Expanded Card ADA", () => {
  test("Renders GFM tables, nested badge links, details, code blocks safely and passes WCAG 2.1 AA", async ({ page }) => {
    const now = new Date().toISOString();
    await page.route("**/api/items*", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          items: [
            {
              id: "github:md-test-1",
              plugin_id: "github",
              external_id: "md-test-1",
              title: "chore(deps): update dependency svelte-check to v4.8.2",
              summary: RENOVATE_MARKDOWN,
              url: "https://github.com/acme/web/pull/42",
              author: "renovate-bot",
              kind: "dependabot_pr",
              priority: "medium",
              status: "open",
              labels: ["acme/web", "dependencies"],
              triage_state: "active",
              source_updated_at: now,
              first_seen_at: now,
              last_synced_at: now,
            },
            {
              id: "github:md-short-2",
              plugin_id: "github",
              external_id: "md-short-2",
              title: "Short 2-line issue",
              summary: "First short line.\nSecond short line.",
              url: "https://github.com/acme/web/issues/99",
              author: "dev-a",
              kind: "issue",
              priority: "low",
              status: "open",
              labels: ["acme/web"],
              triage_state: "active",
              source_updated_at: now,
              first_seen_at: now,
              last_synced_at: now,
            },
          ],
          counts: { active: 2, snoozed: 0, dismissed: 0, dispatched: 0, critical: 0 },
        }),
      });
    });

    await page.goto("/");

    const richCard = page.locator('.card[data-id="github:md-test-1"]');
    const shortCard = page.locator('.card[data-id="github:md-short-2"]');
    await expect(richCard).toBeVisible();
    await expect(shortCard).toBeVisible();

    // Short 2-line card should NOT render an unnecessary Show more button
    await expect(shortCard.locator("[data-toggle-summary]")).toHaveCount(0);

    // Collapsed preview strips raw markdown syntax and hides full body
    const preview = richCard.locator(".summary-preview");
    await expect(preview).toBeVisible();
    await expect(preview).not.toContainText("<details>");
    await expect(preview).not.toContainText("https://developer.mend.io");

    // Expand card -> verify GFM table, nested badge links, details, code block, and blockquote
    const toggle = richCard.locator("[data-toggle-summary]");
    await expect(toggle).toHaveText("Show more");
    await toggle.click();
    await expect(toggle).toHaveText("Show less");
    await expect(toggle).toHaveAttribute("aria-expanded", "true");

    const mdBody = richCard.locator(".md-body");
    await expect(mdBody).toBeVisible();

    // GFM table rendered cleanly (no raw separator row)
    await expect(mdBody.locator("table.md-table thead th")).toHaveText([
      "Package",
      "Change",
      "Age",
      "Confidence",
    ]);
    await expect(mdBody.locator("table.md-table tbody tr")).toHaveCount(1);
    await expect(mdBody).not.toContainText("|---|---|");

    // Nested badge links rendered as clean clickable pills with no stray "!"
    const chipLinks = mdBody.locator("a.md-chip-link");
    await expect(chipLinks).toHaveCount(2);
    await expect(chipLinks.nth(0)).toHaveText("age");
    await expect(chipLinks.nth(1)).toHaveText("confidence");
    await expect(mdBody).not.toContainText("!age");

    // Interactive <details><summary> rendered as real HTML elements
    const details = mdBody.locator("details.md-details");
    await expect(details).toHaveCount(1);
    await expect(details.locator("summary")).toHaveText("sveltejs/language-tools (svelte-check)");
    await details.locator("summary").click();
    await expect(details.locator("a", { hasText: "Compare Source" })).toBeVisible();

    // Fenced code block and blockquote
    await expect(mdBody.locator("pre code")).toContainText("npm install svelte-check@4.8.2");
    await expect(mdBody.locator("blockquote")).toHaveText("Keep dependencies updated.");

    // XSS protection: no injected script execution, no <script>/<img> tags, no javascript: links
    const xssFlag = await page.evaluate(() => (window as unknown as Record<string, unknown>).__triagedeckXss);
    expect(xssFlag).toBeUndefined();
    await expect(mdBody.locator("script, img")).toHaveCount(0);
    await expect(mdBody.locator('a[href^="javascript:"]')).toHaveCount(0);

    // WCAG 2.1 AA audit on the expanded Markdown card in both Dark and Light modes
    for (const mode of ["dark", "light"] as const) {
      await page.locator(`[data-theme-set="${mode}"]`).click();
      await expect(page.locator("html")).toHaveAttribute("data-theme", mode);
      const results = await new AxeBuilder({ page })
        .include('.card[data-id="github:md-test-1"]')
        .withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"])
        .analyze();
      expect(results.violations, `WCAG 2.1 AA violations on expanded Markdown card (${mode})`).toEqual([]);
    }
  });
});
