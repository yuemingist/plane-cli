# Cycles, modules, milestones, estimates, intake, stickies, and files

Applies to CLI `@CLI_VERSION@` (API v1). Inspect exact body constraints offline
with `plane-cli schema <command>` before writing.

## Cycles and modules

```sh recipe
plane-cli cycle list --output table
plane-cli cycle list --cycle-view current
plane-cli cycle list-work-items --id "$CYCLE" --output table
plane-cli cycle create --name Sprint1 --start-date 2026-12-01 --end-date 2026-12-14 --dry-run
plane-cli module list --output table
plane-cli module list-work-items --id "$MODULE" --output table
plane-cli module create --name CoreModule --start-date 2026-12-01 --target-date 2026-12-31 --dry-run
```

- **`cycle list --cycle-view current`**: returns a plain JSON array and is
  **not paginated** (do not pass `--all`).
- **Shortcut flags**:
  - `cycle create/update`: `--name`, `--description`, `--start-date`,
    `--end-date`, `--owned-by`, `--timezone`, `--external-id`,
    `--external-source`. `cycle add-work-items`: `--issues <uuid,...>`.
    `cycle transfer-work-items`: `--new-cycle-id <uuid>` (**Tier-H**).
  - `module create/update`: `--name`, `--description`, `--status`,
    `--start-date`, `--target-date`, `--lead`, `--members <uuid,...>`,
    `--external-id`, `--external-source`. `module add-work-items`:
    `--issues <uuid,...>`.
- **Module member preservation**: omitting `--members` leaves existing module
  members intact; to clear all members, pass `{"members":[]}` via `--body-file`.
  Newer backends return `id`, `project`, and `updated_at` on `module update`;
  the CLI stays compatible with older backends that omit `id`.
- **Archive & delete boundaries**: `cycle archive`, `module archive`, and
  `cycle transfer-work-items` are **Tier-H** (reversible via `cycle unarchive`,
  `module unarchive`, or reverse transfer, but still require explicit approval
  and `--allow-high-impact --yes`). `cycle delete` and `module delete` are
  **Tier-0 permanently disabled** (exit `7`).

## Milestones and estimates

```sh recipe
plane-cli milestone list --output table
plane-cli milestone create --title BetaRelease --target-date 2026-12-31 --dry-run
plane-cli work-item set-milestone --work-item "$ITEM" --milestone-id "$MILESTONE" --dry-run
plane-cli estimate get
plane-cli estimate point list --estimate "$ESTIMATE"
```

- `milestone create/update` supports `--title`, `--target-date`,
  `--external-id`, `--external-source`. `milestone delete` is **Tier-H**
  (irreversible).
- To detach a work item from its milestone, pass `{"milestone_id":null}` via
  `--body-file` on `work-item set-milestone`.
- `estimate delete` and `estimate point delete` are **Tier-0 permanently
  disabled** (exit `7`).

## Intake, stickies, and attachments

```sh recipe
plane-cli intake list --output table
plane-cli sticky list --output table
plane-cli sticky create --name QuickNote --description-html "<p>Note</p>" --dry-run
plane-cli attachment list --work-item "$ITEM" --output table
```

- `intake delete` and `sticky delete` are **Tier-H** (irreversible; deleting an
  intake entry also soft-deletes its linked work item on the server).
- **Attachment upload loop** (three explicit steps; never send `X-Api-Key` to
  the presigned storage target):
  1. `plane-cli attachment create-upload --work-item "$ITEM" --body-file meta.json --secret-output-file upload.json --yes`
  2. `plane-cli attachment upload-file --body-file upload.json --file ./artifact.txt --yes`
  3. `plane-cli attachment confirm-upload --work-item "$ITEM" --id "$ASSET" --yes`
- Treat `create-upload` output as sensitive (signed URL/fields); use
  `--secret-output-file` (`0600`) and never echo signed payloads into logs or
  chat. `attachment delete` and `user-asset delete` are **Tier-H**
  (irreversible).

Next: [governance and views](governance-views.md).
