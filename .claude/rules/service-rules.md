# Service Rules (PART 23, 24)

⚠️ **These rules are NON-NEGOTIABLE. Violations are bugs.** ⚠️

## CRITICAL - NEVER DO

- Never perform privileged actions without the specified caller detection,
  authorization, confirmation, and escalation boundaries.
- Never assume a single OS, distribution, service manager, or privilege tool.
- Never execute service lifecycle actions against the host during tests.
- Never install or generate a service definition that omits least privilege,
  safe paths, correct binary identity, or required signal behavior.

## CRITICAL - ALWAYS DO

- Follow each OS's exact escalation detection and command rules. A user-level
  service remains the default where specified; system-level operations require
  the prescribed privileges.
- Implement service install, uninstall, disable, status, help, and update
  integration consistently with the binary's command and exit-code contracts.
- Provide the required platform service templates and preserve their
  ownership, permissions, restart, shutdown, and logging behavior.
- Test service lifecycle behavior only in the specified isolated OS
  environment. Keep scripts and operator documentation synchronized with
  shipped templates and commands.

## Key rules

- PART 23 governs privilege escalation, service identity, and installation,
  removal, and disable operations.
- PART 24 governs built-in service support and platform-specific templates.

For current authoritative details, read AI.md PART 23, 24 before implementation.
