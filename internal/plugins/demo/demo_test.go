package demo

import (
	"net/url"
	"testing"
	"time"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

func TestSeedItemsAreValidAcrossServices(t *testing.T) {
	items := SeedItems(time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC))
	if len(items) != 23 {
		t.Fatalf("SeedItems() returned %d items, want 23", len(items))
	}
	want := map[string]int{
		"salesforce": 4, "datadog": 3, "github": 4, "ado": 3, "confluence": 3,
		"jira": 2, "microsoft365": 2, "forgejo": 2,
	}
	seen := make(map[string]int)
	validPriorities := map[plugins.Priority]bool{
		plugins.PriorityCritical: true, plugins.PriorityHigh: true, plugins.PriorityMedium: true,
		plugins.PriorityLow: true, plugins.PriorityInfo: true,
	}
	for _, item := range items {
		seen[item.PluginID]++
		if item.ID != plugins.MakeItemID(item.PluginID, item.ExternalID) {
			t.Errorf("%s has unstable ID %q", item.ExternalID, item.ID)
		}
		if !validPriorities[item.Priority] {
			t.Errorf("%s has invalid priority %q", item.ID, item.Priority)
		}
		u, err := url.Parse(item.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			t.Errorf("%s has invalid URL %q", item.ID, item.URL)
		}
		if item.SourceUpdatedAt.IsZero() || item.FirstSeenAt.IsZero() || item.LastSyncedAt.IsZero() {
			t.Errorf("%s is missing timestamps", item.ID)
		}
		if item.Title == "" || item.Summary == "" || item.Kind == "" {
			t.Errorf("%s is missing item content", item.ID)
		}
	}
	for service, count := range want {
		if seen[service] != count {
			t.Errorf("%s has %d items, want %d", service, seen[service], count)
		}
	}
}
