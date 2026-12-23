package loghub

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

const (
	maxGlobalEntries = 500
	subscriptionSize = 64
)

// Entry is a structured log record retained by a Hub.
type Entry struct {
	ID        uint64         `json:"id"`
	Timestamp time.Time      `json:"timestamp"`
	Level     string         `json:"level"`
	PluginID  string         `json:"plugin_id,omitempty"`
	Message   string         `json:"message"`
	Attrs     map[string]any `json:"attrs,omitempty"`
}

type subscriber struct {
	pluginID string
	channel  chan Entry
}

// Hub retains a bounded history and fans new entries out to subscribers.
type Hub struct {
	mu             sync.Mutex
	maxPerPlugin   int
	nextID         uint64
	nextSubscriber uint64
	byPlugin       map[string][]Entry
	global         []Entry
	subscribers    map[uint64]subscriber
}

// New constructs a log hub with the given per-plugin history limit.
func New(maxPerPlugin int) *Hub {
	if maxPerPlugin < 1 {
		maxPerPlugin = 250
	}
	return &Hub{
		maxPerPlugin: maxPerPlugin,
		byPlugin:     make(map[string][]Entry),
		subscribers:  make(map[uint64]subscriber),
	}
}

// Record adds an entry to the per-plugin and global histories and notifies
// matching subscribers. Slow subscribers drop their oldest queued entry.
func (h *Hub) Record(entry Entry) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	h.nextID++
	entry.ID = h.nextID
	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now().UTC()
	}
	entry.Attrs = cloneAttrs(entry.Attrs)

	pluginEntries := append(h.byPlugin[entry.PluginID], entry)
	if len(pluginEntries) > h.maxPerPlugin {
		pluginEntries = append([]Entry(nil), pluginEntries[len(pluginEntries)-h.maxPerPlugin:]...)
	}
	h.byPlugin[entry.PluginID] = pluginEntries

	h.global = append(h.global, entry)
	if len(h.global) > maxGlobalEntries {
		h.global = append([]Entry(nil), h.global[len(h.global)-maxGlobalEntries:]...)
	}

	for _, sub := range h.subscribers {
		if sub.pluginID != "all" && sub.pluginID != entry.PluginID {
			continue
		}
		select {
		case sub.channel <- cloneEntry(entry):
		default:
			select {
			case <-sub.channel:
			default:
			}
			select {
			case sub.channel <- cloneEntry(entry):
			default:
			}
		}
	}
}

// Entries returns the retained history for a plugin, or all retained entries
// when pluginID is "all".
func (h *Hub) Entries(pluginID string) []Entry {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.entriesLocked(pluginID)
}

func (h *Hub) entriesLocked(pluginID string) []Entry {
	entries := h.byPlugin[pluginID]
	if pluginID == "all" {
		entries = h.global
	}
	out := make([]Entry, len(entries))
	for i, entry := range entries {
		out[i] = cloneEntry(entry)
	}
	return out
}

// Clear removes retained history for a plugin, or all retained history when
// pluginID is "all". It does not disconnect active subscribers.
func (h *Hub) Clear(pluginID string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if pluginID == "all" {
		clear(h.byPlugin)
		h.global = nil
		return
	}
	delete(h.byPlugin, pluginID)
	remaining := h.global[:0]
	for _, entry := range h.global {
		if entry.PluginID != pluginID {
			remaining = append(remaining, entry)
		}
	}
	h.global = remaining
}

// Subscribe returns a snapshot of retained entries and a channel for subsequent
// entries. Call the returned unsubscribe function to release the subscription.
func (h *Hub) Subscribe(pluginID string) (history []Entry, ch <-chan Entry, unsubscribe func()) {
	if h == nil {
		closed := make(chan Entry)
		close(closed)
		return nil, closed, func() {}
	}
	h.mu.Lock()
	h.nextSubscriber++
	id := h.nextSubscriber
	channel := make(chan Entry, subscriptionSize)
	h.subscribers[id] = subscriber{pluginID: pluginID, channel: channel}
	history = h.entriesLocked(pluginID)
	h.mu.Unlock()

	var once sync.Once
	unsubscribe = func() {
		once.Do(func() {
			h.mu.Lock()
			if sub, ok := h.subscribers[id]; ok {
				delete(h.subscribers, id)
				close(sub.channel)
			}
			h.mu.Unlock()
		})
	}
	return history, channel, unsubscribe
}

func cloneAttrs(attrs map[string]any) map[string]any {
	if attrs == nil {
		return nil
	}
	out := make(map[string]any, len(attrs))
	for key, value := range attrs {
		out[key] = value
	}
	return out
}

func cloneEntry(entry Entry) Entry {
	entry.Attrs = cloneAttrs(entry.Attrs)
	return entry
}

type multiHandler struct {
	base   slog.Handler
	hub    *Hub
	attrs  []groupedAttr
	groups []string
}

type groupedAttr struct {
	attr   slog.Attr
	groups []string
}

// NewMultiHandler forwards records to base and records them in hub.
func NewMultiHandler(base slog.Handler, hub *Hub) slog.Handler {
	return &multiHandler{base: base, hub: hub}
}

func (h *multiHandler) Enabled(ctx context.Context, level slog.Level) bool {
	if h.hub != nil {
		return true
	}
	return h.base != nil && h.base.Enabled(ctx, level)
}

func (h *multiHandler) Handle(ctx context.Context, record slog.Record) error {
	var baseErr error
	if h.base != nil && h.base.Enabled(ctx, record.Level) {
		baseErr = h.base.Handle(ctx, record)
	}
	if h.hub == nil {
		return baseErr
	}

	attrs := make(map[string]any, len(h.attrs)+record.NumAttrs())
	pluginID := ""
	add := func(attr slog.Attr, groups []string) {
		attr.Value = attr.Value.Resolve()
		if attr.Equal(slog.Attr{}) {
			return
		}
		key := attr.Key
		if len(groups) > 0 {
			key = joinGroups(groups, key)
		}
		value := slogValue(attr.Value)
		attrs[key] = value
		if key == "plugin_id" {
			if id, ok := value.(string); ok {
				pluginID = id
			}
		}
	}
	for _, attr := range h.attrs {
		add(attr.attr, attr.groups)
	}
	record.Attrs(func(attr slog.Attr) bool {
		add(attr, h.groups)
		return true
	})
	h.hub.Record(Entry{
		Timestamp: record.Time,
		Level:     record.Level.String(),
		PluginID:  pluginID,
		Message:   record.Message,
		Attrs:     attrs,
	})
	return baseErr
}

func (h *multiHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	clone := *h
	clone.attrs = append([]groupedAttr(nil), h.attrs...)
	for _, attr := range attrs {
		clone.attrs = append(clone.attrs, groupedAttr{
			attr:   attr,
			groups: append([]string(nil), h.groups...),
		})
	}
	if h.base != nil {
		clone.base = h.base.WithAttrs(attrs)
	}
	return &clone
}

func (h *multiHandler) WithGroup(name string) slog.Handler {
	clone := *h
	if name != "" {
		clone.groups = append(append([]string(nil), h.groups...), name)
	}
	if h.base != nil {
		clone.base = h.base.WithGroup(name)
	}
	return &clone
}

func joinGroups(groups []string, key string) string {
	if key == "" {
		return ""
	}
	for i := len(groups) - 1; i >= 0; i-- {
		key = groups[i] + "." + key
	}
	return key
}

func slogValue(value slog.Value) any {
	value = value.Resolve()
	switch value.Kind() {
	case slog.KindGroup:
		group := make(map[string]any)
		for _, attr := range value.Group() {
			group[attr.Key] = slogValue(attr.Value)
		}
		return group
	default:
		raw := value.Any()
		if err, ok := raw.(error); ok {
			return err.Error()
		}
		if s, ok := raw.(fmt.Stringer); ok {
			return s.String()
		}
		return raw
	}
}
