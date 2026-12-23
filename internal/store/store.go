package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/joshknutson/TriageDeck/internal/plugins"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Store provides SQLite-backed persistence for queue items and sync metadata.
type Store struct {
	db *sql.DB
}

// ItemFilter selects and sorts persisted queue items.
type ItemFilter struct {
	PluginID string
	States   []plugins.TriageState
	Priority plugins.Priority
	Query    string
	SortBy   string
}

// SyncState records the most recent sync outcomes for a plugin.
type SyncState struct {
	PluginID     string
	LastFastSync *time.Time
	LastFullSync *time.Time
	LastError    string
	LastMessage  string
	ItemCount    int
	UpdatedAt    time.Time
}

// PersonalTodo is a user-created task stored locally by TriageDeck.
type PersonalTodo struct {
	ID        string           `json:"id"`
	Title     string           `json:"title"`
	Completed bool             `json:"completed"`
	Priority  plugins.Priority `json:"priority"`
	CreatedAt time.Time        `json:"created_at"`
	UpdatedAt time.Time        `json:"updated_at"`
}

// Open opens the SQLite database and applies embedded migrations.
func Open(dbPath string) (*Store, error) {
	if strings.TrimSpace(dbPath) == "" {
		return nil, errors.New("database path cannot be empty")
	}
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		if err := ensureDBDirectory(dbPath); err != nil {
			return nil, err
		}
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open SQLite database: %w", err)
	}
	// Keeping a single connection makes :memory: databases consistent and ensures
	// connection-scoped pragmas apply to every operation through this Store.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if _, err := db.Exec(`PRAGMA busy_timeout = 5000`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("set SQLite busy timeout: %w", err)
	}
	if _, err := db.Exec(`PRAGMA journal_mode = WAL`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("enable SQLite WAL mode: %w", err)
	}

	s := &Store{db: db}
	if err := s.migrate(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func ensureDBDirectory(path string) error {
	dir := filepath.Dir(path)
	if dir == "." || dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create database directory: %w", err)
	}
	return nil
}

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY,
		applied_at DATETIME NOT NULL
	)`); err != nil {
		return fmt.Errorf("create schema_migrations table: %w", err)
	}

	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return fmt.Errorf("list migrations: %w", err)
	}
	sort.Strings(files)
	for _, name := range files {
		var version int
		if _, err := fmt.Sscanf(filepath.Base(name), "%d_", &version); err != nil {
			return fmt.Errorf("read migration version from %q: %w", name, err)
		}
		var applied int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, version).Scan(&applied); err != nil {
			return fmt.Errorf("check migration %d: %w", version, err)
		}
		if applied > 0 {
			continue
		}
		script, err := migrations.ReadFile(name)
		if err != nil {
			return fmt.Errorf("read migration %q: %w", name, err)
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %d: %w", version, err)
		}
		now := time.Now().UTC()
		if _, err = tx.ExecContext(ctx, string(script)); err == nil {
			_, err = tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`, version, formatTime(now))
		}
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration %d: %w", version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %d: %w", version, err)
		}
	}
	return nil
}

// Close closes the underlying SQLite database.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// UpsertItems stores a batch and optionally removes items omitted from a full snapshot.
func (s *Store) UpsertItems(ctx context.Context, pluginID string, items []plugins.Item, pruneMissing bool) (int, error) {
	now := time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin item upsert: %w", err)
	}
	defer tx.Rollback()

	ids := make([]string, 0, len(items))
	for _, item := range items {
		if item.PluginID == "" {
			item.PluginID = pluginID
		}
		if item.PluginID == "" {
			return 0, errors.New("item plugin ID cannot be empty")
		}
		if item.ExternalID == "" {
			return 0, fmt.Errorf("item for plugin %q has an empty external ID", item.PluginID)
		}
		if item.ID == "" {
			item.ID = plugins.MakeItemID(item.PluginID, item.ExternalID)
		}
		if item.Title == "" {
			return 0, fmt.Errorf("item %q has an empty title", item.ID)
		}
		if item.Priority == "" {
			item.Priority = plugins.PriorityMedium
		} else {
			item.Priority = plugins.NormalizePriority(string(item.Priority))
		}
		if item.Status == "" {
			item.Status = "open"
		}
		if item.TriageState == "" {
			item.TriageState = plugins.StateActive
		}
		if item.SourceUpdatedAt.IsZero() {
			item.SourceUpdatedAt = now
		}
		if item.FirstSeenAt.IsZero() {
			item.FirstSeenAt = item.SourceUpdatedAt
		}
		if item.LastSyncedAt.IsZero() {
			item.LastSyncedAt = now
		}
		labels, err := json.Marshal(item.Labels)
		if err != nil {
			return 0, fmt.Errorf("encode labels for item %q: %w", item.ID, err)
		}
		if item.Labels == nil {
			labels = []byte("[]")
		}
		metadata, err := json.Marshal(item.Metadata)
		if err != nil {
			return 0, fmt.Errorf("encode metadata for item %q: %w", item.ID, err)
		}
		if item.Metadata == nil {
			metadata = []byte("{}")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO items (
			id, plugin_id, external_id, title, summary, url, author, kind, priority,
			priority_weight, status, labels_json, triage_state, snoozed_until, due_at,
			source_updated_at, first_seen_at, last_synced_at, dispatch_summary, metadata_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			plugin_id = excluded.plugin_id,
			external_id = excluded.external_id,
			title = excluded.title,
			summary = excluded.summary,
			url = excluded.url,
			author = excluded.author,
			kind = excluded.kind,
			priority = excluded.priority,
			priority_weight = excluded.priority_weight,
			status = excluded.status,
			labels_json = excluded.labels_json,
			due_at = excluded.due_at,
			source_updated_at = excluded.source_updated_at,
			last_synced_at = excluded.last_synced_at,
			metadata_json = excluded.metadata_json`,
			item.ID, item.PluginID, item.ExternalID, item.Title, item.Summary, item.URL,
			item.Author, item.Kind, string(item.Priority), item.Priority.Weight(), item.Status,
			string(labels), string(item.TriageState), nullableTime(item.SnoozedUntil),
			nullableTime(item.DueAt), formatTime(item.SourceUpdatedAt),
			formatTime(item.FirstSeenAt), formatTime(item.LastSyncedAt), item.DispatchSummary,
			string(metadata)); err != nil {
			return 0, fmt.Errorf("upsert item %q: %w", item.ID, err)
		}
		ids = append(ids, item.ID)
	}

	if pruneMissing {
		if len(ids) == 0 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM items WHERE plugin_id = ?`, pluginID); err != nil {
				return 0, fmt.Errorf("prune items for plugin %q: %w", pluginID, err)
			}
		} else {
			placeholders := strings.TrimRight(strings.Repeat("?,", len(ids)), ",")
			args := make([]any, 0, len(ids)+1)
			args = append(args, pluginID)
			for _, id := range ids {
				args = append(args, id)
			}
			query := `DELETE FROM items WHERE plugin_id = ? AND id NOT IN (` + placeholders + `)`
			if _, err := tx.ExecContext(ctx, query, args...); err != nil {
				return 0, fmt.Errorf("prune items for plugin %q: %w", pluginID, err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit item upsert: %w", err)
	}
	return len(items), nil
}

// ListItems wakes expired snoozes and returns matching items in the requested order.
func (s *Store) ListItems(ctx context.Context, filter ItemFilter) ([]plugins.Item, error) {
	now := time.Now().UTC()
	if _, err := s.db.ExecContext(ctx, `UPDATE items SET triage_state = ?, snoozed_until = NULL
		WHERE triage_state = ? AND snoozed_until IS NOT NULL AND snoozed_until <= ?`,
		string(plugins.StateActive), string(plugins.StateSnoozed), formatTime(now)); err != nil {
		return nil, fmt.Errorf("wake expired snoozed items: %w", err)
	}

	var conditions []string
	var args []any
	if filter.PluginID != "" {
		conditions = append(conditions, "plugin_id = ?")
		args = append(args, filter.PluginID)
	}
	if len(filter.States) > 0 {
		marks := strings.TrimRight(strings.Repeat("?,", len(filter.States)), ",")
		conditions = append(conditions, "triage_state IN ("+marks+")")
		for _, state := range filter.States {
			args = append(args, string(state))
		}
	}
	if filter.Priority != "" {
		conditions = append(conditions, "priority = ?")
		args = append(args, string(filter.Priority))
	}
	if query := strings.TrimSpace(filter.Query); query != "" {
		conditions = append(conditions, "(title LIKE ? OR summary LIKE ? OR author LIKE ? OR external_id LIKE ?)")
		pattern := "%" + query + "%"
		args = append(args, pattern, pattern, pattern, pattern)
	}
	query := `SELECT id, plugin_id, external_id, title, summary, url, author, kind, priority,
		status, labels_json, triage_state, snoozed_until, due_at, source_updated_at,
		first_seen_at, last_synced_at, dispatch_summary, metadata_json FROM items`
	if len(conditions) > 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}
	switch filter.SortBy {
	case "", "priority":
		query += " ORDER BY priority_weight DESC, source_updated_at DESC"
	case "updated":
		query += " ORDER BY source_updated_at DESC"
	case "due":
		query += " ORDER BY due_at IS NULL ASC, due_at ASC, priority_weight DESC"
	default:
		return nil, fmt.Errorf("unsupported item sort %q", filter.SortBy)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list items: %w", err)
	}
	defer rows.Close()
	var items []plugins.Item
	for rows.Next() {
		item, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read items: %w", err)
	}
	if items == nil {
		items = []plugins.Item{}
	}
	return items, nil
}

// GetItem retrieves one item by its stable ID.
func (s *Store) GetItem(ctx context.Context, id string) (plugins.Item, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, plugin_id, external_id, title, summary, url, author, kind, priority,
		status, labels_json, triage_state, snoozed_until, due_at, source_updated_at,
		first_seen_at, last_synced_at, dispatch_summary, metadata_json FROM items WHERE id = ?`, id)
	item, err := scanItem(row)
	if err != nil {
		return plugins.Item{}, fmt.Errorf("get item %q: %w", id, err)
	}
	return item, nil
}

// UpdateTriageState updates user-owned triage fields for an item.
func (s *Store) UpdateTriageState(ctx context.Context, id string, state plugins.TriageState, snoozedUntil *time.Time) error {
	if !plugins.ValidTriageState(state) {
		return fmt.Errorf("invalid triage state %q", state)
	}
	var until any
	if state == plugins.StateSnoozed && snoozedUntil != nil {
		until = formatTime(*snoozedUntil)
	}
	result, err := s.db.ExecContext(ctx, `UPDATE items SET triage_state = ?, snoozed_until = ? WHERE id = ?`,
		string(state), until, id)
	if err != nil {
		return fmt.Errorf("update triage state for %q: %w", id, err)
	}
	return requireOneRow(result, "update triage state", id)
}

// RecordDispatch persists a dispatch event and marks its item as dispatched.
func (s *Store) RecordDispatch(ctx context.Context, itemID, pluginID, dispatchID, action, status, summary string, dispatchedAt time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin dispatch record: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO dispatch_events(id, item_id, plugin_id, action, status, summary, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, dispatchID, itemID, pluginID, action, status, summary, formatTime(dispatchedAt)); err != nil {
		return fmt.Errorf("insert dispatch event %q: %w", dispatchID, err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE items SET triage_state = ?, dispatch_summary = ? WHERE id = ?`,
		string(plugins.StateDispatched), summary, itemID)
	if err != nil {
		return fmt.Errorf("mark item %q dispatched: %w", itemID, err)
	}
	if err := requireOneRow(result, "mark item dispatched", itemID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit dispatch record: %w", err)
	}
	return nil
}

// RecordSyncResult updates the matching cadence watermark and latest status.
func (s *Store) RecordSyncResult(ctx context.Context, pluginID string, mode plugins.SyncMode, itemCount int, msg string, syncErr error) error {
	now := time.Now().UTC()
	lastError := ""
	if syncErr != nil {
		lastError = syncErr.Error()
	}
	var column string
	switch mode {
	case plugins.SyncModeFast:
		column = "last_fast_sync"
	case plugins.SyncModeFull:
		column = "last_full_sync"
	default:
		return fmt.Errorf("unsupported sync mode %q", mode)
	}
	query := `INSERT INTO plugin_sync_state(plugin_id, ` + column + `, last_error, last_message, item_count, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(plugin_id) DO UPDATE SET ` + column + ` = excluded.` + column + `,
		last_error = excluded.last_error, last_message = excluded.last_message,
		item_count = excluded.item_count, updated_at = excluded.updated_at`
	if _, err := s.db.ExecContext(ctx, query, pluginID, formatTime(now), lastError, msg, itemCount, formatTime(now)); err != nil {
		return fmt.Errorf("record %s sync result for plugin %q: %w", mode, pluginID, err)
	}
	return nil
}

// GetSyncStates returns the latest stored sync status for each plugin.
func (s *Store) GetSyncStates(ctx context.Context) (map[string]SyncState, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT plugin_id, last_fast_sync, last_full_sync, last_error, last_message, item_count, updated_at
		FROM plugin_sync_state ORDER BY plugin_id`)
	if err != nil {
		return nil, fmt.Errorf("get sync states: %w", err)
	}
	defer rows.Close()
	states := make(map[string]SyncState)
	for rows.Next() {
		var state SyncState
		var fast, full sql.NullString
		var updated string
		if err := rows.Scan(&state.PluginID, &fast, &full, &state.LastError, &state.LastMessage, &state.ItemCount, &updated); err != nil {
			return nil, fmt.Errorf("scan sync state: %w", err)
		}
		state.LastFastSync, err = parseNullableTime(fast)
		if err != nil {
			return nil, fmt.Errorf("parse fast sync timestamp for %q: %w", state.PluginID, err)
		}
		state.LastFullSync, err = parseNullableTime(full)
		if err != nil {
			return nil, fmt.Errorf("parse full sync timestamp for %q: %w", state.PluginID, err)
		}
		state.UpdatedAt, err = parseTime(updated)
		if err != nil {
			return nil, fmt.Errorf("parse updated timestamp for %q: %w", state.PluginID, err)
		}
		states[state.PluginID] = state
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read sync states: %w", err)
	}
	return states, nil
}

// CountItems returns the total number of persisted items.
func (s *Store) CountItems(ctx context.Context) (int, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM items`).Scan(&count); err != nil {
		return 0, fmt.Errorf("count items: %w", err)
	}
	return count, nil
}

// ListTodos returns personal todos with incomplete tasks first, newest first.
func (s *Store) ListTodos(ctx context.Context) ([]PersonalTodo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, title, completed, priority, created_at, updated_at
		FROM personal_todos ORDER BY completed ASC, created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list personal todos: %w", err)
	}
	defer rows.Close()

	todos := make([]PersonalTodo, 0)
	for rows.Next() {
		todo, err := scanTodo(rows)
		if err != nil {
			return nil, fmt.Errorf("scan personal todo: %w", err)
		}
		todos = append(todos, todo)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read personal todos: %w", err)
	}
	return todos, nil
}

// CreateTodo creates a personal todo with a normalized priority.
func (s *Store) CreateTodo(ctx context.Context, title string, priority plugins.Priority) (PersonalTodo, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return PersonalTodo{}, errors.New("todo title cannot be empty")
	}
	if priority == "" {
		priority = plugins.PriorityMedium
	} else {
		priority = plugins.NormalizePriority(string(priority))
	}

	now := time.Now().UTC()
	var idBytes [16]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		return PersonalTodo{}, fmt.Errorf("generate personal todo ID: %w", err)
	}
	todo := PersonalTodo{
		ID:        "todo-" + hex.EncodeToString(idBytes[:]),
		Title:     title,
		Priority:  priority,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO personal_todos
		(id, title, completed, priority, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		todo.ID, todo.Title, 0, string(todo.Priority), formatTime(now), formatTime(now)); err != nil {
		return PersonalTodo{}, fmt.Errorf("create personal todo: %w", err)
	}
	return todo, nil
}

// ToggleTodo sets a personal todo's completion state.
func (s *Store) ToggleTodo(ctx context.Context, id string, completed bool) (PersonalTodo, error) {
	completedValue := 0
	if completed {
		completedValue = 1
	}
	result, err := s.db.ExecContext(ctx, `UPDATE personal_todos SET completed = ?, updated_at = ? WHERE id = ?`,
		completedValue, formatTime(time.Now().UTC()), id)
	if err != nil {
		return PersonalTodo{}, fmt.Errorf("toggle personal todo %q: %w", id, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return PersonalTodo{}, fmt.Errorf("check updated personal todo %q: %w", id, err)
	}
	if affected == 0 {
		return PersonalTodo{}, fmt.Errorf("personal todo %q not found", id)
	}

	todo, err := scanTodo(s.db.QueryRowContext(ctx, `SELECT id, title, completed, priority, created_at, updated_at
		FROM personal_todos WHERE id = ?`, id))
	if err != nil {
		return PersonalTodo{}, fmt.Errorf("get updated personal todo %q: %w", id, err)
	}
	return todo, nil
}

// DeleteTodo removes a personal todo by ID.
func (s *Store) DeleteTodo(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM personal_todos WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete personal todo %q: %w", id, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check deleted personal todo %q: %w", id, err)
	}
	if affected == 0 {
		return fmt.Errorf("personal todo %q not found", id)
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanTodo(row rowScanner) (PersonalTodo, error) {
	var todo PersonalTodo
	var completed int
	var created, updated string
	if err := row.Scan(&todo.ID, &todo.Title, &completed, &todo.Priority, &created, &updated); err != nil {
		return PersonalTodo{}, err
	}
	todo.Completed = completed != 0
	var err error
	if todo.CreatedAt, err = parseTime(created); err != nil {
		return PersonalTodo{}, fmt.Errorf("parse created timestamp for todo %q: %w", todo.ID, err)
	}
	if todo.UpdatedAt, err = parseTime(updated); err != nil {
		return PersonalTodo{}, fmt.Errorf("parse updated timestamp for todo %q: %w", todo.ID, err)
	}
	return todo, nil
}

func scanItem(row rowScanner) (plugins.Item, error) {
	var item plugins.Item
	var labels, metadata string
	var snoozed, due sql.NullString
	var source, first, synced string
	if err := row.Scan(&item.ID, &item.PluginID, &item.ExternalID, &item.Title, &item.Summary,
		&item.URL, &item.Author, &item.Kind, &item.Priority, &item.Status, &labels,
		&item.TriageState, &snoozed, &due, &source, &first, &synced,
		&item.DispatchSummary, &metadata); err != nil {
		return plugins.Item{}, err
	}
	if err := json.Unmarshal([]byte(labels), &item.Labels); err != nil {
		return plugins.Item{}, fmt.Errorf("decode item %q labels: %w", item.ID, err)
	}
	if err := json.Unmarshal([]byte(metadata), &item.Metadata); err != nil {
		return plugins.Item{}, fmt.Errorf("decode item %q metadata: %w", item.ID, err)
	}
	var err error
	item.SnoozedUntil, err = parseNullableTime(snoozed)
	if err != nil {
		return plugins.Item{}, fmt.Errorf("parse snooze timestamp for %q: %w", item.ID, err)
	}
	item.DueAt, err = parseNullableTime(due)
	if err != nil {
		return plugins.Item{}, fmt.Errorf("parse due timestamp for %q: %w", item.ID, err)
	}
	if item.SourceUpdatedAt, err = parseTime(source); err != nil {
		return plugins.Item{}, fmt.Errorf("parse source update timestamp for %q: %w", item.ID, err)
	}
	if item.FirstSeenAt, err = parseTime(first); err != nil {
		return plugins.Item{}, fmt.Errorf("parse first seen timestamp for %q: %w", item.ID, err)
	}
	if item.LastSyncedAt, err = parseTime(synced); err != nil {
		return plugins.Item{}, fmt.Errorf("parse last synced timestamp for %q: %w", item.ID, err)
	}
	return item, nil
}

func formatTime(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000000000Z")
}

func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return formatTime(*value)
}

// PurgeDemoItems removes any previously seeded demo items (tagged with
// metadata.demo == "true" or matching known demo IDs) when starting in real mode.
func (s *Store) PurgeDemoItems(ctx context.Context, knownIDs []string) (int64, error) {
	if s == nil || s.db == nil {
		return 0, errors.New("store is not initialized")
	}
	clauses := []string{`metadata_json LIKE '%"demo":"true"%'`}
	args := make([]any, 0, len(knownIDs))
	if len(knownIDs) > 0 {
		placeholders := make([]string, len(knownIDs))
		for i, id := range knownIDs {
			placeholders[i] = "?"
			args = append(args, id)
		}
		clauses = append(clauses, "id IN ("+strings.Join(placeholders, ",")+")")
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM items WHERE `+strings.Join(clauses, " OR "), args...)
	if err != nil {
		return 0, fmt.Errorf("purge demo items: %w", err)
	}
	deleted, _ := res.RowsAffected()
	_, _ = s.db.ExecContext(ctx, `DELETE FROM plugin_sync_state WHERE plugin_id = 'demo'`)
	return deleted, nil
}

func parseNullableTime(value sql.NullString) (*time.Time, error) {
	if !value.Valid {
		return nil, nil
	}
	parsed, err := parseTime(value.String)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

func parseTime(value string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unsupported datetime %q", value)
}

func requireOneRow(result sql.Result, operation, id string) error {
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s rows affected for %q: %w", operation, id, err)
	}
	if count != 1 {
		return fmt.Errorf("%s: item %q not found", operation, id)
	}
	return nil
}
