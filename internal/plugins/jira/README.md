# Jira

## Overview

The Jira plugin is intended to surface assigned sprint issues, blockers, and @mentions from Jira Cloud. Phase 1 includes guided credentials and validation, but no live Jira API integration.

## Setup & Guided Auth

Create an [Atlassian API token](https://id.atlassian.com/manage-profile/security/api-tokens). Set `JIRA_API_TOKEN`, `JIRA_BASE_URL` to your Jira Cloud site URL, and `JIRA_EMAIL` to the token owner's Atlassian account email. Optionally set `JIRA_JQL_FILTER` to narrow the issues TriageDeck will sync.

Required access: read Jira issues and user information visible to the connected account. Use least-privilege project permissions.

## Environment Variables

| Variable | Required | Description |
| --- | --- | --- |
| `JIRA_API_TOKEN` | Yes | Atlassian API token. |
| `JIRA_BASE_URL` | Yes | Jira Cloud site URL, e.g. `https://yourorg.atlassian.net`. |
| `JIRA_EMAIL` | Yes | Email address for the Atlassian account that owns the token. |
| `JIRA_JQL_FILTER` | No | Optional JQL filter for issues to sync. |

## Config Options

`fast_schedule` defaults to `*/10 * * * *`; `full_schedule` defaults to `0 * * * *`. `settings` is currently unused. Example:

```yaml
plugins:
  jira:
    enabled: true
    fast_schedule: "*/10 * * * *"
    full_schedule: "0 * * * *"
    settings: {}
```

## Phase 1 status / Phase 2 roadmap

Phase 1: plugin metadata and required-key validation are implemented; configured sync returns an explicit stub message. Phase 2: query Highest/High priority issues and recent mentions on fast sync, then reconcile all assigned open issues with full sync.
