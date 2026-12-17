# Worklogs, reports, dashboards, notifications, and automations

Applies to CLI `@CLI_VERSION@` (API v1). Always run `plane-cli schema <cmd>`
to verify exact body schemas and concurrency requirements before writing.

## Worklogs (time tracking)

```sh recipe
plane-cli worklog list --work-item "$ITEM" --output table
plane-cli worklog summary --work-item "$ITEM"
plane-cli worklog project-summary
plane-cli worklog workspace-summary
plane-cli worklog create --work-item "$ITEM" --duration-minutes 45 --date 2026-12-17 --dry-run
plane-cli worklog create --work-item "$ITEM" --duration-minutes 45 --date 2026-12-17 --yes
```

- **Shortcut flags**: `worklog create` requires `--duration-minutes` (integer
  `1..2147483647`) and `--date` (`YYYY-MM-DD`), with optional `--description`
  (≤255 chars), unless `--body-file` is used (strictly mutually exclusive).
  `worklog update` requires `--work-item`, `--id`, and at least one changed
  field or `--body-file`.
- `worklog list`, `project-summary`, and `workspace-summary` accept optional
  `--date-from` and `--date-to` (`YYYY-MM-DD`).
- `worklog delete` is **Tier-H** (irreversible; requires human approval and
  `--allow-high-impact --yes`).

## Reports, analytics, dashboards, and exports

```sh recipe
plane-cli report summary --project-ids "$PROJECT"
plane-cli report breakdown --project-ids "$PROJECT" --group-by state
plane-cli analytic get
plane-cli analytic project-stats
plane-cli analytic project-advance
plane-cli dashboard list --output table
```

- **Dashboard `If-Match` concurrency**: read the current revision with
  `dashboard get --dashboard-id "$DASHBOARD"`, then pass exact quoted
  `--if-match '"<revision>"'` on `dashboard add-widget` and `dashboard delete`.
  Missing `If-Match` returns `428`; stale revisions return `409` (re-read
  before deciding; never auto-refresh and replay). `dashboard delete` is
  **Tier-H** (irreversible).
- **Async exports (`export work-items`, `export worklogs`)**: HTTP `202`
  reports `meta.status: "accepted"` (exit `0`), meaning the job was queued,
  **not** that the file is ready. Do not resubmit duplicates.

## Notifications, user settings, and reminders

```sh recipe
plane-cli notification list --output table
plane-cli notification unread
plane-cli notification default-view-get
plane-cli notification preference-get
plane-cli user settings
plane-cli user profile-get
plane-cli reminder get
```

- **Notification response shapes**: `notification list` without pagination
  params returns a plain JSON array `[]`; with paired `cursor` and `per_page`
  (automatically paired when passing `--per-page` or `--all --max-pages 1..10`)
  it returns a standard v1 paginated envelope (`results`, `next_page_results`).
- **No-body actions**: `notification mark-read`, `mark-unread`, `archive`,
  `mark-all-read`, and `default-view-reset` take no JSON body (do not pass
  `--body-file`).
- Do not treat `user settings`, `user profile-get`, or
  `notification preference-get` as pure health probes; the server may lazily
  initialize default preference rows on first read.

## Automations, recurrence, and webhooks (admin / Tier-H)

```sh recipe
plane-cli automation list --output table
plane-cli recurrence list
plane-cli webhook list --output table
```

- `webhook create|update|delete|regenerate-secret` and
  `automation create|update|delete` are all **Tier-H**.
- Create webhooks with `is_active: false` and automations with `enabled: false`
  during testing so no external callbacks or unintended loops fire.
- `webhook regenerate-secret` immediately invalidates the previous signing
  secret (**irreversible**); handle one-time secret stdout safely and never log
  it. `webhook` collection routes only allow `GET`/`POST` and detail routes
  only allow `GET`/`PATCH`/`DELETE` (invalid verbs return `405`).

Next: [guardrails and recovery](guardrails-recovery.md).
