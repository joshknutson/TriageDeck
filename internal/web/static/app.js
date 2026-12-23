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
    const updateBadge = $("#update-badge");
    if (updateBadge && bootstrap.update?.update_available && bootstrap.update?.release_url) {
      updateBadge.textContent = `Update ${bootstrap.update.latest_version} →`;
      updateBadge.href = bootstrap.update.release_url;
      updateBadge.classList.remove("hidden");
    } else {
      updateBadge?.classList.add("hidden");
    }
  }
  function pluginFor(id) { return (bootstrap?.plugins || []).find((p) => p.id === id); }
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
      <a href="${escapeHTML(item.url || "#")}" target="_blank" rel="noopener">Open</a>
      ${restore
        ? `<button type="button" data-action="restore" data-id="${escapeHTML(item.id)}">Restore</button>`
        : `<select class="snooze-select" data-id="${escapeHTML(item.id)}" aria-label="Snooze">
            <option value="">Snooze</option><option value="30">30m</option><option value="120">2h</option><option value="tomorrow">Tomorrow 9am</option>
          </select>
          <button type="button" data-action="dismiss" data-id="${escapeHTML(item.id)}">Dismiss</button>`}
      <button class="dispatch" type="button" data-action="dispatch" data-id="${escapeHTML(item.id)}" title="Phase 2 AI agent hook">Dispatch</button>
    </div>`;
  }
  function cardHTML(item) {
    const plugin = pluginFor(item.plugin_id);
    const due = dueLabel(item.due_at);
    const labels = (item.labels || []).map((label) => `<span class="tag">${escapeHTML(label)}</span>`).join("");
    const rawSummary = String(item.summary || "").trim();
    const plainSummary = stripMarkdown(rawSummary);
    const nonEmptyLines = rawSummary ? rawSummary.split(/\r?\n/).filter((l) => l.trim()).length : 0;
    const expandable = plainSummary.length > 165 || nonEmptyLines > 3 || /\|\s*---/.test(rawSummary) || /<details\b/i.test(rawSummary);
    const summaryHTML = plainSummary
      ? `<p class="summary summary-preview">${escapeHTML(plainSummary)}</p>${expandable
          ? `<div class="summary-full md-body hidden">${renderMarkdown(rawSummary)}</div><button type="button" class="summary-toggle" data-toggle-summary aria-expanded="false">Show more</button>`
          : ""}`
      : "";
    return `<article class="card" data-id="${escapeHTML(item.id)}">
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
        <div class="card-footer"><span>${escapeHTML(item.author || "Unknown")}</span><span>${due ? `<span class="due">${escapeHTML(due)}</span> · ` : ""}${escapeHTML(formatRelative(item.source_updated_at))}</span></div>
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
      const errorBanner = syncError && !needsSetup
        ? `<div class="column-error-banner"><span>${escapeHTML(syncError)}</span><a href="${setupHref}">Fix in Setup →</a></div>`
        : "";
      const bodyHTML = items.length
        ? errorBanner + items.map(cardHTML).join("")
        : needsSetup
          ? `<div class="column-setup-notice">
              <strong>${escapeHTML(displayName)} isn&rsquo;t connected yet</strong>
              <p>${escapeHTML(plugin?.auth_spec?.summary || "Add your credentials to start syncing items into this column.")}</p>
              <a class="button" href="${setupHref}">Configure ${escapeHTML(displayName)} →</a>
            </div>`
          : errorBanner + `<div class="empty">No items in this view</div>`;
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
      return `<div class="inbox-row" data-id="${escapeHTML(item.id)}">
        <span class="service-pill" style="border-left:3px solid ${escapeHTML(plugin?.accent_color || "#64748b")}">${serviceIconHTML(plugin, item.plugin_id, true)}<span>${escapeHTML(plugin?.display_name || item.plugin_id)}</span></span>
        <span class="priority ${escapeHTML(item.priority)}">${item.priority === "critical" ? "P1" : escapeHTML(item.priority)}</span>
        <div><a class="inbox-item-title" href="${escapeHTML(item.url || "#")}" target="_blank" rel="noopener">${escapeHTML(item.title)}</a><div class="inbox-summary">${escapeHTML(stripMarkdown(item.summary || ""))}</div></div>
        <span class="${due ? "due" : ""}">${escapeHTML(due || "—")}</span>
        <span>${escapeHTML(formatRelative(item.source_updated_at))}</span>
        ${actionsHTML(item, true)}
      </div>`;
    }).join("") : `<div class="empty">No items match these filters</div>`;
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
      renderDeck();
      renderInbox();
    } catch (error) { toast(error.message); }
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
      await api(`/api/plugins/${encodeURIComponent(id)}/sync`, {method:"POST",body:JSON.stringify({mode:"fast"})});
      toast("Fast sync complete");
      await loadBootstrap();
      await loadItems();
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
      if (!action) return;
      const id = action.dataset.id;
      if (action.dataset.action === "dismiss") triage(id, "dismissed");
      if (action.dataset.action === "restore") triage(id, "active");
      if (action.dataset.action === "dispatch") dispatch(id);
    });
  }
  async function initDashboard() {
    await loadBootstrap();
    const stored = localStorage.getItem("triagedeck-view");
    setView(stored || bootstrap.default_view || "deck");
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
    await loadItems();
  }
  function renderSetup() {
    const grid = $("#setup-grid");
    if (!grid) return;
    const plugins = bootstrap?.plugins || [];
    const enabledCount = plugins.filter((plugin) => plugin.enabled).length;
    const toggleBar = $("#plugin-toggle-bar");
    if (toggleBar) {
      toggleBar.innerHTML = `<div class="plugin-toggle-heading"><div><h2>Installed Plugins</h2><p>${enabledCount} of ${plugins.length} plugins enabled</p></div></div>
        <div class="plugin-toggle-list">${plugins.map((plugin) => `<article class="plugin-toggle-tile ${plugin.enabled ? "enabled" : ""}" style="--accent:${escapeHTML(plugin.accent_color || "#64748b")}">
          <span class="service-icon">${serviceIconHTML(plugin)}</span>
          <div class="plugin-toggle-info">
            <strong title="${escapeHTML(plugin.display_name)}">${escapeHTML(plugin.display_name)}</strong>
            <span class="plugin-toggle-status ${plugin.configured ? "configured" : ""}">${plugin.configured ? "Configured" : "Needs Setup"}</span>
          </div>
          <label class="plugin-switch">
            <input type="checkbox" role="switch" data-toggle-plugin="${escapeHTML(plugin.id)}" ${plugin.enabled ? "checked" : ""} aria-label="${plugin.enabled ? "Disable" : "Enable"} ${escapeHTML(plugin.display_name)}">
            <span class="plugin-switch-track" aria-hidden="true"></span>
          </label>
        </article>`).join("")}</div>`;
    }
    const enabledPlugins = plugins.filter((plugin) => plugin.enabled);
    if (enabledPlugins.length === 0) {
      grid.innerHTML = `<div class="setup-empty"><strong>No plugins enabled</strong><span>Enable a plugin above to configure its credentials and sync schedule.</span></div>`;
      return;
    }
    grid.innerHTML = enabledPlugins.map((plugin) => {
      const auth = plugin.auth_spec || {};
      const fields = [];
      if (auth.env_key) fields.push({env_key:auth.env_key,label:`${auth.provider_name || plugin.display_name} token`,placeholder:auth.token_placeholder,secret:true,required:true,help_text:""});
      for (const field of auth.additional_fields || []) fields.push(field);
      const fieldHTML = fields.map((field) => {
        const set = plugin.field_set?.[field.env_key] || plugin.env_status?.[field.env_key];
        const savedVal = !field.secret ? (plugin.field_values?.[field.env_key] || "") : "";
        const placeholder = field.secret && set ? "Stored — leave blank to keep" : (field.placeholder || "");
        return `<div class="field">
          <label for="${escapeHTML(plugin.id)}-${escapeHTML(field.env_key)}">${escapeHTML(field.label || field.env_key)}${set ? `<span class="already-set">Already set</span>` : ""}${field.required ? " *" : ""}</label>
          <input id="${escapeHTML(plugin.id)}-${escapeHTML(field.env_key)}" data-env="${escapeHTML(field.env_key)}" type="${field.secret ? "password" : "text"}" value="${escapeHTML(savedVal)}" placeholder="${escapeHTML(placeholder)}" autocomplete="off">
        </div>`;
      }).join("");
      const sync = plugin.sync_state || {};
      const schedule = plugin.schedule_info || {};
      let tokenURL = auth.token_url || "";
      let tokenURLLabel = auth.token_url_label || "Open provider setup";
      if (plugin.id === "forgejo" && plugin.field_values?.FORGEJO_BASE_URL) {
        tokenURL = plugin.field_values.FORGEJO_BASE_URL.replace(/\/+$/, "") + "/user/settings/applications";
        tokenURLLabel = "Open your Forgejo Token Settings";
      }
      return `<article id="plugin-${escapeHTML(plugin.id)}" class="setup-card" style="--accent:${escapeHTML(plugin.accent_color || "#64748b")}">
        <header class="setup-card-head">
          <span class="service-icon">${serviceIconHTML(plugin)}</span>
          <div class="title"><h2>${escapeHTML(plugin.display_name)}</h2><p>${escapeHTML(plugin.description || "")}</p></div>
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
          <details class="auth-guide" open>
            <summary>Guided authentication</summary>
            ${auth.summary ? `<p class="sync-message">${escapeHTML(auth.summary)}</p>` : ""}
            ${tokenURL ? `<a class="deep-link" href="${escapeHTML(tokenURL)}" target="_blank" rel="noopener">${escapeHTML(tokenURLLabel)} →</a>` : ""}
            ${(auth.extra_links || []).map((link) => `<a class="deep-link" href="${escapeHTML(link.url)}" target="_blank" rel="noopener">${escapeHTML(link.label || "Open provider setup")} →</a>`).join("")}
            ${(auth.scopes || []).length ? `<div class="scopes">${auth.scopes.map((scope) => `<span class="tag">${escapeHTML(scope)}</span>`).join("")}</div>` : ""}
            ${(auth.steps || []).length ? `<ol class="step-list">${auth.steps.map((step) => `<li>${escapeHTML(step)}</li>`).join("")}</ol>` : ""}
          </details>
          <form class="credential-form" data-plugin="${escapeHTML(plugin.id)}">${fieldHTML}<div class="setup-buttons"><button class="button" type="submit">Save to .env</button><button class="button secondary" type="button" data-sync="fast">Fast Sync</button><button class="button secondary" type="button" data-sync="full">Full Sync</button></div></form>
        </div>
      </article>`;
    }).join("");
  }
  async function initSetup() {
    await loadBootstrap();
    renderSetup();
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
    $("#setup-grid")?.addEventListener("submit", async (event) => {
      const form = event.target.closest("form.credential-form");
      if (!form) return;
      event.preventDefault();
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
    $("#setup-grid")?.addEventListener("click", async (event) => {
      const button = event.target.closest("[data-sync]");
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
    if ($("#setup-grid")) initSetup().catch((error) => toast(error.message));
    else initDashboard().catch((error) => toast(error.message));
  });
})();
