# Testing, Documentation, and Accessibility Rules (PART 28, 29, 30)

⚠️ **These rules are NON-NEGOTIABLE. Violations are bugs.** ⚠️

## CRITICAL - NEVER DO

- Never run Go builds, tests, or binaries on the host. Never put runtime or test
  data in the repository or use production/development Compose files for
  automated tests.
- Never run project validation outside the prescribed isolated environment and
  session gate. Never claim a check passed without its actual output.
- Never leave user-visible strings untranslated, locale key sets divergent, or
  accessibility requirements unaddressed.
- Never use exploratory browser runs as a deterministic test gate.

## CRITICAL - ALWAYS DO

- Keep runtime data, test output, and failure artifacts in the project-scoped
  OS temp directory. Keep automated tests hermetic and offline; clean only
  resources created for that run.
- Run `make test` through the configured gate for unit, route, and basic binary
  checks. Run the Docker-wrapped E2E suite on demand after major frontend work,
  before release, or for beta testing; E2E is not a commit or CI gate.
- Cover project features from IDEA.md with named E2E scenarios. Check server
  rendering, content negotiation, scoped frontend behavior, static assets,
  console errors, responsive layouts, themes, forms, and language switching.
- Keep ReadTheDocs pages, navigation, and examples aligned with implemented
  routes and features.
- Translate every human-readable string. Keep locale keys in parity with
  `en.json`, use named interpolation and proper plural categories, and ensure
  templates and server responses use translation keys. JavaScript does not
  load locale files; it uses server-rendered text or translated `data-*` text.
- Meet WCAG 2.1 AA: semantic landmarks, skip links, associated form labels,
  keyboard operation, visible focus, live-region announcements, sufficient
  contrast, and touch targets. Include automated accessibility assertions and
  perform the prescribed manual checks.

## Key rules

- PART 28 governs isolation, test tiers, E2E, coverage, and verification.
- PART 29 governs ReadTheDocs files and synchronization.
- PART 30 governs i18n, locale parity, RTL, accessibility, and a11y tests.

For current authoritative details, read AI.md PART 28, 29, 30 before implementation.
