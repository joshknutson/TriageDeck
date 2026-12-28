CREATE TABLE IF NOT EXISTS ai_briefs (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    provider TEXT NOT NULL DEFAULT '',
    summary TEXT NOT NULL DEFAULT '',
    urgent_json TEXT NOT NULL DEFAULT '[]',
    easy_wins_json TEXT NOT NULL DEFAULT '[]',
    slipping_json TEXT NOT NULL DEFAULT '[]',
    items_hash TEXT NOT NULL DEFAULT '',
    urgent_ids_json TEXT NOT NULL DEFAULT '[]',
    urgent_alert INTEGER NOT NULL DEFAULT 0,
    urgent_alert_count INTEGER NOT NULL DEFAULT 0,
    item_count INTEGER NOT NULL DEFAULT 0,
    generated_at DATETIME NOT NULL
);
