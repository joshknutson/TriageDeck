# GitHub

## Overview

The GitHub plugin uses the REST API v3 to collect:
- **Fast sync:** open pull requests where your review is requested AND open pull requests across your repositories (including **Dependabot** / **Renovate** PRs).
- **Full sync:** all fast-sync PRs plus assigned open issues, open issues in your repositories, and unread GitHub notifications (gracefully skipped if your token doesn't include notifications permission), reconciling closed items automatically.

Review requests and security Dependabot PRs default to high priority; labels such as `urgent`, `p0`, `security`, and `hotfix` (or `security_alert` notifications) raise an item to critical.

## Setup & Guided Auth

Create a fine-grained personal access token at [Create GitHub Fine-Grained Token](https://github.com/settings/personal-access-tokens/new?name=TriageDeck&description=Read-only+token+for+TriageDeck+PR+reviews+and+assigned+issues&pull_requests=read&issues=read). The link pre-fills the token name, description, and read-only **Pull requests** and **Issues** permissions (**Metadata: Read-only** is auto-selected by GitHub); just pick your resource owner and repositories. Set `GITHUB_TOKEN` to the generated token.

Alternatively, install GitHub CLI (`gh`), run `gh auth login`, and choose **Use GitHub CLI (`gh`)** on `/setup`. TriageDeck runs `gh auth token` when syncing and uses the returned token for API calls. Set `GITHUB_USERNAME` optionally; when omitted, TriageDeck discovers your login with `GET /user`.

## Environment Variables

| Variable | Required | Description |
| --- | --- | --- |
| `GITHUB_TOKEN` | Manual only | Fine-grained token with the read-only permissions above. |
| `GITHUB_USERNAME` | No | Login to search for; auto-discovered when empty. |
| `GITHUB_AUTH_MODE` | CLI only | Set to `gh_cli` to use the local GitHub CLI session. |

## Config Options

`fast_schedule` defaults to `*/5 * * * *` and fetches review-requested open PRs. `full_schedule` defaults to `0 * * * *` and fetches those PRs plus assigned open issues; full sync reconciles missing items. `settings` is reserved for future filters. Example:

```yaml
plugins:
  github:
    enabled: true
    fast_schedule: "*/5 * * * *"
    full_schedule: "0 * * * *"
    settings:
      include_review_requests: true
      include_assigned_issues: true
```

## Phase 1 status / Phase 2 roadmap

Phase 1: REST search, optional login discovery, priority mapping, and full-sync reconciliation are implemented. Phase 2: add pagination beyond the initial search page, incremental updates, and richer repository/team filters.
