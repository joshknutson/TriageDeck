# Microsoft 365

## Overview

The Microsoft 365 plugin syncs incomplete Microsoft To Do tasks, flagged Outlook emails from To Do's `flaggedEmails` list, and incomplete Microsoft Planner tasks through the Microsoft Graph v1.0 REST API. Fast syncs include flagged email, high/critical items, and tasks due within 48 hours; full syncs include all incomplete tasks and reconcile missing items.

The delegated `Tasks.Read` permission covers To Do lists/tasks, flagged Outlook emails, and Planner tasks. It is suitable for enterprise Entra tenants and does not require Teams admin consent. Teams mentions are a Phase 2 feature and are not queried by the current sync.

## Setup & Guided Auth

For a quick token, open [Microsoft Graph Explorer](https://developer.microsoft.com/en-us/graph/graph-explorer), sign in, consent to delegated `Tasks.Read` and `User.Read`, and copy the access token into `M365_ACCESS_TOKEN`. Alternatively, register an application in [Microsoft Entra ID](https://portal.azure.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade), grant those delegated permissions, and obtain an access token for Microsoft Graph.

`Chat.Read` is optional and reserved for Phase 2 Teams mentions. No `Mail.Read` permission is required for flagged Outlook emails because they are read through To Do's flagged-email list.

## Environment Variables

| Variable | Required | Description |
| --- | --- | --- |
| `M365_ACCESS_TOKEN` | Yes | Microsoft Graph delegated access token. |
| `M365_TENANT_ID` | No | Entra ID tenant ID; use `common` when appropriate. Reserved for Phase 2 OAuth2 PKCE. |
| `M365_CLIENT_ID` | No | Entra ID application client ID. Reserved for Phase 2 OAuth2 PKCE. |

## Config Options

`fast_schedule` defaults to `*/10 * * * *`; `full_schedule` defaults to `0 * * * *`.

| Setting | Default | Description |
| --- | --- | --- |
| `include_todo` | `true` | Sync Microsoft To Do lists/tasks and flagged Outlook emails. |
| `include_planner` | `true` | Sync Microsoft Planner tasks. |

Example:

```yaml
plugins:
  microsoft365:
    enabled: true
    fast_schedule: "*/10 * * * *"
    full_schedule: "0 * * * *"
    settings:
      include_todo: true
      include_planner: true
```

If Planner is unavailable for the signed-in account or tenant (Graph returns 403 or 404), the sync continues with To Do results and reports that Planner was skipped.

## Phase 2 roadmap

Add OAuth2 PKCE token acquisition/refresh using `M365_TENANT_ID` and `M365_CLIENT_ID`, plus optional Teams mention sync using `Chat.Read`.
