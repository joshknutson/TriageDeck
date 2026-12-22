# Confluence

## Overview

The Confluence plugin is intended to surface pages that mention you and assigned inline tasks. Phase 1 includes guided credentials and validation, but no live Confluence API integration.

## Setup & Guided Auth

Create an [Atlassian API token](https://id.atlassian.com/manage-profile/security/api-tokens). Use an account with read access only to the Confluence spaces needed for triage. Configure the token, the token owner's email address, and the site's Confluence base URL (include `/wiki` when used by your site).

Required access: read Confluence content and tasks visible to the connected account. Use least-privilege space permissions.

## Environment Variables

| Variable | Required | Description |
| --- | --- | --- |
| `CONFLUENCE_API_TOKEN` | Yes | Atlassian API token. |
| `CONFLUENCE_BASE_URL` | Yes | Site URL, e.g. `https://yourorg.atlassian.net/wiki`. |
| `CONFLUENCE_EMAIL` | Yes | Email address for the Atlassian account that owns the token. |

## Config Options

`fast_schedule` defaults to `*/10 * * * *`; `full_schedule` defaults to `0 * * * *`. `settings` is currently unused. Example:

```yaml
plugins:
  confluence:
    enabled: true
    fast_schedule: "*/10 * * * *"
    full_schedule: "0 * * * *"
    settings: {}
```

## Phase 1 status / Phase 2 roadmap

Phase 1: plugin metadata and required-key validation are implemented; configured sync returns an explicit stub message. Phase 2: check recent page/comment @mentions and urgent tasks on fast sync, then reconcile assigned inline tasks on full sync.
