# Microsoft 365

## Overview

The Microsoft 365 plugin is intended to surface flagged Outlook emails, Planner/To Do tasks, and Teams @mentions via Microsoft Graph. Phase 1 includes guided credentials and validation, but no live Microsoft Graph integration.

## Setup & Guided Auth

Use [Microsoft Graph Explorer](https://developer.microsoft.com/en-us/graph/graph-explorer) for quick testing, or register an application in [Microsoft Entra ID](https://portal.azure.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade). Grant delegated read access to mail, tasks, chats, and the user profile, then set `M365_ACCESS_TOKEN` to the access token. Optionally set `M365_TENANT_ID` and `M365_CLIENT_ID` for Phase 2 PKCE token refresh.

Required delegated scopes: `Mail.Read`, `Tasks.Read`, `Chat.Read`, and `User.Read`.

## Environment Variables

| Variable | Required | Description |
| --- | --- | --- |
| `M365_ACCESS_TOKEN` | Yes | Microsoft Graph delegated access token. |
| `M365_TENANT_ID` | No | Entra ID tenant ID; use `common` when appropriate. |
| `M365_CLIENT_ID` | No | Entra ID application client ID; reserved for Phase 2 PKCE refresh. |

## Config Options

`fast_schedule` defaults to `*/10 * * * *`; `full_schedule` defaults to `0 * * * *`. `settings` is currently unused. Example:

```yaml
plugins:
  microsoft365:
    enabled: true
    fast_schedule: "*/10 * * * *"
    full_schedule: "0 * * * *"
    settings: {}
```

## Phase 1 status / Phase 2 roadmap

Phase 1: plugin metadata and required-key validation are implemented; configured sync returns an explicit stub message. Phase 2: query recent Teams mentions and high-importance flagged mail on fast sync, then reconcile flagged emails and Planner/To Do tasks with due dates on full sync.
