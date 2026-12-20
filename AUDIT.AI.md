# Project Audit

Started: 2026-12-20

## Pass 1: Security
- [x] Token migration: legacy integer keys were rebuilt and exposed; retained internal keys and added UUIDv7 public IDs.
- [x] Token scope: schema and linked-token creation did not store or return scopes; added read/read-write/global handling and primary-scope backfill.

## Pass 2: Code Quality
- [x] Database migration: the old token-table rebuild dropped the legacy table; removed the destructive migration.

## Pass 3: Logic
- [x] Schema startup: unique indexes ran before added columns and data migration was interleaved; enforced four phases.
- [x] Public token IDs: CRUD, CLI revoke, and key rotation used internal IDs on legacy databases; switched to the public ID column.
- [x] TLS: no test asserted hybrid group negotiation and classical fallback; added a listener test.

## Pass 4: Documentation
- [x] API and CLI docs omitted token scope and legacy key behavior; updated both.

## Pass 5: Spec Compliance
- [x] PWA lifecycle: no browser test checked cleanup of a leftover worker and caches in an ordinary tab; added the E2E case.
- [x] Token presentation: web and API token records omitted scope; added scope to creation, list, and object output.

## Pass 6: Code Flow Trace
- [x] Legacy token flow: server CRUD, maintenance revocation, and secret rotation now resolve the public ID column after schema migration.

## Completed
- Database schema migration, token scope and ID behavior, service worker cleanup coverage, TLS negotiation coverage, and paired docs updated.
