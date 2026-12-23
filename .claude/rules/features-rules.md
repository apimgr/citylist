# Feature Service Rules (PART 17-22)

⚠️ **These rules are NON-NEGOTIABLE. Violations are bugs.** ⚠️

## CRITICAL - NEVER DO

- Never use external schedulers or undocumented external services.
- Never send email, notifications, or external requests unless the exact
  configuration enables them; never silently suppress required failures.
- Never let GeoIP become the sole access-control signal or expose visitor
  location beyond its stated purpose and privacy contract.
- Never collect more metrics than declared, include sensitive values in metric
  labels, or expose backup/update data outside the defined interfaces.
- Never use update artifacts without checksum/signature verification or leave
  partial update state that can replace the working binary.

## CRITICAL - ALWAYS DO

- Implement each required capability with its specified disabled/enabled
  defaults, config, API/CLI/UI, retention, bounds, failure behavior, and
  documentation.
- Use the built-in scheduler only; make tasks bounded, panic-safe, persistent
  where specified, and follow retry and shutdown rules.
- Use canonical GeoIP data sources, licensing and attribution; treat country
  restrictions as operator-defined content/access rules, not automatic policy.
- Keep metrics names and labels stable and low-cardinality; obey endpoint
  access controls and configured collection scope.
- Encrypt and verify backups, validate restores before replacing live data,
  and follow the exact authorization and rollback contracts.
- For updates, honor channel/defer semantics, verify checksums, stage safely,
  preserve rollback, and coordinate service-aware restarts.

## Key rules

- PART 17: email, notifications, and WebUI messages.
- PART 18: built-in scheduler and task lifecycle.
- PART 19: GeoIP data, restrictions, provenance, and licensing.
- PART 20: metrics and endpoint semantics.
- PART 21: backup and restore.
- PART 22: update commands and self-update.

For current authoritative details, read AI.md PART 17, 18, 19, 20, 21, 22 before implementation.
