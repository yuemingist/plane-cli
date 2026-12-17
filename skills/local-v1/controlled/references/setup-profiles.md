# Setup, profiles, doctor, and skill management

Applies to CLI `@CLI_VERSION@` (API v1 only). Local discovery (`version`,
`commands`, `schema`, `profile`, `skill`) requires neither credentials nor
network access.

## Nonsecret daily profiles

`profiles.json` (permissions `0700`/`0600`) stores only target metadata:
`environment`, `base_url`, `api_version` (`v1`), `workspace`, `project`,
`role`, `mode`, and `prod_approved`. Never write tokens into `profiles.json`,
argv, fixtures, or chat. Inject `PLANE_CLI_API_KEY` via the runtime environment
only. Set `PLANE_CLI_CONFIG_DIR` or `PLANE_CLI_PROFILE_FILE` to isolate tests.

```sh recipe
plane-cli profile set dev-pm --base-url "$BASE_URL" --workspace "$WORKSPACE" --project "$PROJECT" --role pm --mode controlled-write --default
plane-cli profile list --output table
plane-cli profile show dev-pm
plane-cli profile use dev-pm
```

- **Default `read-only` safety**: omitting `--mode` sets `read-only`, which
  blocks all writes locally with exit `7`. Use `controlled-write` only when
  mutations are authorized on this profile.
- **Role and target lock**: `--role` validates against eight roles
  (`owner`, `pm`, `product`, `tech`, `fe`, `be`, `qa`, `ops`). Any mismatch
  between CLI flags, `PLANE_CLI_*` env vars, and the selected profile fails
  locally with exit `1` before any request is sent.
- **Removing a profile**: `plane-cli profile remove <name> --yes` deletes only
  the profile entry (missing `--yes` exits `2`); it never removes the binary or
  environment variables.

## Self-hosted production transport rule

`*.plane.so` and `--environment cloud` are permanently rejected (exit `1`).
Self-hosted production targets require explicit `--environment prod --allow-prod`
and persist `prod_approved: true`.

Plaintext `http://` to any **non-loopback** production host is rejected with
exit `1` to prevent transmitting `X-Api-Key` unencrypted over public networks.
Use either:
1. An `https://` production URL, or
2. An approved local SSH port-forward tunnel bound to loopback
   (`http://127.0.0.1:<port>`):

```sh manual
ssh -N -L 127.0.0.1:18080:127.0.0.1:80 user@your-plane-host
plane-cli profile set prod-ro --environment prod --allow-prod --base-url http://127.0.0.1:18080 --workspace "$WORKSPACE" --project "$PROJECT" --role owner --mode read-only
```

## Health checks with `profile doctor`

`plane-cli profile doctor` runs **offline by default** (zero network calls) and
returns structured `checks[]` (`binary_and_mode`, `profile_and_transport`,
`credentials_and_audit`, `skill_sync`). Pass `--online` to run at most two
read-only checks (`GET /api/v1/users/me/` and `project get --id <project>`, no
retries; note authenticated `GET` updates server `last_used`).

```sh recipe
plane-cli profile doctor
plane-cli profile doctor --online
```

Never rely on `credentials_and_audit` alone to claim server reachability; use
`--online` when verifying live connectivity, tunnel health, and membership.

## Bundled skill management (`plane-cli skill`)

This binary embeds its exact matching skill and computes per-file SHA-256
digests dynamically from build metadata (`version`, `commit`, `mode`).

```sh recipe
plane-cli skill show
plane-cli skill show --reference work-items
```

For explicit installation or export (never auto-installed or auto-overwritten):

```sh manual
plane-cli skill export --dir "$HOME/plane-cli-skill-export"
plane-cli skill install --skills-dir "$HOME/.agents/skills" --dry-run
plane-cli skill install --skills-dir "$HOME/.agents/skills" --yes
plane-cli skill install --skills-dir "$HOME/.agents/skills" --overwrite --yes
```

- `skill install` writes strictly into `<skills-dir>/plane-cli/`, rejects
  symlinks and unmanaged directories, and skips idempotently when the installed
  `skill-metadata.json` digest already matches.
- Use `plane-cli profile doctor` or compare `skill-metadata.json` against
  `plane-cli version` after every binary upgrade.

## Exit codes and `error.recovery`

Every error prints JSON to `stderr` (`stdout` stays empty) with `error.code`,
`error.message`, and bounded actionable `error.recovery`:

- `0`: completed or accepted (`202` async jobs are not yet finished)
- `1`: config/profile/role mismatch, prod plaintext HTTP block, concurrency
  conflict (`updated_at` changed)
- `2`: invalid args/schema, `--body-file` mutex conflict, missing `--yes`
- `3`: missing `PLANE_CLI_API_KEY`, expired/revoked token (`401`), or `403`
- `4`: network refused (check dev server or SSH tunnel) or timeout
- `5`: API `404`/`5xx`, invalid response, or cross-project mismatch intercepted
- `6`: partial bulk failure (`bulk-copy`/`bulk-transfer`) or delivery error
  after remote change
- `7`: read-only mode, disallowed API generation, Tier-0 ban, or missing
  `--allow-high-impact`
- `130`: interrupted

Next: [work items](work-items.md) or [guardrails and recovery](guardrails-recovery.md).
