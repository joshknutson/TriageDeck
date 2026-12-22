# Forgejo

## Overview

The Forgejo plugin uses the Forgejo / Gitea REST API to collect open pull requests where your review is requested and, during full syncs, open issues assigned to you. Review requests are high priority; labels such as `urgent`, `p0`, `security`, and `hotfix` raise an item to critical.

## Setup & Guided Auth

Set `FORGEJO_BASE_URL` to your Forgejo or Gitea instance (for example, `https://git.example.com`; replace `codeberg.org` with your own host). Generate a read-only personal access token under **Settings -> Applications** and set `FORGEJO_TOKEN`. Set `FORGEJO_USERNAME` optionally; when omitted, TriageDeck discovers your login with `GET /api/v1/user`.

Required access: read issues, repositories, and user information visible to the connected account. Use least-privilege token permissions.

## Environment Variables

| Variable | Required | Description |
| --- | --- | --- |
| `FORGEJO_TOKEN` | Yes | Read-only personal access token. |
| `FORGEJO_BASE_URL` | Yes | Forgejo/Gitea instance URL, e.g. `https://codeberg.org`. |
| `FORGEJO_USERNAME` | No | Login to display; auto-discovered when empty. |

## Config Options

`fast_schedule` defaults to `*/5 * * * *` and fetches review-requested open PRs. `full_schedule` defaults to `0 * * * *` and fetches those PRs plus assigned open issues; full sync reconciles missing items. `settings` is currently unused. Example:

```yaml
plugins:
  forgejo:
    enabled: true
    fast_schedule: "*/5 * * * *"
    full_schedule: "0 * * * *"
    settings: {}
```

## Phase 1 status / Phase 2 roadmap

Phase 1: REST search, optional login discovery, priority mapping, and full-sync reconciliation are implemented. Phase 2: add pagination beyond the initial search page, incremental updates, and richer repository/team filters.
