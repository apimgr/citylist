# Docker Rules (PART 26)

⚠️ **These rules are NON-NEGOTIABLE. Violations are bugs.** ⚠️

## CRITICAL - NEVER DO

- Never place Dockerfiles or Compose files at the repository root.
- Never use production or development Compose files for AI-driven automated
  tests; never put runtime mounts, secrets, or test state in the checkout.
- Never run the app as root when the specified unprivileged runtime applies.
- Never publish or push an image from local development commands.

## CRITICAL - ALWAYS DO

- Keep Docker definitions under `docker/` and satisfy the required base image,
  multi-stage build, static binary, metadata, entrypoint, and signal contracts.
- Keep production, development, and test Compose variants separate and follow
  each variant's exact volumes, environment defaults, health checks, network,
  and privilege rules.
- For automated tests, use only the permitted test Compose workflow and mount
  artifacts/runtime state from the project-scoped OS temp root.
- Keep paths, tags, architectures, registry configuration, labels, and
  operator docs synchronized with the actual Docker files.

## Key rules

- PART 26 defines Dockerfile and Compose layout, image construction, runtime
  security, volume paths, tags, and AI testing restrictions.
- CI owns image publishing; local Docker targets only build locally.

For current authoritative details, read AI.md PART 26 before implementation.
