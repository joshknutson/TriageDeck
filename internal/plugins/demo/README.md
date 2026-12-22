# Demo Seed

## Overview

The `demo` plugin works out of the box and generates 17 locally seeded queue items across Salesforce, Datadog, GitHub, Azure DevOps, and Confluence. The examples include escalated customer cases, triggered monitors, review requests, assigned work, mentions, and SLA deadlines. No remote service is contacted.

## Setup & Guided Auth

No authentication is required. Enable the plugin to preview the queue; there is no token or external setup link.

## Environment Variables

None.

## Config Options

The plugin accepts the standard `fast_schedule` and `full_schedule` fields, but both sync modes return the same fresh seed set and never prune items. `settings` is currently unused. Example:

```yaml
plugins:
  demo:
    enabled: true
    fast_schedule: "*/2 * * * *"
    full_schedule: "*/30 * * * *"
    settings: {}
```

## Phase 1 status / Phase 2 roadmap

Phase 1: complete as a credential-free seed/demo source. Phase 2: retain the demo experience while adding richer sample scenarios and configurable seed profiles if useful.
