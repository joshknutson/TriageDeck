# Salesforce

## Overview

The Salesforce plugin live-syncs open Cases through the Salesforce REST API and maps escalation, priority, owner, timestamps, and case links into the unified queue. Fast sync requests open Critical/High/P1/Urgent or escalated Cases (up to 50); full sync requests all open Cases (up to 100) and prunes missing items.

## Authentication

Use either of these methods:

- **Salesforce CLI SSO:** install the Salesforce CLI (`sf`), sign in with `sf org login web`, then choose **Connect via Salesforce CLI** on `/setup`. TriageDeck reuses the authenticated org and obtains a fresh CLI access token for each sync.
- **Manual OAuth token:** create/select a Connected App or External Client App for a restricted integration user with API (`api`) access. Set the access token and your HTTPS My Domain URL in `/setup` or `.env`.

The CLI must be authenticated locally. Use `sf org list --json` to inspect available orgs and `sf org login web` to add an authenticated org.

## Environment Variables

| Variable | Required | Description |
| --- | --- | --- |
| `SALESFORCE_AUTH_MODE` | CLI only | Set to `sf_cli` to reuse the Salesforce CLI session. |
| `SALESFORCE_SF_ORG` | No | Optional Salesforce CLI org alias or username; the default org is used when empty. |
| `SALESFORCE_ACCESS_TOKEN` | Manual only | OAuth access token for the integration user. |
| `SALESFORCE_INSTANCE_URL` | Manual only | HTTPS My Domain URL, e.g. `https://yourorg.my.salesforce.com`. |
| `SALESFORCE_QUEUE_FILTER` | No | Optional text matched against `Owner.Name`. Single quotes are escaped in SOQL. |

Keep tokens out of logs and source control. The integration user needs read access to Cases and the fields queried by TriageDeck.

## Sync behavior

Both modes query `Case` fields `Id`, `CaseNumber`, `Subject`, `Description`, `Priority`, `Status`, `IsEscalated`, `LastModifiedDate`, `CreatedDate`, and `Owner.Name` through `/services/data/v60.0/query`. Queue filtering adds an escaped `Owner.Name LIKE` condition. Escalated Cases and Critical/P1/Urgent Cases are critical; High/P2 are high; Low/P4 are low; other cases are medium. Full sync sets `PruneMissing` for reconciliation.

The default schedules are `fast_schedule: "*/2 * * * *"` and `full_schedule: "*/30 * * * *"`.
