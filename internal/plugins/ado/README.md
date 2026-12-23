# Azure DevOps

## Overview

The Azure DevOps plugin syncs active pull requests awaiting your review and pull requests you authored. Full syncs also retrieve assigned active work items and reconcile missing items.

## Setup & Guided Auth

Create a token in [Azure DevOps Personal Access Tokens](https://dev.azure.com/_usersSettings/tokens). Grant **Code: Read** and **Work Items: Read** for pull requests and work items, respectively. Manual PAT authentication uses HTTP Basic authentication with an empty username and the PAT as its password.

Alternatively, install Azure CLI (`az`), run `az login`, and choose **Use Azure CLI SSO** on `/setup`. TriageDeck requests an access token for the official Azure DevOps Entra resource ID `499b84ac-1321-427f-aa17-267ca6975798` and sends it as a Bearer token. Set the organization URL in either mode; optionally restrict retrieval to one project.

## Environment Variables

| Variable | Required | Description |
| --- | --- | --- |
| `ADO_PAT` | Manual only | Personal access token with Code (Read) and Work Items (Read). |
| `ADO_ORG_URL` | Yes | Organization URL, e.g. `https://dev.azure.com/your-org`. |
| `ADO_PROJECT` | No | Optional project filter for pull requests and work items. |
| `ADO_AUTH_MODE` | CLI only | Set to `az_cli` to use the local Azure CLI session. |

## Sync behavior

Fast sync discovers the authenticated Azure DevOps user, then fetches active pull requests where the user is a reviewer or creator. Full sync performs the same pull request sync and also queries WIQL for up to 100 assigned, active work items. Pull request and work item results are deduplicated by their stable item IDs. If a PAT lacks Code: Read or Work Items: Read, that scope is skipped with a note while any other available scope is still synchronized.

The default schedules are `fast_schedule: "*/5 * * * *"` and `full_schedule: "0 * * * *"`. Example:

```yaml
plugins:
  ado:
    enabled: true
    fast_schedule: "*/5 * * * *"
    full_schedule: "0 * * * *"
    settings: {}
```
