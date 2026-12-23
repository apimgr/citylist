# Project Structure Rules (PART 2, 3, 4)

⚠️ **These rules are NON-NEGOTIABLE. Violations are bugs.** ⚠️

## CRITICAL - NEVER DO

- Never alter the required project license, attribution, identity, or product
  scope by assumption.
- Never put runtime state, secrets, caches, test output, or build artifacts in
  the checkout.
- Never guess identity variables or platform paths. Resolve project variables
  from IDEA.md first, then repository remote, then path.
- Never embed security databases or other mutable external data in the binary.

## CRITICAL - ALWAYS DO

- Keep the project profile, directory structure, required files, naming,
  `.gitignore`, and `.dockerignore` aligned with PART 3.
- Use uppercase Markdown filenames for root and `.github/` project files;
  use lowercase `.md` names with words joined by hyphens under `docs/` and
  `.claude/`.
- Preserve MIT project licensing and required third-party attribution in
  LICENSE.md and distributed artifacts.
- Resolve config, data, cache, state, log, and privileged paths using PART 4;
  use private permissions for sensitive per-user state.
- Put runtime/test/build output under the project-scoped OS temp root, with
  disposable run artifacts under `runs/`.
- Keep embedded templates/static assets in the prescribed source layout and
  keep data provenance and licensing documented.

## Key rules

- PART 2 governs project and embedded dependency license records.
- PART 3 defines variables, identity resolution, structure, required files,
  and platform support. IDEA.md values take priority over path inference.
- PART 4 defines OS-specific paths and runtime directory use.

For current authoritative details, read AI.md PART 2, 3, 4 before implementation.
