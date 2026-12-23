# Binary and Client Rules (PART 7, 8, 32)

⚠️ **These rules are NON-NEGOTIABLE. Violations are bugs.** ⚠️

## CRITICAL - NEVER DO

- Never enable CGO, add an undocumented runtime dependency, or build Go
  binaries on the host.
- Never omit the `citylist-cli` companion, reduce the required OS/architecture
  matrix, or rename the server/client binary identities.
- Never make public lookup APIs writable or add user-account requirements.
- Never expose credentials in output, logs, config, or client runtime state.

## CRITICAL - ALWAYS DO

- Build static binaries with embedded assets, `CGO_ENABLED=0`, required names,
  metadata, linker flags, and all eight platform targets.
- Implement the server's documented startup, signal, flags, command help,
  output streams, exit codes, and actual executable-name display. Follow the
  root startup ordering for DNS TSIG key-file import and privilege dropping.
- Implement the client CLI, commands, HTTP identity, configuration, setup,
  display modes, completion, output, and auto-update contracts in PART 32.
- Keep CLI runtime files in the invoking user's prescribed config/data/cache/
  log directories with private permissions. Keep builds and test outputs in
  the project-scoped temp root.
- Use the prescribed Docker workflow for builds and isolated environments for
  binary checks; keep server and client flags and behavior distinct.

## Key rules

- PART 7 defines static binaries, embedded assets, external data, and build
  requirements.
- PART 8 defines the server binary and CLI contracts.
- PART 32 defines the required companion client and its runtime behavior.

For current authoritative details, read AI.md PART 7, 8, 32 before implementation.
