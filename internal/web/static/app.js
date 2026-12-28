(() => {
  "use strict";

  const $ = (selector, root = document) => root.querySelector(selector);
  const $$ = (selector, root = document) => Array.from(root.querySelectorAll(selector));
  const themeMedia = window.matchMedia("(prefers-color-scheme: dark)");
  let bootstrap = null;
  let allItems = [];
  let state = "active";
  let view = "deck";
  let searchTimer = null;
  let selectedItemId = null;
  let sideRailTab = "inspector";
  let focusEnabled = true;
  let focusItems = [];
  let itemCounts = {};
  let updateModalReturnFocus = null;
  let briefStatus = null;
  let briefData = null;
  let briefOpen = false;
  let briefLoading = false;
  let briefError = "";

  function applyTheme(mode) {
    const valid = mode === "light" || mode === "dark" || mode === "auto" ? mode : "auto";
    const resolved = valid === "auto" ? (themeMedia.matches ? "dark" : "light") : valid;
    document.documentElement.dataset.themeMode = valid;
    document.documentElement.dataset.theme = resolved;
    localStorage.setItem("triagedeck-theme", valid);
    $$("[data-theme-set]").forEach((btn) => {
      const active = btn.dataset.themeSet === valid;
      btn.classList.toggle("active", active);
      btn.setAttribute("aria-pressed", String(active));
    });
  }
  function initTheme() {
    applyTheme(localStorage.getItem("triagedeck-theme") || "auto");
    document.addEventListener("click", (event) => {
      const btn = event.target.closest("[data-theme-set]");
      if (!btn) return;
      applyTheme(btn.dataset.themeSet);
    });
    themeMedia.addEventListener("change", () => {
      if ((localStorage.getItem("triagedeck-theme") || "auto") === "auto") applyTheme("auto");
    });
  }

  const escapeHTML = (value) => String(value ?? "").replace(/[&<>"']/g, (char) => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;"
  })[char]);
  const safeHref = (raw) => /^https?:\/\//i.test(String(raw || "").trim()) ? String(raw).trim() : "#";
  function stripMarkdown(md) {
    return String(md || "")
      .replace(/<!--[\s\S]*?-->/g, " ")
      .replace(/<[^>]+>/g, " ")
      .replace(/!\[([^\]]*)\]\([^)]+\)/g, "$1")
      .replace(/\[([^\]]+)\]\([^)]+\)/g, "$1")
      .replace(/```[\s\S]*?```/g, " ")
      .replace(/`([^`]+)`/g, "$1")
      .replace(/^\s*#{1,6}\s+/gm, "")
      .replace(/^\s*[-*_]{3,}\s*$/gm, " ")
      .replace(/^\s*[|>*-]+\s+/gm, " ")
      .replace(/[*_~]{1,3}([^*_~]+)[*_~]{1,3}/g, "$1")
      .replace(/\s+/g, " ")
      .trim();
  }
  function renderInlineMarkdown(raw) {
    // Handle nested image links [![alt](img)](href) and standalone ![alt](img) before escaping
    const tokens = [];
    const stash = (html) => {
      const idx = tokens.push(html) - 1;
      return `\u0000TOK${idx}\u0000`;
    };
    let text = String(raw || "")
      .replace(/<br\s*\/?>/gi, " ")
      .replace(/<[^>]+>/g, "");
    text = text.replace(/\[!\[([^\]]*)\]\((https?:\/\/[^\s)]+)\)\]\((https?:\/\/[^\s)]+)\)/g, (_, alt, _img, href) => {
      const label = escapeHTML((alt || "link").trim());
      return stash(`<a class="md-chip-link" href="${escapeHTML(safeHref(href))}" target="_blank" rel="noopener">${label}</a>`);
    });
    text = text.replace(/!\[([^\]]*)\]\((https?:\/\/[^\s)]+)\)/g, (_, alt) => {
      const label = (alt || "").trim();
      return label ? stash(`<span class="md-chip">${escapeHTML(label)}</span>`) : "";
    });
    text = text.replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g, (_, label, href) =>
      stash(`<a href="${escapeHTML(safeHref(href))}" target="_blank" rel="noopener">${escapeHTML(label)}</a>`));
    text = text.replace(/`([^`]+)`/g, (_, code) => stash(`<code>${escapeHTML(code)}</code>`));
    let escaped = escapeHTML(text)
      .replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>")
      .replace(/\*([^*]+)\*/g, "<em>$1</em>");
    return escaped.replace(/\u0000TOK(\d+)\u0000/g, (_, i) => tokens[Number(i)] || "");
  }
  function parseTableCells(line) {
    return line.trim().replace(/^\|/, "").replace(/\|$/, "").split("|").map((c) => c.trim());
  }
  function isTableSep(line) {
    return /^\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)+\|?$/.test(line.trim());
  }
  function renderMarkdown(md) {
    const cleaned = String(md || "").replace(/<!--[\s\S]*?-->/g, "").replace(/\r\n?/g, "\n").trim();
    if (!cleaned) return "";
    const lines = cleaned.split("\n");
    const out = [];
    let inList = false;
    let inCode = false;
    let codeBuf = [];
    let detailsDepth = 0;
    const closeList = () => { if (inList) { out.push("</ul>"); inList = false; } };
    for (let i = 0; i < lines.length; i++) {
      const rawLine = lines[i];
      const line = rawLine.trim();
      if (line.startsWith("```")) {
        closeList();
        if (inCode) {
          out.push(`<pre><code>${escapeHTML(codeBuf.join("\n"))}</code></pre>`);
          codeBuf = [];
          inCode = false;
        } else {
          inCode = true;
        }
        continue;
      }
      if (inCode) { codeBuf.push(rawLine); continue; }
      if (!line) { closeList(); continue; }
      if (/^<details\b[^>]*>$/i.test(line)) {
        closeList();
        detailsDepth++;
        out.push(`<details class="md-details">`);
        continue;
      }
      if (/^<\/details>$/i.test(line)) {
        closeList();
        if (detailsDepth > 0) { detailsDepth--; out.push("</details>"); }
        continue;
      }
      const summaryMatch = line.match(/^<summary\b[^>]*>(.*?)<\/summary>$/i);
      if (summaryMatch) {
        closeList();
        out.push(`<summary>${renderInlineMarkdown(summaryMatch[1])}</summary>`);
        continue;
      }
      if (/^<summary\b[^>]*>$/i.test(line)) {
        closeList();
        const parts = [];
        while (i + 1 < lines.length && !/^<\/summary>$/i.test(lines[i + 1].trim())) {
          i++;
          parts.push(lines[i].trim());
        }
        if (i + 1 < lines.length && /^<\/summary>$/i.test(lines[i + 1].trim())) i++;
        out.push(`<summary>${renderInlineMarkdown(parts.join(" "))}</summary>`);
        continue;
      }
      if (line.includes("|") && i + 1 < lines.length && isTableSep(lines[i + 1])) {
        closeList();
        const headers = parseTableCells(line);
        i++; // skip separator
        const rows = [];
        while (i + 1 < lines.length && lines[i + 1].trim().includes("|") && !/^<\/?details\b/i.test(lines[i + 1].trim())) {
          i++;
          rows.push(parseTableCells(lines[i]));
        }
        out.push(`<div class="md-table-wrap"><table class="md-table"><thead><tr>${headers.map((h) => `<th>${renderInlineMarkdown(h)}</th>`).join("")}</tr></thead><tbody>${rows.map((r) => `<tr>${r.map((c) => `<td>${renderInlineMarkdown(c)}</td>`).join("")}</tr>`).join("")}</tbody></table></div>`);
        continue;
      }
      if (/^[-*_]{3,}$/.test(line)) { closeList(); out.push("<hr>"); continue; }
      const heading = line.match(/^(#{1,4})\s+(.+)$/);
      if (heading) {
        closeList();
        out.push(`<div class="md-heading">${renderInlineMarkdown(heading[2])}</div>`);
        continue;
      }
      const quote = line.match(/^>\s?(.*)$/);
      if (quote) {
        closeList();
        out.push(`<blockquote>${renderInlineMarkdown(quote[1])}</blockquote>`);
        continue;
      }
      const bullet = line.match(/^[-*+]\s+(.+)$/);
      if (bullet) {
        if (!inList) { out.push("<ul>"); inList = true; }
        out.push(`<li>${renderInlineMarkdown(bullet[1])}</li>`);
        continue;
      }
      closeList();
      const rendered = renderInlineMarkdown(line);
      if (rendered) out.push(`<p>${rendered}</p>`);
    }
    closeList();
    if (inCode && codeBuf.length) out.push(`<pre><code>${escapeHTML(codeBuf.join("\n"))}</code></pre>`);
    while (detailsDepth-- > 0) out.push("</details>");
    return out.join("");
  }
  const formatRelative = (value) => {
    if (!value) return "Never";
    const date = new Date(value);
    const seconds = Math.round((date - new Date()) / 1000);
    const abs = Math.abs(seconds);
    if (abs < 60) return "just now";
    const units = [[86400,"d"],[3600,"h"],[60,"m"]];
    for (const [size, label] of units) if (abs >= size) return `${Math.floor(abs / size)}${label}${seconds < 0 ? " ago" : ""}`;
    return date.toLocaleString();
  };
  const formatDate = (value) => value ? new Date(value).toLocaleString([], {month:"short",day:"numeric",hour:"numeric",minute:"2-digit"}) : "Never";
  const dueLabel = (value) => {
    if (!value) return "";
    const ms = new Date(value) - new Date();
    const abs = Math.abs(ms);
    const units = [[86400000,"d"],[3600000,"h"],[60000,"m"]];
    for (const [size,label] of units) if (abs >= size) return `${ms < 0 ? "Overdue " : "Due "}${Math.floor(abs / size)}${label}`;
    return ms < 0 ? "Overdue" : "Due soon";
  };
  function toast(message) {
    const el = $("#toast");
    if (!el) return;
    el.textContent = message;
    el.classList.add("show");
    clearTimeout(el._timer);
    el._timer = setTimeout(() => el.classList.remove("show"), 2600);
  }
  async function api(path, options = {}) {
    const response = await fetch(path, {headers: {"Content-Type":"application/json"}, ...options});
    let data = null;
    try { data = await response.json(); } catch (_) {}
    if (!response.ok) throw new Error(data?.error || `Request failed (${response.status})`);
    return data;
  }
  async function loadBootstrap() {
    bootstrap = await api("/api/bootstrap");
    if ($("#demo-badge")) $("#demo-badge").classList.toggle("hidden", !bootstrap.demo_mode);
    const rawVersion = String(bootstrap.update?.current_version || "dev");
    const version = rawVersion === "dev" || rawVersion.startsWith("v") ? rawVersion : `v${rawVersion}`;
    const versionBadge = $("#version-badge");
    if (versionBadge) {
      versionBadge.textContent = version;
      versionBadge.setAttribute("aria-label", `TriageDeck ${version} — check for updates`);
      versionBadge.classList.remove("hidden");
    }
    updateUpdateBadge();
  }
  function updateUpdateBadge() {
    const updateBadge = $("#update-badge");
    if (updateBadge && bootstrap?.update?.update_available) {
      updateBadge.textContent = `Update ${bootstrap.update.latest_version} →`;
      updateBadge.classList.remove("hidden");
    } else {
      updateBadge?.classList.add("hidden");
    }
  }
  function openUpdateModal() {
    const modal = $("#update-modal");
    const update = bootstrap?.update;
    if (!modal || !update?.update_available) return;
    updateModalReturnFocus = document.activeElement;
    $("#update-modal-title").textContent = `Update Available: ${update.latest_version || "Latest release"}`;
    $("#update-version-comparison").textContent = `${update.current_version || "Unknown"} → ${update.latest_version || "Unknown"}`;
    const publishedAt = Date.parse(update.published_at || "");
    $("#update-published-at").textContent = Number.isNaN(publishedAt)
      ? "Published date unavailable"
      : `Published ${new Intl.DateTimeFormat(undefined, {dateStyle:"long"}).format(publishedAt)}`;
    const notes = $("#update-release-notes");
    if (String(update.release_notes || "").trim()) {
      notes.innerHTML = renderMarkdown(update.release_notes);
    } else {
      notes.textContent = "No release notes are available for this version.";
    }
    const applyButton = $("#update-apply");
    applyButton.classList.toggle("hidden", !update.can_self_update);
    applyButton.disabled = !update.can_self_update;
    const releaseLink = $("#update-github-link");
    const releaseURL = safeHref(update.release_url);
    releaseLink.href = releaseURL;
    releaseLink.classList.toggle("hidden", releaseURL === "#");
    const status = $("#update-status");
    status.textContent = "";
    status.classList.remove("error");
    modal.classList.remove("hidden");
    document.body.classList.add("update-modal-open");
    $("[data-update-close]", modal)?.focus();
  }
  function closeUpdateModal() {
    const modal = $("#update-modal");
    if (!modal || modal.classList.contains("hidden")) return;
    modal.classList.add("hidden");
    document.body.classList.remove("update-modal-open");
    if (updateModalReturnFocus?.isConnected) updateModalReturnFocus.focus();
  }
  const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
  async function pollForUpdatedServer(updatedVersion) {
    const targetVersion = String(updatedVersion || "").replace(/^v/i, "");
    for (let attempt = 0; attempt < 180; attempt++) {
      await wait(700);
      try {
        const status = await api("/api/bootstrap");
        const runningVersion = String(status.update?.current_version || "").replace(/^v/i, "");
        if (!targetVersion || !runningVersion || runningVersion === targetVersion) {
          window.location.reload();
          return;
        }
      } catch (_) {
        // The server is expected to be unavailable while the new process starts.
      }
    }
    const status = $("#update-status");
    status.textContent = "TriageDeck did not come back online. Restart it manually to finish the update.";
    status.classList.add("error");
    $("#update-apply").disabled = false;
  }
  function initUpdates() {
    const badge = $("#update-badge");
    badge?.addEventListener("click", openUpdateModal);
    $("#version-badge")?.addEventListener("click", async (event) => {
      const button = event.currentTarget;
      button.disabled = true;
      try {
        bootstrap.update = await api("/api/updates?force=1");
        updateUpdateBadge();
        if (bootstrap.update?.update_available) {
          openUpdateModal();
        } else {
          toast(`You're on the latest version (${button.textContent})`);
        }
      } catch (error) {
        toast(error.message || "Could not check for updates.");
      } finally {
        setTimeout(() => { button.disabled = false; }, 700);
      }
    });
    $("#update-modal")?.addEventListener("click", (event) => {
      if (event.target === $("#update-modal") || event.target.closest("[data-update-close]")) closeUpdateModal();
    });
    document.addEventListener("keydown", (event) => {
      const modal = $("#update-modal");
      if (!modal || modal.classList.contains("hidden")) return;
      if (event.key === "Escape") {
        closeUpdateModal();
      } else if (event.key === "Tab") {
        const focusable = $$("button:not(:disabled):not(.hidden), a[href]:not(.hidden)", modal);
        if (!focusable.length) {
          event.preventDefault();
          modal.focus();
          return;
        }
        const first = focusable[0];
        const last = focusable[focusable.length - 1];
        if (event.shiftKey && document.activeElement === first) {
          event.preventDefault();
          last.focus();
        } else if (!event.shiftKey && document.activeElement === last) {
          event.preventDefault();
          first.focus();
        }
      }
    });
    $("#update-apply")?.addEventListener("click", async (event) => {
      const button = event.currentTarget;
      const status = $("#update-status");
      button.disabled = true;
      status.classList.remove("error");
      status.textContent = "Downloading & verifying...";
      try {
        const result = await api("/api/updates/apply", {method:"POST", body:"{}"});
        status.textContent = "Restarting TriageDeck...";
        await pollForUpdatedServer(result.updated_version);
      } catch (error) {
        status.textContent = error.message || "Update failed.";
        status.classList.add("error");
        button.disabled = false;
      }
    });
  }
  function pluginFor(id) { return (bootstrap?.plugins || []).find((p) => p.id === id); }
  function parseSetupURL(value, protocols = ["http:", "https:"]) {
    const raw = String(value || "").trim();
    if (!raw || /\s/.test(raw)) return null;
    try {
      const parsed = new URL(raw);
      if (!protocols.includes(parsed.protocol) || !parsed.hostname ||
          (!parsed.hostname.includes(".") && parsed.hostname.toLowerCase() !== "localhost") ||
          parsed.username || parsed.password) return null;
      return parsed;
    } catch (_) {
      return null;
    }
  }
  function setupBaseURL(parsed) {
    return parsed.origin + parsed.pathname.replace(/\/+$/, "");
  }
  function isValidSalesforceHost(hostname) {
    return /(?:^|\.)(?:salesforce\.com|salesforce-setup\.com|force\.com)$/i.test(String(hostname || ""));
  }
  function parseDatadogSite(value) {
    const rawSite = String(value || "").trim();
    if (!rawSite || /\s/.test(rawSite)) return "";
    const parsed = parseSetupURL(
      /^https:\/\//i.test(rawSite) ? rawSite : `https://${rawSite}`,
      ["https:"],
    );
    if (!parsed || parsed.pathname !== "/" || parsed.search || parsed.hash) return "";
    const site = parsed.hostname.replace(/^app\./i, "");
    return site.includes(".") ? site : "";
  }
  function validateSetupField(envKey, value) {
    const raw = String(value || "").trim();
    if (!raw) return "";
    if (envKey === "SALESFORCE_INSTANCE_URL") {
      const parsed = parseSetupURL(raw, ["https:"]);
      if (!parsed || !isValidSalesforceHost(parsed.hostname)) {
        return "Enter a valid Salesforce HTTPS URL (e.g. https://yourorg.my.salesforce.com).";
      }
      return "";
    }
    if (envKey === "ADO_ORG_URL") {
      if (!parseSetupURL(raw, ["https:"])) {
        return "Enter a valid HTTPS Azure DevOps URL (e.g. https://dev.azure.com/your-org).";
      }
      return "";
    }
    if (envKey === "FORGEJO_BASE_URL") {
      if (!parseSetupURL(raw)) {
        return "Enter a valid HTTP(S) Forgejo URL (e.g. https://codeberg.org).";
      }
      return "";
    }
    if (envKey === "CONFLUENCE_BASE_URL") {
      if (!parseSetupURL(raw)) {
        return "Enter a valid Confluence URL (e.g. https://yourorg.atlassian.net/wiki).";
      }
      return "";
    }
    if (envKey === "JIRA_BASE_URL") {
      if (!parseSetupURL(raw)) {
        return "Enter a valid Jira URL (e.g. https://yourorg.atlassian.net).";
      }
      return "";
    }
    if (envKey === "DATADOG_SITE") {
      if (!parseDatadogSite(raw)) {
        return "Enter a valid Datadog site hostname (e.g. datadoghq.com or us3.datadoghq.com).";
      }
      return "";
    }
    return "";
  }
  function resolveDynamicLinks(plugin, values = {}) {
    const auth = plugin?.auth_spec || {};
    const links = {
      primary: {url:auth.token_url || "", label:auth.token_url_label || "Open provider setup"},
      extras: (auth.extra_links || []).map((link) => ({
        url:link.url || "",
        label:link.label || "Open provider setup",
      })),
    };
    if (plugin?.id === "github" && links.primary.url) {
      const parsed = parseSetupURL(links.primary.url);
      if (parsed) {
        const now = new Date();
        const monthYear = `${String(now.getMonth() + 1).padStart(2, "0")}${String(now.getFullYear()).slice(-2)}`;
        parsed.searchParams.set("name", `triageDeck_${monthYear}`);
        links.primary.url = parsed.toString();
      }
    } else if (plugin?.id === "salesforce") {
      const parsed = parseSetupURL(values.SALESFORCE_INSTANCE_URL, ["https:"]);
      if (parsed && isValidSalesforceHost(parsed.hostname)) {
        links.primary = {
          url: `${parsed.origin}/lightning/setup/SetupOneHome/home`,
          label: "Open your Salesforce Setup",
        };
      }
    } else if (plugin?.id === "forgejo") {
      const parsed = parseSetupURL(values.FORGEJO_BASE_URL);
      if (parsed) {
        links.primary = {
          url: `${setupBaseURL(parsed)}/user/settings/applications`,
          label: "Open your Forgejo Token Settings",
        };
      }
    } else if (plugin?.id === "ado") {
      const parsed = parseSetupURL(values.ADO_ORG_URL, ["https:"]);
      if (parsed) {
        links.primary = {
          url: `${setupBaseURL(parsed)}/_usersSettings/tokens`,
          label: "Create your Azure DevOps PAT",
        };
      }
    } else if (plugin?.id === "datadog") {
      const site = parseDatadogSite(values.DATADOG_SITE);
      if (site) {
        links.primary = {
          url: `https://app.${site}/organization-settings/api-keys`,
          label: `Open Datadog API Keys (${site})`,
        };
        links.extras[0] = {
          url: `https://app.${site}/organization-settings/application-keys`,
          label: `Open Datadog Application Keys (${site})`,
        };
      }
    }
    return links;
  }
  function setupFieldValues(plugin, form) {
    const values = {...(plugin?.field_values || {})};
    $$("input[data-env]", form).forEach((input) => {
      values[input.dataset.env] = input.value.trim();
    });
    return values;
  }
  function updateDynamicLinks(plugin, form) {
    const values = setupFieldValues(plugin, form);
    $$("input[data-env]", form).forEach((input) => {
      const envKey = input.dataset.env;
      const errEl = $(`[data-field-error="${envKey}"]`, form);
      if (!errEl) return;
      const errMsg = validateSetupField(envKey, input.value);
      errEl.textContent = errMsg;
      errEl.classList.toggle("hidden", !errMsg);
      input.setAttribute("aria-invalid", errMsg ? "true" : "false");
    });
    const links = resolveDynamicLinks(plugin, values);
    const primary = $('[data-deep-link="primary"]', form.closest(".setup-card"));
    if (primary && links.primary.url) {
      primary.href = links.primary.url;
      primary.textContent = `${links.primary.label} →`;
      primary.title = links.primary.label;
    }
    links.extras.forEach((link, index) => {
      const anchor = $(`[data-deep-link="extra-${index}"]`, form.closest(".setup-card"));
      if (!anchor || !link.url) return;
      anchor.href = link.url;
      anchor.textContent = `${link.label} →`;
      anchor.title = link.label;
    });
  }
  function serviceIconHTML(plugin, fallbackId = "", small = false) {
    const id = plugin?.id || fallbackId;
    const label = plugin?.icon || id.slice(0, 2).toUpperCase();
    const imgClass = small ? "service-icon-img sm" : "service-icon-img";
    return `<img class="${imgClass}" data-plugin="${escapeHTML(id)}" src="/static/icons/${encodeURIComponent(id)}.svg" alt="" loading="lazy" onerror="this.classList.add('hidden');this.nextElementSibling?.classList.remove('hidden')"><span class="service-icon-fallback hidden">${escapeHTML(label)}</span>`;
  }
  function setView(next) {
    view = next;
    localStorage.setItem("triagedeck-view", next);
    $("#deck-view-panel")?.classList.toggle("hidden", next !== "deck");
    $("#inbox-view-panel")?.classList.toggle("hidden", next !== "inbox");
    $("#deck-view")?.classList.toggle("active", next === "deck");
    $("#deck-view")?.setAttribute("aria-pressed", String(next === "deck"));
    $("#inbox-view")?.classList.toggle("active", next === "inbox");
    $("#inbox-view")?.setAttribute("aria-pressed", String(next === "inbox"));
  }
  function actionsHTML(item, compact = false) {
    const restore = item.triage_state === "snoozed" || item.triage_state === "dismissed";
    const root = compact ? "inbox-actions" : "card-actions";
    return `<div class="${root}">
      <a class="action-open" href="${escapeHTML(safeHref(item.url))}" target="_blank" rel="noopener">Open ↗</a>
      ${restore
        ? `<button class="action-restore" type="button" data-action="restore" data-id="${escapeHTML(item.id)}">Restore</button>`
        : `<select class="snooze-select" data-id="${escapeHTML(item.id)}" aria-label="Snooze">
            <option value="">Snooze</option><option value="30">30m</option><option value="120">2h</option><option value="tomorrow">Tomorrow 9am</option>
          </select>
          <button class="action-dismiss" type="button" data-action="dismiss" data-id="${escapeHTML(item.id)}">Dismiss</button>`}
    </div>`;
  }
  function cardHTML(item) {
    const plugin = pluginFor(item.plugin_id);
    const due = dueLabel(item.due_at);
    const allLabels = item.labels || [];
    const maxCardLabels = 4;
    const labels = allLabels.slice(0, maxCardLabels).map((label) => `<span class="tag">${escapeHTML(label)}</span>`).join("")
      + (allLabels.length > maxCardLabels ? `<span class="tag tag-more">+${allLabels.length - maxCardLabels} more</span>` : "");
    const rawSummary = String(item.summary || "").trim();
    const plainSummary = stripMarkdown(rawSummary);
    const nonEmptyLines = rawSummary ? rawSummary.split(/\r?\n/).filter((l) => l.trim()).length : 0;
    const expandable = plainSummary.length > 165 || nonEmptyLines > 3 || /\|\s*---/.test(rawSummary) || /<details\b/i.test(rawSummary);
    const summaryHTML = plainSummary
      ? `<p class="summary summary-preview">${escapeHTML(plainSummary)}</p>${expandable
          ? `<div class="summary-full md-body hidden">${renderMarkdown(rawSummary)}</div><button type="button" class="summary-toggle" data-toggle-summary aria-expanded="false">Show more</button>`
          : ""}`
      : "";
    return `<article class="card ${selectedItemId === item.id ? "selected" : ""}" data-id="${escapeHTML(item.id)}">
      ${item.dispatch_summary ? `<div class="dispatch-banner">${escapeHTML(item.dispatch_summary)}</div>` : ""}
      <div class="card-body">
        <div class="card-meta">
          <span class="priority ${escapeHTML(item.priority)}">${item.priority === "critical" ? "P1 / Critical" : escapeHTML(item.priority)}</span>
          <span class="kind-tag">${escapeHTML(item.kind || "item")}</span>
          <span class="status-tag">${escapeHTML(item.status || item.triage_state)}</span>
        </div>
        <a class="card-title" href="${escapeHTML(item.url || "#")}" target="_blank" rel="noopener">${escapeHTML(item.title)}</a>
        ${summaryHTML}
        ${labels ? `<div class="labels">${labels}</div>` : ""}
        <div class="card-footer"><span>${escapeHTML(item.author || "Unknown")}</span><span>${due ? `<span class="due">${escapeHTML(due)}</span> · ` : ""}${escapeHTML(formatRelative(item.source_updated_at))}</span><button type="button" class="inspect-inline" data-inspect-card aria-label="Inspect ${escapeHTML(item.title)}">Inspect</button></div>
      </div>
      ${actionsHTML(item)}
    </article>`;
  }
  function renderDeck() {
    const deck = $("#deck-view-panel");
    if (!deck) return;
    const columns = bootstrap?.service_columns || bootstrap?.column_order || [];
    const itemsByColumn = {};
    for (const item of allItems) (itemsByColumn[item.plugin_id] ||= []).push(item);
    deck.innerHTML = columns.map((id) => {
      const plugin = pluginFor(id);
      const displayName = plugin?.display_name || id;
      const items = itemsByColumn[id] || [];
      const critical = items.filter((item) => item.priority === "critical").length;
      const accent = plugin?.accent_color || "#64748b";
      const lastSync = plugin?.sync_state?.last_fast_sync || plugin?.sync_state?.last_full_sync;
      const syncError = plugin?.sync_state?.last_error || "";
      const needsSetup = Boolean(plugin && !plugin.configured && !bootstrap?.demo_mode);
      const subtitle = needsSetup
        ? "Setup required"
        : syncError
          ? "Sync error"
          : (lastSync ? "Synced " + formatRelative(lastSync) : "Never synced");
      const setupHref = `/setup#plugin-${encodeURIComponent(id)}`;
      const logsHref = `/plugins/${encodeURIComponent(id)}/logs`;
      const errorBanner = syncError && !needsSetup
        ? `<div class="column-error-banner"><span>${escapeHTML(syncError)}</span><div class="column-error-actions"><a href="${setupHref}">Fix in Setup →</a><a href="${logsHref}" target="_blank" rel="noopener">View Logs ↗</a></div></div>`
        : "";
      const hasFilters = Boolean($("#search")?.value.trim() || $("#priority-filter")?.value);
      const isInboxZero = state === "active" && !hasFilters && !syncError;
      const isStubEmpty = Boolean(plugin?.is_stub && items.length === 0 && !needsSetup && !syncError);
      const emptyHTML = isStubEmpty
        ? `<div class="column-stub-notice" role="status">
            <strong>Live sync coming soon</strong>
            <p>${plugin.configured ? "Credentials saved. " : ""}Live sync for ${escapeHTML(displayName)} is not yet available — check Logs or Setup for details.</p>
          </div>`
        : isInboxZero
        ? `<div class="empty-celebrate" role="status">
            <div class="celebrate-icon" aria-hidden="true">🎂</div>
            <strong>Yay! All clear</strong>
            <p>Nothing waiting in ${escapeHTML(displayName)} right now.</p>
          </div>`
        : `<div class="empty">No items in this view</div>`;
      const bodyHTML = items.length
        ? errorBanner + items.map(cardHTML).join("")
        : needsSetup
          ? `<div class="column-setup-notice">
              <strong>${escapeHTML(displayName)} isn&rsquo;t connected yet</strong>
              <p>${escapeHTML(plugin?.auth_spec?.summary || "Add your credentials to start syncing items into this column.")}</p>
              <a class="button" href="${setupHref}">Configure ${escapeHTML(displayName)} →</a>
            </div>`
          : errorBanner + emptyHTML;
      return `<section class="column" style="--accent:${escapeHTML(accent)}">
        <header class="column-head">
          <span class="service-icon">${serviceIconHTML(plugin, id)}</span>
          <div class="column-title"><strong>${escapeHTML(displayName)}</strong><span class="sync-time ${needsSetup ? "needs-setup" : syncError ? "error" : ""}">${escapeHTML(subtitle)}</span></div>
          <div class="head-tools"><span class="count-badge" aria-label="${items.length} items">${items.length}</span>${critical ? `<span class="critical-badge pulse" aria-label="${critical} critical items">${critical}</span>` : ""}${needsSetup
            ? `<a class="refresh-column setup-shortcut" href="${setupHref}" aria-label="Configure ${escapeHTML(displayName)}" title="Configure ${escapeHTML(displayName)}">⚙</a>`
            : `<button type="button" class="refresh-column" data-plugin="${escapeHTML(id)}" aria-label="Refresh ${escapeHTML(displayName)}" title="Refresh ${escapeHTML(displayName)}">↻</button>`}</div>
        </header>
        <div class="cards">${bodyHTML}</div>
      </section>`;
    }).join("");
  }
  function renderInbox() {
    const list = $("#inbox-list");
    if (!list) return;
    list.innerHTML = allItems.length ? allItems.map((item) => {
      const plugin = pluginFor(item.plugin_id);
      const due = dueLabel(item.due_at);
      return `<div class="inbox-row ${selectedItemId === item.id ? "selected" : ""}" data-id="${escapeHTML(item.id)}">
        <span class="service-pill" style="border-left:3px solid ${escapeHTML(plugin?.accent_color || "#64748b")}">${serviceIconHTML(plugin, item.plugin_id, true)}<span>${escapeHTML(plugin?.display_name || item.plugin_id)}</span></span>
        <span class="priority ${escapeHTML(item.priority)}">${item.priority === "critical" ? "P1" : escapeHTML(item.priority)}</span>
        <div><a class="inbox-item-title" href="${escapeHTML(item.url || "#")}" target="_blank" rel="noopener">${escapeHTML(item.title)}</a><div class="inbox-summary">${escapeHTML(stripMarkdown(item.summary || ""))}</div></div>
        <span class="${due ? "due" : ""}">${escapeHTML(due || "—")}</span>
        <span>${escapeHTML(formatRelative(item.source_updated_at))}</span>
        ${actionsHTML(item, true)}
      </div>`;
    }).join("") : `<div class="empty">No items match these filters</div>`;
  }
  function updateSideRail() {
    const rail = $("#side-rail");
    const inspector = $("#inspector-panel");
    const focus = $("#focus-panel");
    const tabs = $("#side-rail-tabs");
    if (!rail || !inspector || !focus || !tabs) return;
    const inspectorOpen = Boolean(selectedItemId && !inspector.classList.contains("hidden"));
    rail.hidden = !focusEnabled && !inspectorOpen;
    tabs.classList.toggle("hidden", !(focusEnabled && inspectorOpen));
    inspector.classList.toggle("hidden", !(inspectorOpen && (!focusEnabled || sideRailTab === "inspector")));
    focus.classList.toggle("hidden", !focusEnabled || (inspectorOpen && sideRailTab !== "focus"));
    $("#inspector-tab")?.setAttribute("aria-selected", String(sideRailTab === "inspector"));
    $("#focus-tab")?.setAttribute("aria-selected", String(sideRailTab === "focus"));
  }
  function renderInspector() {
    const panel = $("#inspector-panel");
    if (!panel) return;
    const item = allItems.find((candidate) => candidate.id === selectedItemId);
    if (!item) {
      selectedItemId = null;
      panel.classList.add("hidden");
      updateSideRail();
      return;
    }
    const plugin = pluginFor(item.plugin_id);
    const due = dueLabel(item.due_at);
    const labels = (item.labels || []).map((label) => `<span class="tag">${escapeHTML(label)}</span>`).join("");
    const metadata = Object.entries(item.metadata || {})
      .filter(([key, value]) => key.toLowerCase() !== "demo" || value !== "true")
      .map(([key, value]) => `<span class="metadata-tag"><strong>${escapeHTML(key)}</strong><span>${escapeHTML(value)}</span></span>`).join("");
    panel.innerHTML = `<header class="inspector-heading">
      <span class="service-icon">${serviceIconHTML(plugin, item.plugin_id)}</span>
      <div class="inspector-service"><strong>${escapeHTML(plugin?.display_name || item.plugin_id)}</strong><span>Item details</span></div>
      <button type="button" class="inspector-close" aria-label="Close inspector">×</button>
    </header>
    <div class="inspector-content">
      <div class="card-meta"><span class="priority ${escapeHTML(item.priority)}">${item.priority === "critical" ? "P1 / Critical" : escapeHTML(item.priority)}</span><span class="kind-tag">${escapeHTML(item.kind || "item")}</span><span class="status-tag">${escapeHTML(item.status || item.triage_state)}</span></div>
      <a class="inspector-title" href="${escapeHTML(safeHref(item.url))}" target="_blank" rel="noopener">${escapeHTML(item.title)}</a>
      <div class="inspector-facts"><span>By ${escapeHTML(item.author || "Unknown")}</span><span>Updated ${escapeHTML(formatRelative(item.source_updated_at))}</span>${due ? `<span class="due">${escapeHTML(due)}</span>` : ""}</div>
      ${item.dispatch_summary ? `<div class="dispatch-banner">${escapeHTML(item.dispatch_summary)}</div>` : ""}
      ${item.summary ? `<div class="inspector-markdown md-body">${renderMarkdown(item.summary)}</div>` : `<p class="inspector-empty">No description available.</p>`}
      ${labels ? `<section class="inspector-tags"><h3>Labels</h3><div class="labels">${labels}</div></section>` : ""}
      ${metadata ? `<section class="inspector-tags"><h3>Metadata</h3><div class="metadata-list">${metadata}</div></section>` : ""}
    </div>
    <div class="inspector-actions">${actionsHTML(item)}</div>`;
    panel.classList.remove("hidden");
    updateSideRail();
  }
  function renderFocus() {
    const pulse = $("#queue-pulse");
    if (pulse) {
      const stats = [
        ["Active", itemCounts.active || 0, "active"],
        ["P1 Critical", itemCounts.critical || 0, "critical"],
        ["Snoozed", itemCounts.snoozed || 0, "snoozed"],
        ["Dismissed", itemCounts.dismissed || 0, "dismissed"],
      ];
      pulse.innerHTML = stats.map(([label, count, kind]) => `<div class="pulse-card pulse-${kind}"><span>${label}</span><strong>${count}</strong></div>`).join("");
    }
    const deadlines = $("#upcoming-deadlines");
    if (deadlines) {
      const upcoming = focusItems.filter((item) => item.due_at)
        .sort((a, b) => new Date(a.due_at) - new Date(b.due_at)).slice(0, 5);
      deadlines.innerHTML = upcoming.length ? upcoming.map((item) => `<button type="button" class="deadline-item" data-inspect-id="${escapeHTML(item.id)}">
        <span class="deadline-title">${escapeHTML(item.title)}</span><span class="due">${escapeHTML(dueLabel(item.due_at))}</span>
      </button>`).join("") : `<p class="focus-empty">No upcoming deadlines</p>`;
    }
    const services = $("#focus-services-section");
    if (services) {
      const disabledPlugins = (bootstrap?.plugins || []).filter((plugin) => !plugin.enabled);
      services.classList.toggle("hidden", disabledPlugins.length === 0);
      services.innerHTML = disabledPlugins.length ? `<details class="focus-services-details" open>
        <summary><span>Add a service</span><span class="focus-services-count">${disabledPlugins.length} available</span></summary>
        <div class="ghost-plugin-list">${disabledPlugins.map((plugin) => `<button type="button" class="ghost-plugin" data-enable-plugin="${escapeHTML(plugin.id)}">
          <span class="service-icon" style="--accent:${escapeHTML(plugin.accent_color || "#64748b")}">${serviceIconHTML(plugin)}</span>
          <span class="ghost-plugin-name">${escapeHTML(plugin.display_name)}</span><span class="ghost-enable-pill">+ Enable</span>
        </button>`).join("")}</div>
        <a class="ghost-setup-link" href="/setup">Manage all in Setup →</a>
      </details>` : "";
    }
  }
  function renderTodos(todos) {
    const list = $("#todo-list");
    if (!list) return;
    list.innerHTML = todos.length ? todos.map((todo) => `<div class="todo-row ${todo.completed ? "completed" : ""}" data-todo-id="${escapeHTML(todo.id)}">
      <input type="checkbox" class="todo-checkbox" data-todo-toggle aria-label="Complete ${escapeHTML(todo.title)}" ${todo.completed ? "checked" : ""}>
      <span class="todo-priority priority ${escapeHTML(todo.priority)}">${escapeHTML(todo.priority)}</span>
      <span class="todo-title">${escapeHTML(todo.title)}</span>
      <button type="button" class="todo-delete" data-todo-delete aria-label="Delete ${escapeHTML(todo.title)}">×</button>
    </div>`).join("") : `<p class="focus-empty">No quick todos yet</p>`;
  }
  async function loadTodos() {
    const data = await api("/api/todos");
    renderTodos(data.todos || []);
  }
  function setFocusEnabled(enabled) {
    focusEnabled = enabled;
    localStorage.setItem("triagedeck-focus-panel", String(enabled));
    $("#focus-toggle")?.setAttribute("aria-pressed", String(enabled));
    if (!selectedItemId) sideRailTab = "focus";
    updateSideRail();
  }
  let baseFaviconImg = null;
  function updateFaviconBadge(activeCount, criticalCount) {
    const link = $('link[rel="icon"]');
    if (!link) return;
    if (!activeCount || activeCount <= 0) {
      link.href = "/static/triagedeck-icon.png";
      return;
    }
    const draw = (img) => {
      const size = 64;
      const canvas = document.createElement("canvas");
      canvas.width = size;
      canvas.height = size;
      const ctx = canvas.getContext("2d");
      if (!ctx) return;
      ctx.drawImage(img, 0, 0, size, size);
      const label = activeCount > 99 ? "99+" : String(activeCount);
      const radius = label.length > 2 ? 20 : 17;
      const cx = size - radius;
      const cy = radius;
      ctx.beginPath();
      ctx.arc(cx, cy, radius, 0, Math.PI * 2);
      ctx.fillStyle = criticalCount > 0 ? "#e11d48" : "#2563eb";
      ctx.fill();
      ctx.lineWidth = 3;
      ctx.strokeStyle = "#080d14";
      ctx.stroke();
      ctx.fillStyle = "#ffffff";
      ctx.font = `900 ${label.length > 2 ? 16 : label.length > 1 ? 20 : 22}px system-ui, -apple-system, sans-serif`;
      ctx.textAlign = "center";
      ctx.textBaseline = "middle";
      ctx.fillText(label, cx, cy + 1);
      link.href = canvas.toDataURL("image/png");
    };
    if (baseFaviconImg && baseFaviconImg.complete) {
      draw(baseFaviconImg);
      return;
    }
    baseFaviconImg = new Image();
    baseFaviconImg.onload = () => draw(baseFaviconImg);
    baseFaviconImg.src = "/static/triagedeck-icon.png";
  }
  function updateTabIndicator(counts) {
    const title = bootstrap?.title || "TriageDeck";
    const active = Number(counts?.active || 0);
    const critical = Number(counts?.critical || 0);
    if (active > 0 && critical > 0) {
      document.title = `(${active} · ${critical} P1) ${title}`;
    } else if (active > 0) {
      document.title = `(${active}) ${title}`;
    } else {
      document.title = title;
    }
    updateFaviconBadge(active, critical);
  }
  async function loadItems() {
    const params = new URLSearchParams();
    params.set("state", state);
    const q = $("#search")?.value.trim();
    if (q) params.set("q", q);
    const priority = $("#priority-filter")?.value;
    if (priority) params.set("priority", priority);
    params.set("sort", $("#sort-select")?.value || bootstrap?.default_sort || "priority");
    try {
      const data = await api(`/api/items?${params}`);
      allItems = data.items || [];
      itemCounts = data.counts || {};
      updateTabIndicator(data.counts);
      renderDeck();
      renderInbox();
      renderInspector();
      try {
        const focusData = await api("/api/items?state=active&sort=due");
        focusItems = focusData.items || [];
      } catch (error) {
        focusItems = [];
        toast(error.message);
      }
      renderFocus();
    } catch (error) { toast(error.message); }
  }
  function openInspector(id) {
    if (!allItems.some((item) => item.id === id)) return;
    selectedItemId = id;
    sideRailTab = "inspector";
    renderDeck();
    renderInbox();
    renderInspector();
  }
  async function triage(id, nextState, options = {}) {
    try {
      await api(`/api/items/${encodeURIComponent(id)}/triage`, {method:"POST",body:JSON.stringify({state:nextState,...options})});
      toast(nextState === "dismissed" ? "Item dismissed" : nextState === "active" ? "Item restored" : "Item snoozed");
      await loadItems();
    } catch (error) { toast(error.message); }
  }
  async function dispatch(id) {
    try {
      const data = await api(`/api/items/${encodeURIComponent(id)}/dispatch`, {method:"POST",body:JSON.stringify({action:"triage_summary",notes:""})});
      toast(data.result.status === "stubbed" ? "Phase 2 dispatch stub logged" : "Dispatch completed");
      await loadItems();
    } catch (error) { toast(error.message); }
  }
  async function syncPlugin(id) {
    try {
      toast(`Syncing ${pluginFor(id)?.display_name || id}...`);
      await api(`/api/plugins/${encodeURIComponent(id)}/sync`, {method:"POST",body:JSON.stringify({mode:"full"})});
      toast("Sync complete");
      await loadBootstrap();
      await loadItems();
    } catch (error) { toast(error.message); }
  }
  async function enablePlugin(id) {
    const plugin = pluginFor(id);
    if (!plugin) return;
    try {
      await api(`/api/plugins/${encodeURIComponent(id)}/enabled`, {method:"POST",body:JSON.stringify({enabled:true})});
      await loadBootstrap();
      await loadItems();
      toast(`${plugin.display_name} enabled`);
    } catch (error) { toast(error.message); }
  }
  function bindDeckEvents() {
    document.addEventListener("change", (event) => {
      if (event.target.matches(".snooze-select") && event.target.value) {
        const id = event.target.dataset.id;
        const value = event.target.value;
        if (value === "tomorrow") {
          const tomorrow = new Date();
          tomorrow.setDate(tomorrow.getDate() + 1);
          tomorrow.setHours(9,0,0,0);
          triage(id, "snoozed", {snooze_until: tomorrow.toISOString()});
        } else triage(id, "snoozed", {snooze_minutes:Number(value)});
        event.target.value = "";
      }
    });
    document.addEventListener("click", (event) => {
      const target = event.target;
      if (target.closest("#focus-close")) {
        setFocusEnabled(false);
        return;
      }
      const closeInspector = target.closest("#inspector-panel .inspector-close");
      if (closeInspector) {
        selectedItemId = null;
        $("#inspector-panel")?.classList.add("hidden");
        sideRailTab = "focus";
        renderDeck();
        renderInbox();
        updateSideRail();
        return;
      }
      const tab = target.closest("#inspector-tab, #focus-tab");
      if (tab) {
        sideRailTab = tab.id === "focus-tab" ? "focus" : "inspector";
        updateSideRail();
        return;
      }
      const focusToggle = target.closest("#focus-toggle");
      if (focusToggle) {
        setFocusEnabled(focusToggle.getAttribute("aria-pressed") !== "true");
        return;
      }
      const enable = target.closest("[data-enable-plugin]");
      if (enable) {
        enablePlugin(enable.dataset.enablePlugin);
        return;
      }
      const deadline = target.closest("[data-inspect-id]");
      if (deadline) {
        openInspector(deadline.dataset.inspectId);
        return;
      }
      const inspectCard = target.closest("[data-inspect-card]");
      if (inspectCard) {
        openInspector(inspectCard.closest(".card")?.dataset.id);
        return;
      }
      const toggleSummary = event.target.closest("[data-toggle-summary]");
      if (toggleSummary) {
        const card = toggleSummary.closest(".card-body");
        const preview = card?.querySelector(".summary-preview");
        const full = card?.querySelector(".summary-full");
        if (preview && full) {
          const expanded = toggleSummary.getAttribute("aria-expanded") === "true";
          preview.classList.toggle("hidden", !expanded);
          full.classList.toggle("hidden", expanded);
          toggleSummary.setAttribute("aria-expanded", String(!expanded));
          toggleSummary.textContent = expanded ? "Show more" : "Show less";
        }
        return;
      }
      const refresh = event.target.closest(".refresh-column");
      if (refresh) syncPlugin(refresh.dataset.plugin);
      const action = event.target.closest("[data-action]");
      if (action) {
        const id = action.dataset.id;
        if (action.dataset.action === "dismiss") triage(id, "dismissed");
        if (action.dataset.action === "restore") triage(id, "active");
        if (action.dataset.action === "dispatch") dispatch(id);
        return;
      }
      if (target.closest("a, button, select, details, summary")) return;
      const card = target.closest(".card");
      const row = target.closest(".inbox-row");
      if (card || row) openInspector((card || row).dataset.id);
    });
    document.addEventListener("keydown", (event) => {
      if (event.key === "Escape" && selectedItemId) {
        selectedItemId = null;
        $("#inspector-panel")?.classList.add("hidden");
        sideRailTab = "focus";
        renderDeck();
        renderInbox();
        updateSideRail();
      }
    });
    $("#todo-form")?.addEventListener("submit", async (event) => {
      event.preventDefault();
      const input = $("#todo-input");
      const title = input.value.trim();
      if (!title) return;
      const button = $("button[type=submit]", event.currentTarget);
      button.disabled = true;
      try {
        await api("/api/todos", {method:"POST",body:JSON.stringify({title,priority:$("#todo-priority").value})});
        input.value = "";
        await loadTodos();
      } catch (error) { toast(error.message); }
      finally { button.disabled = false; }
    });
    $("#todo-list")?.addEventListener("change", async (event) => {
      const checkbox = event.target.closest("[data-todo-toggle]");
      if (!checkbox) return;
      const row = checkbox.closest("[data-todo-id]");
      try {
        await api(`/api/todos/${encodeURIComponent(row.dataset.todoId)}`, {method:"PATCH",body:JSON.stringify({completed:checkbox.checked})});
        await loadTodos();
      } catch (error) { toast(error.message); }
    });
    $("#todo-list")?.addEventListener("click", async (event) => {
      const button = event.target.closest("[data-todo-delete]");
      if (!button) return;
      const row = button.closest("[data-todo-id]");
      try {
        await api(`/api/todos/${encodeURIComponent(row.dataset.todoId)}`, {method:"DELETE"});
        await loadTodos();
      } catch (error) { toast(error.message); }
    });
  }
  async function initDashboard() {
    await loadBootstrap();
    const stored = localStorage.getItem("triagedeck-view");
    setView(stored || bootstrap.default_view || "deck");
    setFocusEnabled(localStorage.getItem("triagedeck-focus-panel") === "true");
    $("#sort-select").value = bootstrap.default_sort || "priority";
    $("#deck-view")?.addEventListener("click", () => setView("deck"));
    $("#inbox-view")?.addEventListener("click", () => setView("inbox"));
    $("#state-pills")?.addEventListener("click", (event) => {
      const button = event.target.closest("button[data-state]");
      if (!button) return;
      state = button.dataset.state;
      $$("#state-pills button").forEach((b) => {
        const active = b === button;
        b.classList.toggle("active", active);
        b.setAttribute("aria-pressed", String(active));
      });
      loadItems();
    });
    $$("#state-pills button").forEach((b) => b.setAttribute("aria-pressed", String(b.classList.contains("active"))));
    $("#search")?.addEventListener("input", () => {
      clearTimeout(searchTimer);
      searchTimer = setTimeout(loadItems, 180);
    });
    $("#priority-filter")?.addEventListener("change", loadItems);
    $("#sort-select")?.addEventListener("change", loadItems);
    $("#sync-now")?.addEventListener("click", async () => {
      const button = $("#sync-now");
      button.disabled = true;
      try { await api("/api/sync", {method:"POST",body:"{}"}); await loadBootstrap(); await loadItems(); toast("Sync complete"); }
      catch (error) { toast(error.message); }
      finally { button.disabled = false; }
    });
    bindDeckEvents();
    initBriefUI();
    await loadItems();
    try { await loadTodos(); } catch (error) { toast(error.message); }
    setInterval(() => { if (!document.hidden) { loadItems(); refreshBriefStatus(); } }, 60000);
  }

  function updateBriefToggle() {
    const btn = $("#brief-toggle");
    if (!btn) return;
    const status = briefStatus || bootstrap?.ai_brief || null;
    const detected = status?.detected_providers || [];
    const show = Boolean(status && status.enabled && detected.length > 0);
    btn.classList.toggle("hidden", !show);
    btn.setAttribute("aria-expanded", String(briefOpen && show));
    btn.classList.toggle("active", briefOpen && show);
    const dot = $("#brief-alert-dot");
    const hasAlert = Boolean(status?.urgent_alert);
    if (dot) dot.classList.toggle("hidden", !hasAlert);
    btn.classList.toggle("has-alert", hasAlert);
    btn.title = hasAlert
      ? `Daily Brief — ${status.urgent_alert_count || 1} new urgent item(s)`
      : (status?.has_brief && status.generated_at ? `Daily Brief (updated ${formatDate(status.generated_at)})` : "Generate AI Daily Brief");
  }

  function renderBriefPanel() {
    const panel = $("#brief-panel");
    if (!panel) return;
    const status = briefStatus || bootstrap?.ai_brief || null;
    if (!briefOpen || !status?.enabled) {
      panel.classList.add("hidden");
      return;
    }
    panel.classList.remove("hidden");
    const providerLabel = briefData?.provider || status.active_provider || status.provider || "auto";
    const metaParts = [];
    if (status.generated_at || briefData?.generated_at) metaParts.push(`Updated ${formatDate(briefData?.generated_at || status.generated_at)}`);
    if (status.new_since_count > 0) metaParts.push(`${status.new_since_count} new since`);
    if (status.urgent_alert && status.urgent_alert_count > 0) metaParts.push(`${status.urgent_alert_count} new urgent`);

    const renderGroup = (title, items, tone) => {
      if (!items || items.length === 0) {
        return `<div class="brief-group brief-group-${tone}"><h3>${escapeHTML(title)}</h3><p class="brief-empty">Nothing flagged.</p></div>`;
      }
      return `<div class="brief-group brief-group-${tone}"><h3>${escapeHTML(title)}</h3><ul class="brief-list">${items.map((item) => `<li><button type="button" class="brief-item" data-brief-open="${escapeHTML(item.id)}"><span class="brief-source">${escapeHTML(item.source || "item")}</span><span class="brief-item-copy"><strong>${escapeHTML(item.title || item.id)}</strong>${item.reason ? `<span>${escapeHTML(item.reason)}</span>` : ""}</span></button></li>`).join("")}</ul></div>`;
    };

    let bodyHTML = "";
    if (briefLoading) {
      bodyHTML = `<p class="brief-state">Generating daily brief via ${escapeHTML(providerLabel)}...</p>`;
    } else if (briefError) {
      bodyHTML = `<p class="brief-state brief-error">${escapeHTML(briefError)}</p>`;
    } else if (!briefData) {
      bodyHTML = `<p class="brief-state">No brief generated yet. Click Refresh to summarize your active queue.</p>`;
    } else {
      bodyHTML = `<p class="brief-summary">${escapeHTML(briefData.summary || "No summary returned.")}</p>
        <div class="brief-sections">
          ${renderGroup("Urgent / Act Now", briefData.urgent, "urgent")}
          ${renderGroup("Easy Wins", briefData.easy_wins, "easy")}
          ${renderGroup("Slipping", briefData.slipping, "slipping")}
        </div>`;
    }

    panel.innerHTML = `<header class="brief-head">
      <div class="brief-head-title">
        <span class="eyebrow">DAILY BRIEF</span>
        <span class="brief-provider">via ${escapeHTML(providerLabel)}</span>
        ${metaParts.length ? `<span class="brief-meta">${escapeHTML(metaParts.join(" · "))}</span>` : ""}
      </div>
      <div class="brief-head-actions">
        <button type="button" class="button secondary brief-action" data-brief-refresh ${briefLoading ? "disabled" : ""}>${briefLoading ? "Running..." : "Refresh"}</button>
        <button type="button" class="inspector-close" data-brief-close aria-label="Collapse Daily Brief" title="Collapse Daily Brief">×</button>
      </div>
    </header>${bodyHTML}`;
  }

  async function refreshBriefStatus() {
    try {
      const resp = await api("/api/brief");
      briefStatus = resp.ai_brief || null;
      if (resp.brief) briefData = resp.brief;
      updateBriefToggle();
      if (briefOpen) renderBriefPanel();
    } catch (_) { /* ignore when unavailable */ }
  }

  async function generateBrief(force = true) {
    briefLoading = true;
    briefError = "";
    renderBriefPanel();
    updateBriefToggle();
    try {
      const resp = await api("/api/brief/generate", {method:"POST", body:JSON.stringify({force})});
      briefStatus = resp.ai_brief || briefStatus;
      briefData = resp.brief || briefData;
    } catch (error) {
      briefError = error.message || "Failed to generate brief.";
    } finally {
      briefLoading = false;
      updateBriefToggle();
      renderBriefPanel();
    }
  }

  function initBriefUI() {
    briefStatus = bootstrap?.ai_brief || null;
    updateBriefToggle();
    $("#brief-toggle")?.addEventListener("click", async () => {
      briefOpen = !briefOpen;
      updateBriefToggle();
      if (!briefOpen) { renderBriefPanel(); return; }
      renderBriefPanel();
      await refreshBriefStatus();
      if (briefStatus?.urgent_alert) {
        try { await api("/api/brief/ack", {method:"POST", body:"{}"}); briefStatus.urgent_alert = false; briefStatus.urgent_alert_count = 0; updateBriefToggle(); } catch (_) {}
      }
      if (!briefData && !briefLoading && briefStatus?.enabled) {
        await generateBrief(true);
      }
    });
    $("#brief-panel")?.addEventListener("click", async (event) => {
      if (event.target.closest("[data-brief-close]")) {
        briefOpen = false;
        updateBriefToggle();
        renderBriefPanel();
        return;
      }
      if (event.target.closest("[data-brief-refresh]")) {
        await generateBrief(true);
        return;
      }
      const openBtn = event.target.closest("[data-brief-open]");
      if (openBtn) {
        const id = openBtn.dataset.briefOpen;
        if (id && typeof openInspector === "function") openInspector(id);
      }
    });
  }
  function renderSetup() {
    const grid = $("#setup-grid");
    if (!grid) return;
    const plugins = bootstrap?.plugins || [];
    const detectedCLIs = bootstrap?.detected_clis || {};
    const enabledCount = plugins.filter((plugin) => plugin.enabled).length;
    const toggleBar = $("#plugin-toggle-bar");
    if (toggleBar) {
      toggleBar.innerHTML = `<div class="plugin-toggle-heading"><div><h2>Installed Plugins</h2><p>${enabledCount} of ${plugins.length} plugins enabled</p></div></div>
        <div class="plugin-toggle-list">${plugins.map((plugin) => `<article class="plugin-toggle-tile ${plugin.enabled ? "enabled" : ""}" style="--accent:${escapeHTML(plugin.accent_color || "#64748b")}">
          <span class="service-icon">${serviceIconHTML(plugin)}</span>
          <div class="plugin-toggle-info">
            <strong title="${escapeHTML(plugin.display_name)}">${escapeHTML(plugin.display_name)}${plugin.is_stub ? ` <span class="badge stub">Phase 1 Stub</span>` : ""}</strong>
            <span class="plugin-toggle-status ${plugin.configured ? "configured" : ""}">${plugin.configured ? "Configured" : "Needs Setup"}</span>
          </div>
          <label class="plugin-switch">
            <input type="checkbox" role="switch" data-toggle-plugin="${escapeHTML(plugin.id)}" ${plugin.enabled ? "checked" : ""} aria-label="${plugin.enabled ? "Disable" : "Enable"} ${escapeHTML(plugin.display_name)}">
            <span class="plugin-switch-track" aria-hidden="true"></span>
          </label>
        </article>`).join("")}</div>`;
    }
    const enabledPlugins = plugins.filter((plugin) => plugin.enabled);
    const briefCardHTML = (() => {
      const brief = bootstrap?.ai_brief || {enabled:false, provider:"auto", auto_interval:"manual", only_if_changed:true, urgent_interrupt:true, detected_providers:[]};
      const detected = brief.detected_providers || [];
      const pills = ["claude", "copilot", "opencode", "agy", "gemini"].map((name) => {
        const ok = detected.includes(name);
        return `<span class="brief-cli-pill ${ok ? "detected" : ""}">${escapeHTML(name)}${ok ? " ✓" : ""}</span>`;
      }).join("");
      const providerOptions = [`<option value="auto"${brief.provider === "auto" ? " selected" : ""}>Auto (${escapeHTML(brief.active_provider || "first detected")})</option>`]
        .concat(detected.map((name) => `<option value="${escapeHTML(name)}"${brief.provider === name ? " selected" : ""}>${escapeHTML(name)}</option>`)).join("");
      return `<article id="ai-brief-setup" class="setup-card brief-setup-card" style="--accent:#6366f1">
        <header class="setup-card-head">
          <div class="title"><h2>AI Daily Brief</h2><p>Summarize active items across all services using a local AI CLI so urgent issues and easy wins never get lost in the noise.</p></div>
          <span class="status ${brief.enabled ? "configured" : ""}">${brief.enabled ? "Enabled" : "Disabled"}</span>
        </header>
        <div class="setup-body">
          <div class="brief-cli-row"><span class="brief-cli-label">Detected CLIs:</span>${pills}</div>
          <form id="brief-settings-form" class="credential-form brief-settings-form">
            <div class="brief-toggle-row brief-span-2">
              <label class="plugin-switch">
                <input type="checkbox" role="switch" name="enabled"${brief.enabled ? " checked" : ""}${detected.length === 0 ? " disabled" : ""} aria-label="Enable AI Daily Brief">
                <span class="plugin-switch-track" aria-hidden="true"></span>
              </label>
              <span class="brief-toggle-copy"><strong>Enable AI Daily Brief</strong>${detected.length === 0 ? ` <span class="brief-muted">(no supported AI CLI detected — install claude, copilot, opencode, agy, or gemini)</span>` : ""}</span>
            </div>
            <div class="field"><label for="brief-provider">AI CLI Provider</label><select id="brief-provider" name="provider"${detected.length === 0 ? " disabled" : ""}>${providerOptions}</select></div>
            <div class="field brief-enabled-only${brief.enabled ? "" : " hidden"}"><label for="brief-interval">Auto-generate cadence</label><select id="brief-interval" name="auto_interval">
              <option value="manual"${brief.auto_interval === "manual" ? " selected" : ""}>Manual only</option>
              <option value="30m"${brief.auto_interval === "30m" ? " selected" : ""}>Every 30 minutes</option>
              <option value="2h"${brief.auto_interval === "2h" ? " selected" : ""}>Every 2 hours</option>
              <option value="daily"${brief.auto_interval === "daily" ? " selected" : ""}>Once daily</option>
            </select></div>
            <label class="brief-check brief-span-2 brief-enabled-only${brief.enabled ? "" : " hidden"}"><input type="checkbox" name="only_if_changed"${brief.only_if_changed !== false ? " checked" : ""}><span>Only re-run when active items have changed</span></label>
            <label class="brief-check brief-span-2 brief-enabled-only${brief.enabled ? "" : " hidden"}"><input type="checkbox" name="urgent_interrupt"${brief.urgent_interrupt !== false ? " checked" : ""}><span>Alert &amp; regenerate early when a new Critical or High item arrives</span></label>
            <div class="setup-buttons">
              <button class="button" type="submit">Save Brief Settings</button>
              <button class="button secondary" type="button" data-brief-test${!brief.enabled || detected.length === 0 ? " disabled" : ""}>Generate Brief Now</button>
              ${brief.generated_at ? `<span class="brief-setup-meta">Last updated ${escapeHTML(formatDate(brief.generated_at))}</span>` : ""}
            </div>
          </form>
        </div>
      </article>`;
    })();
    if (enabledPlugins.length === 0) {
      grid.innerHTML = `${briefCardHTML}<div class="setup-empty"><strong>No plugins enabled</strong><span>Enable a plugin above to configure its credentials and sync schedule.</span></div>`;
      return;
    }
    grid.innerHTML = `${briefCardHTML}` + enabledPlugins.map((plugin) => {
      const auth = plugin.auth_spec || {};
      const isM365 = plugin.id === "microsoft365";
      const additionalFields = auth.additional_fields || [];
      const urlFields = additionalFields.filter((field) => /(?:_URL|_SITE)$/.test(field.env_key || ""));
      const remainingFields = additionalFields.filter((field) => !/(?:_URL|_SITE)$/.test(field.env_key || ""));
      const fields = [...urlFields];
      if (auth.env_key) fields.push({env_key:auth.env_key,label:`${auth.provider_name || plugin.display_name} token`,placeholder:auth.token_placeholder,secret:true,required:true,help_text:""});
      fields.push(...remainingFields);
      const fieldHTML = fields.map((field) => {
        const set = plugin.field_set?.[field.env_key] || plugin.env_status?.[field.env_key];
        const savedVal = !field.secret ? (plugin.field_values?.[field.env_key] || "") : "";
        const placeholder = field.secret && set ? "Stored — leave blank to keep" : (field.placeholder || "");
        const isUrlField = /(?:_URL|_SITE)$/.test(field.env_key || "");
        const isPickable = Boolean(field.pickable);
        const errMsg = isUrlField ? validateSetupField(field.env_key, savedVal) : "";
        const errId = `${plugin.id}-${field.env_key}-error`;
        const inputEl = `<input id="${escapeHTML(plugin.id)}-${escapeHTML(field.env_key)}" data-env="${escapeHTML(field.env_key)}" type="${field.secret ? "password" : "text"}" value="${escapeHTML(savedVal)}" placeholder="${escapeHTML(placeholder)}" autocomplete="off"${isUrlField ? ` aria-invalid="${errMsg ? "true" : "false"}" aria-describedby="${escapeHTML(errId)}"` : ""}>`;
        return `<div class="field${isPickable ? " field-pickable" : ""}">
          <label for="${escapeHTML(plugin.id)}-${escapeHTML(field.env_key)}">${escapeHTML(field.label || field.env_key)}${set ? `<span class="already-set">Already set</span>` : ""}${field.required ? " *" : ""}</label>
          ${isPickable
            ? `<div class="field-input-row">${inputEl}<button class="button secondary field-browse" type="button" data-browse-plugin="${escapeHTML(plugin.id)}" data-browse-field="${escapeHTML(field.env_key)}" aria-expanded="false">Browse ▾</button></div><div class="field-picker hidden" data-picker-for="${escapeHTML(field.env_key)}"></div>`
            : inputEl}
          ${isUrlField ? `<p id="${escapeHTML(errId)}" class="field-error${errMsg ? "" : " hidden"}" data-field-error="${escapeHTML(field.env_key)}" role="alert">${escapeHTML(errMsg)}</p>` : ""}
        </div>`;
      }).join("");
      const sync = plugin.sync_state || {};
      const schedule = plugin.schedule_info || {};
      const authLinks = resolveDynamicLinks(plugin, plugin.field_values || {});
      const m365Note = plugin.auth_mode === "az_cli"
        ? "Using Azure CLI session."
        : plugin.sso_configured ? "Signed in via Microsoft SSO (auto-refreshing)." : "";
      const authMode = plugin.field_values || {};
      const cliNote = plugin.id === "salesforce" && authMode.SALESFORCE_AUTH_MODE === "sf_cli"
        ? "Connected via Salesforce CLI (sf)"
        : plugin.id === "ado" && authMode.ADO_AUTH_MODE === "az_cli"
          ? "Connected via Azure CLI (az)"
          : plugin.id === "github" && authMode.GITHUB_AUTH_MODE === "gh_cli"
            ? "Connected via GitHub CLI (gh)"
            : "";
      const cliBox = plugin.id === "salesforce" && (detectedCLIs.sf || authMode.SALESFORCE_AUTH_MODE === "sf_cli")
        ? `<section class="cli-sso-box" aria-label="Salesforce CLI sign-in"><div><strong>Salesforce CLI (<code>sf</code>) detected</strong>${cliNote ? `<p class="cli-auth-note">${escapeHTML(cliNote)}</p>` : ""}</div><button class="button" type="button" data-salesforce-sfcli>Connect via Salesforce CLI</button></section>`
        : plugin.id === "ado" && (detectedCLIs.az || authMode.ADO_AUTH_MODE === "az_cli")
          ? `<section class="cli-sso-box" aria-label="Azure DevOps CLI sign-in"><div><strong>Azure CLI (<code>az</code>) detected</strong>${cliNote ? `<p class="cli-auth-note">${escapeHTML(cliNote)}</p>` : ""}</div><button class="button" type="button" data-ado-azcli>Use Azure CLI SSO</button></section>`
          : plugin.id === "github" && (detectedCLIs.gh || authMode.GITHUB_AUTH_MODE === "gh_cli")
            ? `<section class="cli-sso-box" aria-label="GitHub CLI sign-in"><div><strong>GitHub CLI (<code>gh</code>) detected</strong>${cliNote ? `<p class="cli-auth-note">${escapeHTML(cliNote)}</p>` : ""}</div><button class="button" type="button" data-github-ghcli>Use GitHub CLI (<code>gh</code>)</button></section>`
            : "";
      const m365Box = isM365 ? `<section class="m365-sso-box" aria-label="Microsoft 365 sign-in">
        <div class="m365-sso-actions">
          <button class="button" type="button" data-m365-signin>Sign in with Microsoft</button>
          <button class="button ${detectedCLIs.az ? "" : "secondary"}" type="button" data-m365-azcli>${detectedCLIs.az ? "Use Azure CLI (<code>az</code> detected)" : "Use Azure CLI (az login)"}</button>
        </div>
        ${m365Note ? `<p class="m365-auth-note">${escapeHTML(m365Note)}</p>` : ""}
        <div id="m365-device-flow" class="m365-device-flow hidden">
          <p class="m365-device-instructions">Enter this code on Microsoft's sign-in page:</p>
          <div class="m365-device-code-row"><code data-m365-user-code></code><button class="button secondary" type="button" data-m365-copy>Copy Code</button></div>
          <div class="m365-device-actions"><a class="button secondary" data-m365-verification target="_blank" rel="noopener">Open Microsoft Sign-In ↗</a><button class="button secondary" type="button" data-m365-cancel>Cancel</button></div>
          <p class="m365-device-status" data-m365-status role="status" aria-live="polite">Waiting for Microsoft sign-in...</p>
        </div>
      </section>` : "";
      const authGuide = isM365 ? "" : `<details class="auth-guide" open>
            <summary>Guided authentication</summary>
            ${auth.summary ? `<p class="sync-message">${escapeHTML(auth.summary)}</p>` : ""}
            ${authLinks.primary.url ? `<a class="deep-link" data-deep-link="primary" title="${escapeHTML(authLinks.primary.label)}" href="${escapeHTML(authLinks.primary.url)}" target="_blank" rel="noopener">${escapeHTML(authLinks.primary.label)} →</a>` : ""}
            ${authLinks.extras.map((link, index) => `<a class="deep-link" data-deep-link="extra-${index}" title="${escapeHTML(link.label)}" href="${escapeHTML(link.url)}" target="_blank" rel="noopener">${escapeHTML(link.label)} →</a>`).join("")}
            ${(auth.scopes || []).length ? `<div class="scopes">${auth.scopes.map((scope) => `<span class="tag">${escapeHTML(scope)}</span>`).join("")}</div>` : ""}
            ${(auth.steps || []).length ? `<ol class="step-list">${auth.steps.map((step) => `<li>${escapeHTML(step)}</li>`).join("")}</ol>` : ""}
          </details>`;
      return `<article id="plugin-${escapeHTML(plugin.id)}" class="setup-card" style="--accent:${escapeHTML(plugin.accent_color || "#64748b")}">
        <header class="setup-card-head">
          <span class="service-icon">${serviceIconHTML(plugin)}</span>
          <div class="title"><h2>${escapeHTML(plugin.display_name)}${plugin.is_stub ? ` <span class="badge stub">Phase 1 Stub</span>` : ""}</h2><p>${escapeHTML(plugin.description || "")}</p></div>
          <span class="status ${plugin.configured ? "configured" : ""}">${plugin.configured ? "Configured" : "Needs Setup"}</span>
        </header>
        <div class="setup-body">
          <div class="schedule-row">
            <div class="schedule-box"><span>Fast schedule</span><strong>${escapeHTML(schedule.fast_schedule || "Not configured")}</strong></div>
            <div class="schedule-box"><span>Full schedule</span><strong>${escapeHTML(schedule.full_schedule || "Not configured")}</strong></div>
          </div>
          <div class="schedule-row">
            <div class="schedule-box"><span>Last fast sync</span><strong>${sync.last_fast_sync ? formatDate(sync.last_fast_sync) : "Never"}</strong></div>
            <div class="schedule-box"><span>Last full sync</span><strong>${sync.last_full_sync ? formatDate(sync.last_full_sync) : "Never"}</strong></div>
          </div>
          <div class="sync-message ${sync.last_error ? "error" : ""}">${escapeHTML(sync.last_error || sync.last_message || "No recent sync message")}</div>
          ${m365Box}
          ${cliBox}
          ${authGuide}
          <form class="credential-form" data-plugin="${escapeHTML(plugin.id)}">${isM365 ? `<details class="advanced-auth"><summary>Advanced: Custom Entra App or Manual Token</summary>${fieldHTML}
            ${authLinks.primary.url ? `<a class="deep-link" data-deep-link="primary" title="${escapeHTML(authLinks.primary.label)}" href="${escapeHTML(authLinks.primary.url)}" target="_blank" rel="noopener">${escapeHTML(authLinks.primary.label)} →</a>` : ""}
            ${authLinks.extras.map((link, index) => `<a class="deep-link" data-deep-link="extra-${index}" title="${escapeHTML(link.label)}" href="${escapeHTML(link.url)}" target="_blank" rel="noopener">${escapeHTML(link.label)} →</a>`).join("")}
          </details>` : fieldHTML}<div class="setup-buttons"><button class="button" type="submit">Save to .env</button><button class="button secondary" type="button" data-sync="fast">Fast Sync</button><button class="button secondary" type="button" data-sync="full">Full Sync</button><a class="button secondary" href="/plugins/${encodeURIComponent(plugin.id)}/logs" target="_blank" rel="noopener">Logs ↗</a></div></form>
        </div>
      </article>`;
    }).join("");
  }
  async function initSetup() {
    await loadBootstrap();
    renderSetup();
    let m365PollTimer = null;
    const stopM365Polling = () => {
      if (m365PollTimer !== null) clearTimeout(m365PollTimer);
      m365PollTimer = null;
    };
    const showM365Status = (status) => {
      const panel = $("#m365-device-flow");
      if (!panel) return;
      panel.classList.toggle("hidden", status.status !== "pending" && status.status !== "error");
      const hasCode = Boolean(status.user_code);
      const codeRow = $(".m365-device-code-row", panel);
      const instructions = $(".m365-device-instructions", panel);
      if (codeRow) codeRow.classList.toggle("hidden", !hasCode);
      if (instructions) {
        instructions.textContent = hasCode
          ? "Enter this code on Microsoft's sign-in page:"
          : "Complete Microsoft sign-in in the browser tab that opened:";
      }
      $("[data-m365-user-code]", panel).textContent = status.user_code || "";
      const link = $("[data-m365-verification]", panel);
      const href = safeHref(status.auth_url || status.verification_uri);
      link.href = href;
      link.classList.toggle("hidden", href === "#");
      $("[data-m365-status]", panel).textContent = status.status === "error"
        ? (status.error || "Microsoft sign-in failed. Try again.")
        : "Waiting for Microsoft sign-in...";
    };
    const pollM365SignIn = async () => {
      try {
        const status = await api("/api/plugins/microsoft365/signin");
        if (status.status === "complete") {
          stopM365Polling();
          toast("Connected to Microsoft 365!");
          await loadBootstrap();
          renderSetup();
          return;
        }
        if (status.status === "error") {
          stopM365Polling();
          showM365Status(status);
          toast(status.error || "Microsoft sign-in failed.");
          return;
        }
        showM365Status(status);
        m365PollTimer = setTimeout(pollM365SignIn, 2000);
      } catch (error) {
        stopM365Polling();
        toast(error.message || "Could not check Microsoft sign-in status.");
      }
    };
    if (window.location.hash) {
      const target = document.getElementById(window.location.hash.slice(1));
      if (target) {
        target.scrollIntoView({behavior: "smooth", block: "start"});
        target.classList.add("focused");
        setTimeout(() => target.classList.remove("focused"), 1800);
      }
    }
    $("#plugin-toggle-bar")?.addEventListener("change", async (event) => {
      const toggle = event.target.closest("[data-toggle-plugin]");
      if (!toggle) return;
      const plugin = pluginFor(toggle.dataset.togglePlugin);
      if (!plugin) return;
      toggle.disabled = true;
      try {
        await api(`/api/plugins/${encodeURIComponent(plugin.id)}/enabled`, {
          method:"POST", body:JSON.stringify({enabled:toggle.checked})
        });
        await loadBootstrap();
        renderSetup();
        toast(`${plugin.display_name} ${toggle.checked ? "enabled" : "disabled"}`);
      } catch (error) {
        renderSetup();
        toast(error.message);
      }
    });
    $("#setup-grid")?.addEventListener("change", (event) => {
      const box = event.target.closest("[data-picker-value]");
      if (!box) return;
      const fieldBox = box.closest(".field");
      const picker = box.closest(".field-picker");
      const input = fieldBox && $("input[data-env]", fieldBox);
      if (!input || !picker) return;
      const val = box.dataset.pickerValue;
      const valKey = val.toLowerCase();
      const parts = input.value.split(",").map((s) => s.trim()).filter(Boolean);
      const existsIdx = parts.findIndex((p) => p.toLowerCase() === valKey);
      if (box.checked && existsIdx === -1) {
        parts.push(val);
      } else if (!box.checked && existsIdx !== -1) {
        parts.splice(existsIdx, 1);
      }
      input.value = parts.join(", ");
      input.dispatchEvent(new Event("input", {bubbles: true}));
    });
    $("#setup-grid")?.addEventListener("input", (event) => {
      const search = event.target.closest(".picker-search");
      if (search) {
        const q = search.value.trim().toLowerCase();
        const picker = search.closest(".field-picker");
        $$(".picker-option", picker).forEach((row) => {
          row.classList.toggle("hidden", Boolean(q) && !row.dataset.pickerLabel.includes(q));
        });
        return;
      }
      const input = event.target.closest("input[data-env]");
      if (!input) return;
      const form = input.closest("form.credential-form");
      const plugin = form && pluginFor(form.dataset.plugin);
      if (plugin) updateDynamicLinks(plugin, form);
    });
    $("#setup-grid")?.addEventListener("submit", async (event) => {
      const form = event.target.closest("form.credential-form");
      if (!form) return;
      event.preventDefault();
      if (form.id === "brief-settings-form") {
        const button = $("button[type=submit]", form);
        button.disabled = true;
        try {
          const payload = {
            enabled: Boolean($("[name='enabled']", form)?.checked),
            provider: $("[name='provider']", form)?.value || "auto",
            auto_interval: $("[name='auto_interval']", form)?.value || "manual",
            only_if_changed: Boolean($("[name='only_if_changed']", form)?.checked),
            urgent_interrupt: Boolean($("[name='urgent_interrupt']", form)?.checked),
          };
          await api("/api/brief/settings", {method:"POST", body:JSON.stringify(payload)});
          toast("Saved AI Daily Brief settings");
          await loadBootstrap();
          renderSetup();
        } catch (error) { toast(error.message); }
        finally { button.disabled = false; }
        return;
      }
      const values = {};
      $$("input[data-env]", form).forEach((input) => {
        if (input.value.trim()) values[input.dataset.env] = input.value.trim();
      });
      const button = $("button[type=submit]", form);
      button.disabled = true;
      try {
        await api(`/api/plugins/${encodeURIComponent(form.dataset.plugin)}/auth`, {method:"POST",body:JSON.stringify({values})});
        toast("Credentials saved to .env");
        await loadBootstrap();
        renderSetup();
      } catch (error) { toast(error.message); }
    });
    $("#setup-grid")?.addEventListener("change", (event) => {
      if (event.target.matches("#brief-settings-form [name='enabled']")) {
        const on = event.target.checked;
        $$("#brief-settings-form .brief-enabled-only").forEach((el) => el.classList.toggle("hidden", !on));
      }
    });
    $("#setup-grid")?.addEventListener("click", async (event) => {
      const briefTestBtn = event.target.closest("[data-brief-test]");
      if (briefTestBtn) {
        briefTestBtn.disabled = true;
        try {
          const resp = await api("/api/brief/generate", {method:"POST", body:JSON.stringify({force:true})});
          toast(`Generated brief via ${resp.brief?.provider || "AI CLI"}`);
          await loadBootstrap();
          renderSetup();
        } catch (error) { toast(error.message); }
        finally { briefTestBtn.disabled = false; }
        return;
      }
      const button = event.target.closest("[data-sync]");
      const salesforceCLIButton = event.target.closest("[data-salesforce-sfcli]");
      if (salesforceCLIButton) {
        salesforceCLIButton.disabled = true;
        try {
          const card = salesforceCLIButton.closest(".setup-card");
          const targetOrg = card?.querySelector('[data-env="SALESFORCE_SF_ORG"]')?.value?.trim() || "";
          await api("/api/plugins/salesforce/sfcli", {method:"POST", body:JSON.stringify({target_org:targetOrg})});
          await loadBootstrap();
          renderSetup();
          toast("Connected via Salesforce CLI (sf).");
        } catch (error) {
          toast(error.message || "Could not connect via Salesforce CLI.");
        } finally {
          salesforceCLIButton.disabled = false;
        }
        return;
      }
      const adoCLIButton = event.target.closest("[data-ado-azcli]");
      if (adoCLIButton) {
        adoCLIButton.disabled = true;
        try {
          const card = adoCLIButton.closest(".setup-card");
          const orgInput = card?.querySelector('[data-env="ADO_ORG_URL"]');
          let orgURL = orgInput?.value?.trim() || "";
          if (!orgURL) {
            orgURL = window.prompt("Enter your Azure DevOps organization URL (for example, https://dev.azure.com/your-org):")?.trim() || "";
            if (!orgURL) {
              toast("Azure DevOps organization URL is required.");
              return;
            }
            if (orgInput) orgInput.value = orgURL;
          }
          await api("/api/plugins/ado/azcli", {method:"POST", body:JSON.stringify({org_url:orgURL})});
          await loadBootstrap();
          renderSetup();
          toast("Connected via Azure CLI (az).");
        } catch (error) {
          toast(error.message || "Could not connect via Azure CLI.");
        } finally {
          adoCLIButton.disabled = false;
        }
        return;
      }
      const githubCLIButton = event.target.closest("[data-github-ghcli]");
      if (githubCLIButton) {
        githubCLIButton.disabled = true;
        try {
          await api("/api/plugins/github/ghcli", {method:"POST", body:"{}"});
          await loadBootstrap();
          renderSetup();
          toast("Connected via GitHub CLI (gh).");
        } catch (error) {
          toast(error.message || "Could not connect via GitHub CLI.");
        } finally {
          githubCLIButton.disabled = false;
        }
        return;
      }
      const signInButton = event.target.closest("[data-m365-signin]");
      if (signInButton) {
        signInButton.disabled = true;
        stopM365Polling();
        try {
          const status = await api("/api/plugins/microsoft365/signin", {method:"POST", body:"{}"});
          showM365Status(status);
          const authHref = safeHref(status.auth_url || status.verification_uri);
          if (!status.user_code && authHref !== "#") {
            window.open(authHref, "_blank", "noopener");
          }
          m365PollTimer = setTimeout(pollM365SignIn, 1500);
        } catch (error) {
          toast(error.message || "Could not start Microsoft sign-in.");
        } finally {
          signInButton.disabled = false;
        }
        return;
      }
      const azcliButton = event.target.closest("[data-m365-azcli]");
      if (azcliButton) {
        azcliButton.disabled = true;
        try {
          await api("/api/plugins/microsoft365/azcli", {method:"POST", body:"{}"});
          await loadBootstrap();
          renderSetup();
          toast("Connected to Azure CLI session.");
        } catch (error) {
          toast(error.message || "Could not use Azure CLI.");
        } finally {
          azcliButton.disabled = false;
        }
        return;
      }
      const copyButton = event.target.closest("[data-m365-copy]");
      if (copyButton) {
        const code = $("[data-m365-user-code]")?.textContent || "";
        try {
          await navigator.clipboard.writeText(code);
          toast("Microsoft sign-in code copied");
        } catch (_) {
          toast("Could not copy the sign-in code.");
        }
        return;
      }
      const browseButton = event.target.closest("[data-browse-field]");
      if (browseButton) {
        const pluginId = browseButton.dataset.browsePlugin;
        const fieldKey = browseButton.dataset.browseField;
        const fieldBox = browseButton.closest(".field");
        const picker = fieldBox && $(`[data-picker-for="${fieldKey}"]`, fieldBox);
        const input = fieldBox && $(`input[data-env="${fieldKey}"]`, fieldBox);
        if (!picker || !input) return;
        const willOpen = picker.classList.contains("hidden");
        if (!willOpen) {
          picker.classList.add("hidden");
          browseButton.setAttribute("aria-expanded", "false");
          return;
        }
        browseButton.disabled = true;
        browseButton.textContent = "Loading...";
        try {
          const data = await api(`/api/plugins/${encodeURIComponent(pluginId)}/options?field=${encodeURIComponent(fieldKey)}`);
          const options = data.options || [];
          const currentVals = input.value.split(",").map((s) => s.trim()).filter(Boolean);
          const selectedSet = new Set(currentVals.map((s) => s.toLowerCase()));
          if (!options.length) {
            picker.innerHTML = `<p class="picker-empty">No options found for this account.</p>`;
          } else {
            picker.innerHTML = `<div class="picker-head"><input type="search" class="picker-search" placeholder="Filter options..." aria-label="Filter options"><button type="button" class="button secondary picker-done">Done</button></div>
              <div class="picker-list">${options.map((opt) => {
                const checked = selectedSet.has(String(opt.value || "").toLowerCase()) ? " checked" : "";
                const hint = opt.hint ? `<span class="picker-hint">${escapeHTML(opt.hint)}</span>` : "";
                return `<label class="picker-option" data-picker-label="${escapeHTML((opt.label + " " + (opt.hint || "")).toLowerCase())}"><input type="checkbox" data-picker-value="${escapeHTML(opt.value)}"${checked}><span>${escapeHTML(opt.label)}</span>${hint}</label>`;
              }).join("")}</div>`;
          }
          picker.classList.remove("hidden");
          browseButton.setAttribute("aria-expanded", "true");
          $(".picker-search", picker)?.focus();
        } catch (error) {
          toast(error.message || "Could not load options.");
        } finally {
          browseButton.disabled = false;
          browseButton.textContent = "Browse ▾";
        }
        return;
      }
      const pickerDone = event.target.closest(".picker-done");
      if (pickerDone) {
        const fieldBox = pickerDone.closest(".field");
        const picker = pickerDone.closest(".field-picker");
        picker?.classList.add("hidden");
        $("[data-browse-field]", fieldBox)?.setAttribute("aria-expanded", "false");
        return;
      }
      const cancelButton = event.target.closest("[data-m365-cancel]");
      if (cancelButton) {
        stopM365Polling();
        try {
          await api("/api/plugins/microsoft365/signin", {method:"DELETE"});
          $("#m365-device-flow")?.classList.add("hidden");
        } catch (error) { toast(error.message); }
        return;
      }
      if (!button) return;
      const form = button.closest("form");
      button.disabled = true;
      try {
        await api(`/api/plugins/${encodeURIComponent(form.dataset.plugin)}/sync`, {method:"POST",body:JSON.stringify({mode:button.dataset.sync})});
        toast(`${button.dataset.sync === "full" ? "Full" : "Fast"} sync complete`);
        await loadBootstrap();
        renderSetup();
      } catch (error) { toast(error.message); }
      finally { button.disabled = false; }
    });
  }

  document.addEventListener("DOMContentLoaded", () => {
    initTheme();
    initUpdates();
    if ($("#setup-grid")) initSetup().catch((error) => toast(error.message));
    else initDashboard().catch((error) => toast(error.message));
  });
})();
