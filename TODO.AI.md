# TODO.AI

## Resolved dependency order

1. Foundation and repository rules (PARTS 0–5)
2. Runtime, server, data, API, and security (PARTS 6–15)
3. Server-rendered UI, notifications, and operational features (PARTS 16–24)
4. Build, container, CI/CD, and verification (PARTS 25–28)
5. Documentation, translations, client, and final compliance checks (PARTS 29–33)

## Remaining implementation work

- [ ] Reconcile root files, directory structure, license notices, project memory, and project identity with PARTS 0–5.
- [ ] Implement and verify PART 5's canonical top-level YAML sections, full in-place legacy-key mapping, configuration precedence, validation, storage, reload, and OS paths against PARTS 4–6 and 12. Keep operator drop-ins intact; never split settings into generated area files.
- [ ] Verify server and client binaries, commands, runtime paths, privilege behavior, and platform coverage against PARTS 7–8 and 32.
- [ ] Verify caching, database schema, migrations, security, authentication, rate limits, logging, and secret handling against PARTS 9–11.
- [ ] Verify health, versioning, route inventory, REST, GraphQL, MCP, OpenAPI, and protocol behavior against PARTS 13–14; add the required committed generated OpenAPI and GraphQL snapshots, generators, and route/schema drift checks.
- [ ] Verify TLS, certificates, and certificate renewal behavior against PART 15.
- [ ] Verify every public server page, template, route, static asset, accessibility behavior, and browser interaction against PART 16 and IDEA.md.
- [ ] Verify notifications, scheduler, GeoIP, metrics, backup/restore, updater, privilege escalation, and service integration against PARTS 17–24.
- [ ] Verify Makefile, Dockerfiles, Compose files, rootfs, and all required platform builds against PARTS 25–26.
- [ ] Verify every required CI/CD provider workflow and security/release gate against PART 27.
- [ ] Verify unit, integration, Incus, browser E2E, and coverage requirements against PART 28.
- [ ] Bring README, ReadTheDocs pages, OpenAPI/GraphQL documentation, and public server documentation into alignment with current behavior under PART 29.
- [ ] Verify locale completeness, translation parity, and accessibility requirements against PART 30.
- [ ] Verify Tor and I2P behavior and their operator-facing docs against PART 31.
- [ ] Verify IDEA.md product claims and routes against implementation and complete PART 33 alignment checks.
- [ ] Run the complete prescribed validation matrix, fix all failures, remove generated checkout artifacts, and verify a clean main-branch commit with successful CI.
