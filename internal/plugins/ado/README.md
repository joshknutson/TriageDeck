# Azure DevOps

## Overview

The Azure DevOps plugin is intended to aggregate pull requests awaiting review and assigned sprint work items. Phase 1 includes guided setup and credential validation, but does not yet call Azure DevOps APIs.

## Setup & Guided Auth

Create a token in [Azure DevOps Personal Access Tokens](https://dev.azure.com/_usersSettings/tokens). Use a short expiration and grant only **Code: Read** and **Work Items: Read**. Set the token and your organization URL; optionally restrict retrieval to one project.

## Environment Variables

| Variable | Required | Description |
| --- | --- | --- |
| `ADO_PAT` | Yes | Personal access token with Code (Read) and Work Items (Read). |
| `ADO_ORG_URL` | Yes | Organization URL, e.g. `https://dev.azure.com/your-org`. |
| `ADO_PROJECT` | No | Optional project name filter. |

## Config Options

`fast_schedule` defaults to `*/5 * * * *`; `full_schedule` defaults to `0 * * * *`. `settings` is currently unused. Example:

```yaml
plugins:
  ado:
    enabled: true
    fast_schedule: "*/5 * * * *"
    full_schedule: "0 * * * *"
    settings: {}
```

## Phase 1 status / Phase 2 roadmap

Phase 1: plugin metadata and required-key validation are implemented; configured sync returns an explicit stub message. Phase 2: fetch active PRs awaiting the current user's review on fast sync; on full sync, add assigned work items queried with WIQL and reconcile missing items.
