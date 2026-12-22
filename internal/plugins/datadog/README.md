# Datadog

## Overview

The Datadog plugin is intended to bring triggered infrastructure and application monitors into the queue. Phase 1 provides authentication metadata and a configured stub sync; monitor retrieval is not yet implemented.

## Setup & Guided Auth

Create an API key in [Datadog Organization Settings](https://app.datadoghq.com/organization-settings/api-keys). Create a separate [application key](https://app.datadoghq.com/organization-settings/application-keys) for TriageDeck, granting only the monitor-read permissions available to your account. Keep both keys secret. For non-US accounts, configure your site's hostname.

Required permissions: API key authentication and application-key access to read monitors.

## Environment Variables

| Variable | Required | Description |
| --- | --- | --- |
| `DATADOG_API_KEY` | Yes | Datadog API key. |
| `DATADOG_APP_KEY` | Yes | Secret application key with monitor-read access. |
| `DATADOG_SITE` | No | Site hostname, e.g. `us3.datadoghq.com`; defaults to `datadoghq.com`. |

## Config Options

`fast_schedule` defaults to `*/2 * * * *`; `full_schedule` defaults to `*/30 * * * *`. `settings` is currently unused. Example:

```yaml
plugins:
  datadog:
    enabled: true
    fast_schedule: "*/2 * * * *"
    full_schedule: "*/30 * * * *"
    settings: {}
```

## Phase 1 status / Phase 2 roadmap

Phase 1: plugin metadata and required-key validation are implemented; configured sync clearly reports that live monitor retrieval is not yet available. Phase 2: query monitors in Alert or Warn state on fast sync and enumerate/reconcile the full monitor set on full sync.
