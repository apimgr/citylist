# API Rules (PART 13, 14, 15)

⚠️ **These rules are NON-NEGOTIABLE. Violations are bugs.** ⚠️

## CRITICAL - NEVER DO

- Never create legacy aliases, redirects, compatibility layers, or unversioned
  API routes unless PART 14 explicitly lists them.
- Never let route tables, handlers, OpenAPI, GraphQL, frontend behavior, or
  docs disagree about paths, methods, schemas, status codes, or errors.
- Never add write operations or authentication flows outside the project
  contract. GraphQL is query-only.
- Never weaken TLS, certificate validation, secure-cookie, or health/version
  behavior; never expose private deployment or secret data in public health.

## CRITICAL - ALWAYS DO

- Use `/api/{api_version}/` for versioned APIs and honor the exact route
  pairing, method, content-negotiation, response-envelope, validation, and
  error contracts.
- Keep the public health/version response to the documented operational-safe
  fields. Version, commit, build date, uptime, and mode follow their specified
  format and visibility.
- Keep API route inventories and OpenAPI/GraphQL schemas synchronized with
  handlers and tests. Frontend pages and APIs expose the same user-facing data;
  system-only routes remain API-only as specified.
- Apply the PART 15 TLS and ACME contracts, supported challenges, certificate
  ownership, renewal, and failure behavior.
- Verify request and response behavior against the contract in isolated tests.

## Key rules

- PART 13 defines health and versioning.
- PART 14 defines routing, API versions, compatibility, response formats,
  content negotiation, and API schema synchronization.
- PART 15 defines SSL/TLS and Let's Encrypt support.

For current authoritative details, read AI.md PART 13, 14, 15 before implementation.
