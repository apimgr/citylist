# Configuration Rules (PART 5, 6, 12)

⚠️ **These rules are NON-NEGOTIABLE. Violations are bugs.** ⚠️

## CRITICAL - NEVER DO

- Never add undocumented configuration keys, move keys between namespaces,
  silently change defaults, or use environment variables as an alternate
  runtime configuration system.
- Never store secrets in ordinary configuration or logs.
- Never use `strconv.ParseBool`; use the specified config boolean parser and
  validate request booleans.
- Never treat development as debug, enable debug endpoints from config, or
  disable security controls because debug is active.
- Never discard a last-good configuration or stop startup for a recoverable
  invalid value or unparseable replacement file.

## CRITICAL - ALWAYS DO

- Use the exact file formats, paths, schemas, defaults, precedence, and
  validation rules in AI.md. Keep configuration file-only and support the
  specified directory files, secrets file, path normalization, and hot reload.
- Resolve mode as `--mode`, `MODE`, `server.mode`, then production. Resolve
  debug as `--debug`, non-empty `DEBUG`, debug-mode default, then false; an
  explicit debug value wins.
- Apply maintenance and critical-error behavior with the specified safe
  degradation and operator guidance.
- At system startup, allow only the documented DNS TSIG key-file path in the
  narrow pre-drop read; parse the read-only key file in the root phase and
  apply its values during full configuration load.
- Keep port selection, server listeners, and reverse-proxy handling within
  PART 12's fixed rules. Do not invent fallback ports or configuration knobs.
- Update examples and reference docs when a config contract changes.

## Key rules

- PART 5 defines config storage, file precedence, parsing, validation, paths,
  ports, and environment-variable scope.
- PART 6 defines mode/debug semantics and debug-only endpoints.
- PART 12 defines server configuration layout, defaults, listeners, and reload.

For current authoritative details, read AI.md PART 5, 6, 12 before implementation.
