# Frontend Rules (PART 16)

⚠️ **These rules are NON-NEGOTIABLE. Violations are bugs.** ⚠️

## CRITICAL - NEVER DO

- Never move core application behavior to client-only rendering or require
  JavaScript for core features.
- Never put page-specific logic in `static/js/app.js` unless every page needs
  it. Never add JavaScript features without the corresponding IDEA.md row.
- Never let JavaScript read or write consent, theme, language, or banner-state
  cookies; decide tracking; fetch translation files; or build markup using
  `innerHTML`, `insertAdjacentHTML`, `document.write`, or HTML strings.
- Never re-fetch content the server can render as a polling loop, or use
  JavaScript where native HTML or CSS provides the behavior.
- Never request geolocation on page load or retain or log device coordinates.
- Never emit inaccessible controls, unbounded page content, placeholder pages,
  or frontend API descriptions that contradict the server.

## CRITICAL - ALWAYS DO

- Render pages and core content on the server. Keep navigation, forms, search,
  results, and preferences usable with JavaScript disabled.
- Keep page behavior in one scoped file under `static/js/pages/`; component
  behavior belongs under `static/js/components/`. Load each scoped file only
  from its owning page/component template. `static/js/app.js` is limited to
  PART 16's shared closed list.
- Clone inert `<template>` elements for dynamic result markup and assign
  untrusted values with `textContent`. Render translations in templates or
  pass them in `data-*` attributes.
- Keep consent, theme, language, and dismissal forms as ordinary server-handled
  POSTs; optional enhancements submit the same form and let the server set
  cookies.
- Use responsive, accessible layouts, semantic HTML, keyboard support,
  localized text, shared theme tokens, and the specified component catalog.
- If IDEA.md declares `uses_geolocation: true`, request a one-shot position
  only after a user action, use it for that lookup, redact it from logs, and
  disclose collection and purpose on the privacy page. The Permissions-Policy
  enables declared features for `(self)` and disables undeclared features.
- Keep scoped JavaScript within its 300 nonblank, noncomment line budget and
  `app.js` within its shared and total budgets. Keep regression tests for
  server-rendered fallbacks, script loading, API-base selection, safe DOM
  updates, privacy logging, and accessibility.
- Follow service-worker registration, update, and stale-worker test behavior
  specified by PART 16.

## Key rules

- PART 16 governs all server-rendered pages, templates, assets, and browser
  interactions. PART 30 governs localization and accessibility.
- IDEA.md declares product-specific JavaScript features; it does not weaken
  the JavaScript closed list or the no-JavaScript baseline.

For current authoritative details, read AI.md PART 16, 30 before implementation.
