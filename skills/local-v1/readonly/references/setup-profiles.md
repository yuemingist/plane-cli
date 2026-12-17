# Setup, profiles, doctor, and skill management (read-only)

Applies to CLI `@CLI_VERSION@` (API v1 read-only). Local discovery (`version`,
`commands`, `schema`, `profile`, `skill`) requires neither credentials nor
network access.

## Nonsecret daily profiles

`profiles.json` (permissions `0700`/`0600`) stores only target metadata:
`environment`, `base_url`, `api_version` (`v1`), `workspace`, `project`,
`role`, `mode` (`read-only`), and `prod_approved`. Never write tokens into
`profiles.json`, argv, fixtures, or chat. Inject `PLANE_CLI_API_KEY` via the
runtime environment only. Set `PLANE_CLI_CONFIG_DIR` or
`PLANE_CLI_PROFILE_FILE` to isolate test environments.

```sh recipe
plane-cli profile set dev-ro --base-url "$BASE_URL" --workspace "$WORKSPACE" --project "$PROJECT" --role qa --mode read-only --default
plane-cli profile list --output table
plane-cli profile show dev-ro
plane-cli profile use dev-ro
```

- **Read-only lock**: this locked build supports only `read-only` profiles; any
  attempt to configure a write mode or invoke a disabled operation exits `7`
  with zero network requests.
- **Role and target lock**: `--role` validates against eight roles
  (`owner`, `pm`, `product`, `tech`, `fe`, `be`, `qa`, `ops`). Any mismatch
  between CLI flags, `PLANE_CLI_*` env vars, and the active profile fails
  locally with exit `1` before any network call.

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

This binary embeds its exact matching read-only skill and computes per-file
SHA-256 digests dynamically from build metadata (`version`, `commit`, `mode`).

```sh recipe
plane-cli skill show
plane-cli skill show --reference reading-data
```

Inspect `plane-cli schema skill export` and `plane-cli schema skill install`
for exact directory installation options, dry-run previews, and manifest
integrity rules. Never auto-overwrite unmanaged skill directories.

## Exit codes and `error.recovery`

Every error prints JSON to `stderr` (`stdout` stays empty) with `error.code`,
`error.message`, and bounded actionable `error.recovery`:

- `0`: completed
- `1`: config/profile/role mismatch or prod plaintext HTTP block
- `2`: invalid arguments or schema error
- `3`: missing `PLANE_CLI_API_KEY`, expired/revoked token (`401`), or `403`
- `4`: network refused (check dev server or SSH tunnel) or timeout
- `5`: API `404`/`5xx`, invalid response, or cross-project mismatch intercepted
- `7`: unavailable operation, write attempt, or disallowed API generation
- `130`: interrupted

Next: [reading data](reading-data.md).
