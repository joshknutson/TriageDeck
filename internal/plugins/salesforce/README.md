# Salesforce

## Overview

The Salesforce plugin is intended to surface customer support cases, escalations, and SLA deadlines in TriageDeck. Its Phase 1 package includes guided credentials and a clear stub sync; it does not yet call Salesforce APIs.

## Setup & Guided Auth

Open [Salesforce Setup](https://login.salesforce.com/lightning/setup/SetupOneHome/home). Create or select a Connected App / External Client App for a restricted integration user, enable API access, and use your organization's approved OAuth flow to obtain an access token. Limit access to the cases and fields needed for triage. Provide the instance URL and, optionally, a queue filter.

Required access: Salesforce API access (`api`) and the case/field read permissions granted to the integration user.

## Environment Variables

| Variable | Required | Description |
| --- | --- | --- |
| `SALESFORCE_ACCESS_TOKEN` | Yes | OAuth access token for the integration user. |
| `SALESFORCE_INSTANCE_URL` | Yes | HTTPS My Domain URL, e.g. `https://yourorg.my.salesforce.com`. |
| `SALESFORCE_QUEUE_FILTER` | No | Optional support queue filter. |

## Config Options

The default `fast_schedule` is `*/2 * * * *`; `full_schedule` is `*/30 * * * *`. `settings.prioritize_p1` is enabled by default in the sample configuration. Example:

```yaml
plugins:
  salesforce:
    enabled: true
    fast_schedule: "*/2 * * * *"
    full_schedule: "*/30 * * * *"
    settings:
      prioritize_p1: true
```

## Phase 1 status / Phase 2 roadmap

Phase 1: plugin metadata and credential validation are implemented; configured sync returns an explicit stub message. Phase 2: query critical or escalated cases on fast sync, then all open cases assigned to the integration user or selected queue on full sync, including SLA-derived due dates and missing-case reconciliation.
