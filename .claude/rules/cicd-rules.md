# CI/CD Rules (PART 27)

⚠️ **These rules are NON-NEGOTIABLE. Violations are bugs.** ⚠️

## CRITICAL - NEVER DO

- Never make CI depend on the local Makefile contract or expose secrets to
  untrusted/fork code.
- Never use mutable, unverified third-party workflow actions or grant jobs
  broader permissions than required.
- Never build, publish, tag, or release on an event not allowed by PART 27, or
  skip required security and quality gates.
- Never claim push or release completion without inspecting the provider's
  resulting CI run and resolving failures.

## CRITICAL - ALWAYS DO

- Maintain every provider configuration required by PART 27, including
  GitHub Actions, GitLab CI, Gitea Actions, Forgejo Actions, and Jenkins, with
  equivalent build, test, security, release, and image workflows.
- Use explicit commands and inline environment variables in CI; build the
  binaries and artifacts that exist in the repository.
- Pin and verify dependencies/actions according to the current CI conventions;
  use least-privilege permissions and safe event handling.
- Keep workflow variables, release channels, artifact names, checksums,
  permissions, and documentation aligned across supported providers.
- Run syntax and workflow validation through the prescribed checks. After a
  push, inspect provider CI and fix failures before reporting completion.

## Key rules

- PART 27 defines provider workflows, events, jobs, secrets, release flows,
  container publishing, and required gates.
- Local Makefile targets are for development; CI expresses its own equivalent
  commands and owns publishing.

For current authoritative details, read AI.md PART 27 before implementation.
