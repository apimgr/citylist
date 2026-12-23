# Makefile Rules (PART 25)

⚠️ **These rules are NON-NEGOTIABLE. Violations are bugs.** ⚠️

## CRITICAL - NEVER DO

- Never add targets beyond `build`, `test`, `release`, `docker`, `clean`, and
  `help`; never add `all` or change the default away from `help`.
- Never run Go tools on the host, publish from local targets, or make CI invoke
  Makefile targets as its build/test contract.
- Never write builds, caches, tests, or runtime artifacts into the checkout or
  copy/symlink binaries outside the explicitly allowed release/test flows.
- Never substitute guessed project variables, target names, or release files.

## CRITICAL - ALWAYS DO

- Document all six targets in `help`; use absolute project paths and Docker
  for all local Go toolchain operations.
- Build debug and release artifacts for all eight required platform targets
  with the specified names, flags, and metadata. Keep outputs under the
  project-scoped temp root in `go/bin/` and `go/release/`.
- Make `test` run the prescribed gates, vulnerability checks, unit/coverage
  suite, and basic binary checks. Follow the exact sequence and fail on errors.
- Keep version precedence, optional site file, Docker build behavior, release
  metadata, and cleanup rules as specified by PART 25.
- Keep Makefile commands and documentation synchronized; CI uses explicit
  equivalent commands with required environment variables.

## Key rules

- PART 25 defines the target set, version inputs, build matrix, toolchain,
  output locations, release artifacts, and test gate.
- `make docker` builds locally and never pushes; publishing belongs to CI.

For current authoritative details, read AI.md PART 25 before implementation.
