# Types, epics, workflows, custom properties, search, views, and pages

Applies to CLI `@CLI_VERSION@` (API v1). Always run `plane-cli schema <cmd>`
for exact JSON body structures before mutating governance resources.

## Work-item types, epics, workflows, and custom properties

```sh recipe
plane-cli work-item-type list --output table
plane-cli epic list --per-page 20 --output table
plane-cli workflow list --output table
plane-cli issue-property list --output table
plane-cli work-item list-property-values --work-item "$ITEM"
plane-cli work-item branch-name --work-item "$ITEM"
plane-cli project overview
plane-cli project get-sla
plane-cli work-item get-sla --work-item "$ITEM"
```

- **Feature gate behavior**: if work-item types are not enabled on the project,
  `issue-property list` legitimately returns HTTP `403` (exit `3`). Do not
  auto-enable project types without explicit authorization.
- **Default type consistency**: when creating a work item without `--type-id`,
  the server resolves the project's default type binding
  (`ProjectIssueType.is_default`). Never pass conflicting `type` and `type_id`
  keys in `--body-file` (rejected with `400` / local exit `2`).
- **Full-replacement PUT warnings (Tier-H)**:
  - `workflow set-transitions` replaces the entire allowed transition matrix.
    Always snapshot with `workflow list-transitions` first.
  - `work-item-type set-states` replaces the entire allowed state set. Always
    snapshot with `work-item-type list-states` first.
  - `workflow enable-rule`, `workflow disable`, `work-item-type mark-default`,
    `work-item-type delete`, `epic delete`, `issue-property delete`, and
    `issue-property unbind` are all **Tier-H** (require `--dry-run`, human
    approval, and `--allow-high-impact --yes`).
- **Custom property values**: `work-item set-property-values` and inline
  `issue_property_values` on `work-item create/update` use `--body-file` with
  at most 100 UUID keys; value types and required bindings are validated by the
  server.

## Search, saved views, and Space published snapshots

```sh recipe
plane-cli search global --search Example
plane-cli search results --search Example --per-page 20
plane-cli saved-view list --output table
plane-cli workspace-view list
```

- **`search results` wire binding**: pass `--search <keyword>`; the CLI binds
  it to wire query key `q` and preserves `q` across `--all --max-pages 1..10`
  cursor pagination.
- **Saved views & public snapshots (Tier-H)**:
  - `saved-view share-set` overwrites the member share list; back up first with
    `saved-view share-get`.
  - `saved-view publish` creates an anonymous, public read-only snapshot anchor
    (`no-store`, immediately revoked by `saved-view unpublish`). Because public
    exposure during publication cannot be undone, `publish` requires explicit
    human approval and `--allow-high-impact --yes`.
  - Read public snapshots with `published-view get-meta --anchor "$ANCHOR"` and
    `published-view list-items --anchor "$ANCHOR" --per-page 20`.

## Read-only pages, wiki, and templates

```sh recipe
plane-cli page list --output table
plane-cli page summary
plane-cli wiki list-collections
plane-cli wiki tree
plane-cli page-template list
plane-cli project-template list
```

- **Strict page access fence**: `page list|get|summary` and
  `wiki list-pages|list-collections|tree` are **read-only**. Page body writes
  are intentionally blocked (`405`), and gated wiki routes may return `404`
  when the feature fence is closed. Never attempt to probe or bypass the gate.
- **Template instantiation (Tier-H, irreversible)**:
  `page-template instantiate` and `project-template instantiate` batch-generate
  pages or full projects with no one-click rollback; preview with `--dry-run`
  and obtain explicit approval before adding `--allow-high-impact --yes`.

Next: [worklogs, reports, and notifications](worklogs-analytics.md).
