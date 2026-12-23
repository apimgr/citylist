# AI Assistant Rules (PART 0, 1, 33)

⚠️ **These rules are NON-NEGOTIABLE. Violations are bugs.** ⚠️

## CRITICAL - NEVER DO

- Never modify AI.md; it is the read-only implementation authority. Never
  guess product behavior, skip a relevant PART, or rationalize code that
  conflicts with the spec.
- Never leave stubs, TODO/FIXME/HACK placeholders, partial implementations, or
  issues only in chat.
- Never change security posture to reduce friction or run Go builds/tests or
  binaries directly on the host.
- Never invent IDEA variables, product behavior, or project identity.

## CRITICAL - ALWAYS DO

- Before work, read the relevant current AI.md PART and inspect applicable
  project instructions and IDEA.md. Search for existing implementations.
- Before each topic change, inventory its names, synonyms, paths, limits, and
  rule wording across code, tests, docs, config, i18n, templates, examples,
  CI, Makefiles, and rule files; read every hit and account for it afterward.
- Preserve user changes. Implement the full specified behavior, update paired
  docs and translations, and verify with the prescribed project gates.
- If AI.md appears wrong, flag the issue for template review; do not edit it.
  Record deviations only when explicitly approved and in the specified file.
- Keep TODO.AI.md limited to unfinished work; remove each completed item in
  the same change that completes it. Keep human-owned TODO.md items and mark
  matching work complete in place. Follow project temp, security, and commit
  rules.
- Keep each `.claude/rules/*.md` summary current with its assigned PARTs,
  required sections, and maximum 200 lines. Regenerate after AI.md changes.

## Key rules

- PART 0 defines workflow, rule-file format, project files, documentation,
  verification, and tracking. PART 1 defines architecture, security, and
  implementation constraints. PART 33 defines IDEA.md's required structure
  and alignment rules.
- IDEA.md defines product behavior and variables; it never overrides AI.md.
- Ask only about material behavior or data when the current specs do not
  answer it. Resolve ordinary implementation details from AI.md patterns.

For current authoritative details, read AI.md PART 0, 1, 33 before implementation.
