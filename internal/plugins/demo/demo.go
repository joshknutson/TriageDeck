package demo

import (
	"context"
	"fmt"
	"time"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

type Plugin struct{}

func New() *Plugin { return &Plugin{} }

func (*Plugin) ID() string          { return "demo" }
func (*Plugin) DisplayName() string { return "Demo Seed" }
func (*Plugin) Description() string {
	return "A vivid, credential-free sample queue across all supported services."
}
func (*Plugin) Icon() string        { return "DEMO" }
func (*Plugin) AccentColor() string { return "#7C3AED" }
func (*Plugin) AuthSpec() plugins.AuthSpec {
	return plugins.AuthSpec{
		ProviderName: "Demo Seed",
		Summary:      "No credentials are required. Demo items are generated locally.",
		Steps:        []string{"Enable the demo plugin; no external account or token is needed."},
	}
}
func (*Plugin) IsConfigured(plugins.EnvLookup) bool { return true }

func (*Plugin) Sync(_ context.Context, _ plugins.SyncMode, _ plugins.PluginConfig, _ plugins.EnvLookup) (plugins.SyncResult, error) {
	return plugins.SyncResult{
		Items:        SeedItems(time.Now().UTC()),
		PruneMissing: false,
		Message:      "Showing locally generated demo items across Salesforce, Datadog, GitHub, Azure DevOps, Confluence, Jira, Microsoft 365, and Forgejo.",
	}, nil
}

// SeedItems returns a reproducible mix of urgent and routine work for the
// service columns. Dates are relative to now so SLA and task deadlines stay useful.
func SeedItems(now time.Time) []plugins.Item {
	now = now.UTC()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	due := func(d time.Duration) *time.Time { t := now.Add(d); return &t }
	items := []plugins.Item{
		{PluginID: "salesforce", ExternalID: "5008Z00001A1cQX", Title: "P1: Enterprise SSO outage blocking 450 users - Acme Corp", Summary: "Executive escalation: SAML login failures began after the identity-provider certificate rotation.", URL: "https://acme.my.salesforce.com/lightning/r/Case/5008Z00001A1cQX/view", Author: "Maya Chen", Kind: "case", Priority: plugins.PriorityCritical, Status: "escalated", Labels: []string{"P1", "Enterprise", "SLA < 2h"}, DueAt: due(45 * time.Minute), SourceUpdatedAt: ago(8 * time.Minute), Metadata: map[string]string{"account": "Acme Corp", "case_number": "00018432", "sla": "First response due in 45 minutes"}},
		{PluginID: "salesforce", ExternalID: "5008Z00001B7mPK", Title: "P1: Payment webhook timeouts causing invoice duplication", Summary: "Northstar Payments reports duplicate invoice events after repeated webhook retries.", URL: "https://northstar.my.salesforce.com/lightning/r/Case/5008Z00001B7mPK/view", Author: "Andre Lewis", Kind: "case", Priority: plugins.PriorityCritical, Status: "escalated", Labels: []string{"P1", "Enterprise", "Payments"}, DueAt: due(70 * time.Minute), SourceUpdatedAt: ago(17 * time.Minute), Metadata: map[string]string{"account": "Northstar Payments", "case_number": "00018467", "sla": "Resolution target in 70 minutes"}},
		{PluginID: "salesforce", ExternalID: "5008Z00001C4rTW", Title: "SLA at risk: nightly exports missing for Meridian Health", Summary: "Three scheduled exports have not arrived in the customer data lake.", URL: "https://meridian.my.salesforce.com/lightning/r/Case/5008Z00001C4rTW/view", Author: "Priya Nair", Kind: "case", Priority: plugins.PriorityHigh, Status: "open", Labels: []string{"SLA at risk", "Healthcare", "Data Export"}, DueAt: due(3 * time.Hour), SourceUpdatedAt: ago(35 * time.Minute), Metadata: map[string]string{"account": "Meridian Health", "case_number": "00018502", "sla": "Response due in 3 hours"}},
		{PluginID: "salesforce", ExternalID: "5008Z00001D9hLM", Title: "Follow up: configure audit-retention policy for Cedar & Finch", Summary: "Confirm the 365-day retention setting after the customer's compliance review.", URL: "https://cedarfinch.my.salesforce.com/lightning/r/Case/5008Z00001D9hLM/view", Author: "Jordan Lee", Kind: "case", Priority: plugins.PriorityMedium, Status: "open", Labels: []string{"Follow-up", "Compliance"}, DueAt: due(2 * 24 * time.Hour), SourceUpdatedAt: ago(2 * time.Hour), Metadata: map[string]string{"account": "Cedar & Finch", "case_number": "00018544", "sla": "Next response due tomorrow"}},
		{PluginID: "datadog", ExternalID: "monitor-78421", Title: "High 5xx rate on checkout-api (prod-us-east)", Summary: "5xx responses reached 8.4% over the last 10 minutes; checkout conversion is declining.", URL: "https://app.datadoghq.com/monitors/78421", Author: "Datadog Monitor", Kind: "alert", Priority: plugins.PriorityCritical, Status: "alert", Labels: []string{"production", "checkout", "5xx"}, SourceUpdatedAt: ago(4 * time.Minute), Metadata: map[string]string{"monitor_id": "78421", "service": "checkout-api", "region": "prod-us-east"}},
		{PluginID: "datadog", ExternalID: "monitor-78439", Title: "PostgreSQL primary replication lag > 30s", Summary: "Replica lag is 38 seconds on the orders cluster and increasing.", URL: "https://app.datadoghq.com/monitors/78439", Author: "Datadog Monitor", Kind: "alert", Priority: plugins.PriorityHigh, Status: "alert", Labels: []string{"production", "database", "postgresql"}, SourceUpdatedAt: ago(11 * time.Minute), Metadata: map[string]string{"monitor_id": "78439", "service": "orders-db", "lag_seconds": "38"}},
		{PluginID: "datadog", ExternalID: "monitor-78503", Title: "Redis memory utilization > 85%", Summary: "Cache memory is at 88%; eviction rate is climbing on the session cluster.", URL: "https://app.datadoghq.com/monitors/78503", Author: "Datadog Monitor", Kind: "alert", Priority: plugins.PriorityHigh, Status: "warn", Labels: []string{"production", "redis", "capacity"}, SourceUpdatedAt: ago(23 * time.Minute), Metadata: map[string]string{"monitor_id": "78503", "service": "session-cache", "utilization": "88%"}},
		{PluginID: "github", ExternalID: "pr-1842", Title: "Review requested: prevent duplicate billing retries", Summary: "Adds an idempotency key to retry scheduling and expands webhook regression coverage.", URL: "https://github.com/acme/payments/pull/1842", Author: "sara-dev", Kind: "pr_review", Priority: plugins.PriorityCritical, Status: "open", Labels: []string{"security", "payments", "needs-review"}, SourceUpdatedAt: ago(13 * time.Minute), Metadata: map[string]string{"repository": "acme/payments", "number": "1842"}},
		{PluginID: "github", ExternalID: "pr-927", Title: "Review requested: rotate signing keys without downtime", Summary: "Introduces overlapping key IDs during the customer-token signing-key rotation.", URL: "https://github.com/acme/identity/pull/927", Author: "omar-k", Kind: "pr_review", Priority: plugins.PriorityHigh, Status: "open", Labels: []string{"identity", "backend", "needs-review"}, SourceUpdatedAt: ago(28 * time.Minute), Metadata: map[string]string{"repository": "acme/identity", "number": "927"}},
		{PluginID: "github", ExternalID: "issue-611", Title: "Assigned: document regional failover runbook", Summary: "Capture recovery checks and owner handoffs for the next resilience exercise.", URL: "https://github.com/acme/platform/issues/611", Author: "nina-ops", Kind: "issue", Priority: plugins.PriorityMedium, Status: "open", Labels: []string{"documentation", "reliability"}, SourceUpdatedAt: ago(3 * time.Hour), Metadata: map[string]string{"repository": "acme/platform", "number": "611"}},
		{PluginID: "github", ExternalID: "issue-204", Title: "Assigned: investigate flaky Safari invite flow", Summary: "Intermittent browser tests fail after accepting an organization invitation.", URL: "https://github.com/acme/web/issues/204", Author: "leo-frontend", Kind: "issue", Priority: plugins.PriorityMedium, Status: "open", Labels: []string{"bug", "frontend", "safari"}, SourceUpdatedAt: ago(5 * time.Hour), Metadata: map[string]string{"repository": "acme/web", "number": "204"}},
		{PluginID: "ado", ExternalID: "pr-4821", Title: "PR 4821: Add circuit breaker to inventory fan-out", Summary: "Review the retry budget and fallback behavior before the release branch is cut.", URL: "https://dev.azure.com/contoso/Commerce/_git/Inventory/pullrequest/4821", Author: "alex.morgan", Kind: "pr_review", Priority: plugins.PriorityHigh, Status: "active", Labels: []string{"Inventory", "Release 2026.12"}, SourceUpdatedAt: ago(19 * time.Minute), Metadata: map[string]string{"project": "Commerce", "repository": "Inventory", "pull_request_id": "4821"}},
		{PluginID: "ado", ExternalID: "workitem-19374", Title: "Sprint task: backfill customer consent timestamps", Summary: "Repair historical consent events before the privacy export deadline.", URL: "https://dev.azure.com/contoso/Commerce/_workitems/edit/19374", Author: "danielle.r", Kind: "task", Priority: plugins.PriorityMedium, Status: "Active", Labels: []string{"Sprint 48", "Privacy"}, SourceUpdatedAt: ago(90 * time.Minute), Metadata: map[string]string{"project": "Commerce", "work_item_id": "19374", "work_item_type": "Task"}},
		{PluginID: "ado", ExternalID: "bug-19402", Title: "Bug: shipment webhook drops tracking updates on retry", Summary: "Second delivery attempt overwrites the carrier event cursor and loses the latest scan.", URL: "https://dev.azure.com/contoso/Fulfillment/_workitems/edit/19402", Author: "ravi.p", Kind: "bug", Priority: plugins.PriorityHigh, Status: "Active", Labels: []string{"Bug", "Fulfillment", "Customer impact"}, SourceUpdatedAt: ago(42 * time.Minute), Metadata: map[string]string{"project": "Fulfillment", "work_item_id": "19402", "work_item_type": "Bug"}},
		{PluginID: "confluence", ExternalID: "task-OPS-318", Title: "@mention: confirm rollback owner for the EU cutover", Summary: "Marta tagged you in the production readiness page; add the named rollback contact.", URL: "https://acme.atlassian.net/wiki/spaces/OPS/pages/882013/Production+readiness", Author: "Marta Silva", Kind: "task", Priority: plugins.PriorityHigh, Status: "open", Labels: []string{"@mention", "EU cutover"}, DueAt: due(5 * time.Hour), SourceUpdatedAt: ago(12 * time.Minute), Metadata: map[string]string{"space": "OPS", "page": "Production readiness", "task_id": "OPS-318"}},
		{PluginID: "confluence", ExternalID: "task-SEC-092", Title: "Action item: attach evidence for quarterly access review", Summary: "Upload the final service-account attestations to the audit checklist.", URL: "https://acme.atlassian.net/wiki/spaces/SEC/pages/771204/Quarterly+access+review", Author: "Elliot Park", Kind: "task", Priority: plugins.PriorityMedium, Status: "open", Labels: []string{"Security", "Audit"}, DueAt: due(24 * time.Hour), SourceUpdatedAt: ago(65 * time.Minute), Metadata: map[string]string{"space": "SEC", "page": "Quarterly access review", "task_id": "SEC-092"}},
		{PluginID: "confluence", ExternalID: "task-ENG-441", Title: "@mention: review cache warm-up checklist", Summary: "The platform team needs your sign-off on the new deploy-time warm-up sequence.", URL: "https://acme.atlassian.net/wiki/spaces/ENG/pages/905314/Cache+deployment+guide", Author: "Tom Becker", Kind: "task", Priority: plugins.PriorityMedium, Status: "open", Labels: []string{"@mention", "Platform"}, DueAt: due(36 * time.Hour), SourceUpdatedAt: ago(2 * time.Hour), Metadata: map[string]string{"space": "ENG", "page": "Cache deployment guide", "task_id": "ENG-441"}},
		{PluginID: "jira", ExternalID: "PLAT-1402", Title: "P1: Production billing job deadlocking on shard 3", Summary: "Invoice processing is stalled after concurrent ledger updates deadlock; the production queue is backing up.", URL: "https://acme.atlassian.net/browse/PLAT-1402", Author: "Nora Patel", Kind: "bug", Priority: plugins.PriorityCritical, Status: "In Progress", Labels: []string{"P1", "Production", "Billing"}, DueAt: due(30 * time.Minute), SourceUpdatedAt: ago(3 * time.Minute), Metadata: map[string]string{"project": "PLAT", "issue_key": "PLAT-1402", "issue_type": "Bug"}},
		{PluginID: "jira", ExternalID: "CORE-889", Title: "Finalize OAuth PKCE rollout checklist", Summary: "Sprint story to confirm mobile callback coverage, staged rollout metrics, and the support handoff before enabling PKCE for every tenant.", URL: "https://acme.atlassian.net/browse/CORE-889", Author: "Evan Brooks", Kind: "story", Priority: plugins.PriorityHigh, Status: "To Do", Labels: []string{"Sprint 48", "OAuth", "@mention"}, DueAt: due(8 * time.Hour), SourceUpdatedAt: ago(16 * time.Minute), Metadata: map[string]string{"project": "CORE", "issue_key": "CORE-889", "issue_type": "Story"}},
		{PluginID: "microsoft365", ExternalID: "teams-mention-20261222-01", Title: "Teams @mention: VP Engineering asked for Q4 uptime SLA numbers", Summary: "Please share the audited regional availability and the two remaining error-budget exceptions before the board review.", URL: "https://teams.microsoft.com/l/message/19:engineering/1734876000000", Author: "Renee Wallace", Kind: "mention", Priority: plugins.PriorityHigh, Status: "unread", Labels: []string{"@mention", "Leadership", "Q4 review"}, DueAt: due(2 * time.Hour), SourceUpdatedAt: ago(6 * time.Minute), Metadata: map[string]string{"channel": "Engineering", "team": "Platform Leadership", "message_id": "1734876000000"}},
		{PluginID: "microsoft365", ExternalID: "outlook-flagged-20261222-02", Title: "Flagged email: Renew enterprise wildcard TLS certificate before Jan 5", Summary: "The certificate for *.api.acme.example expires soon; confirm the renewal request and attach the updated chain to the change ticket.", URL: "https://outlook.office.com/mail/inbox/id/AAMkAGQ2Y2VydC1yZW5ld2Fs", Author: "Certificate Operations", Kind: "flagged_email", Priority: plugins.PriorityMedium, Status: "flagged", Labels: []string{"Outlook", "To Do", "Certificate"}, DueAt: due(14 * 24 * time.Hour), SourceUpdatedAt: ago(52 * time.Minute), Metadata: map[string]string{"mailbox": "engineering@acme.example", "flag_status": "flagged", "service": "Outlook"}},
		{PluginID: "forgejo", ExternalID: "pr-118", Title: "Review requested: Add WAL checkpoint tuning to telemetry collector", Summary: "Tune checkpoint intervals under sustained write load and document the expected disk-latency trade-offs before the next collector release.", URL: "https://git.acme.internal/platform/telemetry/pulls/118", Author: "linh-tran", Kind: "pr_review", Priority: plugins.PriorityHigh, Status: "open", Labels: []string{"review requested", "performance", "telemetry"}, SourceUpdatedAt: ago(9 * time.Minute), Metadata: map[string]string{"repository": "platform/telemetry", "number": "118"}},
		{PluginID: "forgejo", ExternalID: "issue-47", Title: "Assigned: Publish ARM64 container image on release tags", Summary: "Add the ARM64 build to the release workflow and verify the published manifest on the edge gateway.", URL: "https://git.acme.internal/platform/edge-agent/issues/47", Author: "marco-r", Kind: "issue", Priority: plugins.PriorityMedium, Status: "open", Labels: []string{"release", "arm64", "containers"}, DueAt: due(3 * 24 * time.Hour), SourceUpdatedAt: ago(47 * time.Minute), Metadata: map[string]string{"repository": "platform/edge-agent", "number": "47"}},
	}

	for i := range items {
		items[i].ID = plugins.MakeItemID(items[i].PluginID, items[i].ExternalID)
		items[i].TriageState = plugins.StateActive
		items[i].FirstSeenAt = items[i].SourceUpdatedAt
		items[i].LastSyncedAt = now
		if items[i].Metadata == nil {
			items[i].Metadata = make(map[string]string)
		}
		items[i].Metadata["demo"] = "true"
		if items[i].Summary == "" {
			items[i].Summary = fmt.Sprintf("%s requires attention.", items[i].Title)
		}
	}
	return items
}

// SeedItemIDs returns the deterministic IDs of all locally generated demo items
// so non-demo runs can purge stale demo entries from a shared SQLite database.
func SeedItemIDs() []string {
	seeded := SeedItems(time.Unix(0, 0).UTC())
	ids := make([]string, len(seeded))
	for i, item := range seeded {
		ids[i] = item.ID
	}
	return ids
}
