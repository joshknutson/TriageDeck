package store

import (
	"context"
	"testing"
	"time"
)

func TestBriefStoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	empty, err := st.GetBrief(ctx)
	if err != nil || empty != nil {
		t.Fatalf("expected nil empty brief, got (%+v, %v)", empty, err)
	}

	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	first := &StoredBrief{
		Provider:         "opencode",
		Summary:          "First summary",
		UrgentJSON:       `[{"id":"sf:1","source":"salesforce","title":"Outage","reason":"Down"}]`,
		EasyWinsJSON:     `[]`,
		SlippingJSON:     `[]`,
		ItemsHash:        "hash-1",
		UrgentIDsJSON:    `["sf:1"]`,
		UrgentAlert:      true,
		UrgentAlertCount: 2,
		ItemCount:        10,
		GeneratedAt:      now,
	}
	if err := st.SaveBrief(ctx, first); err != nil {
		t.Fatalf("SaveBrief: %v", err)
	}

	got, err := st.GetBrief(ctx)
	if err != nil || got == nil {
		t.Fatalf("GetBrief: (%+v, %v)", got, err)
	}
	if got.Provider != "opencode" || got.Summary != "First summary" || !got.UrgentAlert || got.UrgentAlertCount != 2 || got.ItemCount != 10 {
		t.Fatalf("unexpected brief: %+v", got)
	}

	if err := st.ClearBriefUrgentAlert(ctx); err != nil {
		t.Fatalf("ClearBriefUrgentAlert: %v", err)
	}
	cleared, err := st.GetBrief(ctx)
	if err != nil || cleared == nil || cleared.UrgentAlert || cleared.UrgentAlertCount != 0 {
		t.Fatalf("expected alert cleared, got (%+v, %v)", cleared, err)
	}
}
