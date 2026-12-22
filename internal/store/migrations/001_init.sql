CREATE TABLE IF NOT EXISTS items (
    id TEXT PRIMARY KEY,
    plugin_id TEXT NOT NULL,
    external_id TEXT NOT NULL,
    title TEXT NOT NULL,
    summary TEXT NOT NULL DEFAULT '',
    url TEXT NOT NULL DEFAULT '',
    author TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL DEFAULT '',
    priority TEXT NOT NULL DEFAULT 'medium',
    priority_weight INTEGER NOT NULL DEFAULT 300,
    status TEXT NOT NULL DEFAULT 'open',
    labels_json TEXT NOT NULL DEFAULT '[]',
    triage_state TEXT NOT NULL DEFAULT 'active',
    snoozed_until DATETIME,
    due_at DATETIME,
    source_updated_at DATETIME NOT NULL,
    first_seen_at DATETIME NOT NULL,
    last_synced_at DATETIME NOT NULL,
    dispatch_summary TEXT NOT NULL DEFAULT '',
    metadata_json TEXT NOT NULL DEFAULT '{}'
);

CREATE INDEX IF NOT EXISTS idx_items_plugin_id ON items(plugin_id);
CREATE INDEX IF NOT EXISTS idx_items_triage_state ON items(triage_state);
CREATE INDEX IF NOT EXISTS idx_items_priority_weight ON items(priority_weight);
CREATE INDEX IF NOT EXISTS idx_items_source_updated_at ON items(source_updated_at);

CREATE TABLE IF NOT EXISTS plugin_sync_state (
    plugin_id TEXT PRIMARY KEY,
    last_fast_sync DATETIME,
    last_full_sync DATETIME,
    last_error TEXT NOT NULL DEFAULT '',
    last_message TEXT NOT NULL DEFAULT '',
    item_count INTEGER NOT NULL DEFAULT 0,
    updated_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS dispatch_events (
    id TEXT PRIMARY KEY,
    item_id TEXT NOT NULL,
    plugin_id TEXT NOT NULL,
    action TEXT NOT NULL,
    status TEXT NOT NULL,
    summary TEXT NOT NULL,
    created_at DATETIME NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_dispatch_events_item_id ON dispatch_events(item_id);
CREATE INDEX IF NOT EXISTS idx_dispatch_events_plugin_id ON dispatch_events(plugin_id);
