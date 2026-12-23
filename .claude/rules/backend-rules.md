# Backend and Security Rules (PART 9, 10, 11, 31)

⚠️ **These rules are NON-NEGOTIABLE. Violations are bugs.** ⚠️

## CRITICAL - NEVER DO

- Never expose secrets, private data, internal paths, or useful enumeration
  signals in public responses, including debug responses.
- Never log raw credentials, tokens, sensitive query values, or private data.
- Never skip input validation, parameterized queries, output sanitization,
  authorization, rate limits, or other required defense-in-depth layers.
- Never add external runtime services beyond documented optional overlay
  daemons, or enable Tor/I2P behavior contrary to PART 31.

## CRITICAL - ALWAYS DO

- Keep public endpoints safe for unauthenticated callers. Expose the public
  operational fields specified by PART 11 and keep detailed diagnostics
  debug-only; stack traces never appear in HTTP responses.
- Validate and bound input, queries, response sizes, and resource use. Use
  parameterized database access and escape rendered output.
- Redact sensitive query parameters in every URL-bearing report, log, and
  error context. Treat precise device coordinates as private: if IDEA declares
  geolocation, send them for the requested lookup only and never retain or log
  them. The privacy page must disclose the data and purpose.
- Emit the required security headers on every response. Build
  `Permissions-Policy` from the fixed feature sets and IDEA `uses_*` flags;
  declared features are `(self)`, undeclared features remain disabled.
- Use the specified error handling, caching, database, and audit-log patterns.
  Keep audit logs machine-readable and logs free of control characters and
  terminal decoration.
- Keep Tor and I2P optional at runtime and follow PART 31's detection,
  configuration, security, and exposure rules.

## Key rules

- PART 9 covers errors and caching; PART 10 covers persistence; PART 11 is the
  security, headers, privacy, and logging authority; PART 31 covers Tor/I2P.
- A public API is read-only unless IDEA and the applicable API contract define
  a specific write operation.

For current authoritative details, read AI.md PART 9, 10, 11, 31 before implementation.
