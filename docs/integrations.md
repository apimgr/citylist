# Integrations

Citylist offers public read-only interfaces for browser applications, scripts, and command-line tools. MCP uses the same Bearer token model as the API and requires a valid owner or operator token.

## HTTP APIs

- REST: `/api/v1` (canonical versioned API root; a trailing slash redirects to it)
- GraphQL: `GET` or `POST /api/graphql` or `/api/v1/server/graphql`
- OpenAPI JSON: `/api/v1/server/swagger` or `/api/swagger`
- Swagger documentation page: `/server/docs/swagger`
- GraphQL query explorer: `/server/docs/graphql`
- Locale catalogs: `/locales/en.json`, `/locales/es.json`, `/locales/fr.json`, `/locales/de.json`, `/locales/it.json`, and `/locales/ar.json`

GraphQL GET requests use `query` and may include JSON-encoded `variables` and `operationName`. GET executes read-only queries only; a request without `query` returns HTTP 422 with `Content-Type: application/graphql-response+json` and a GraphQL `errors` array. The versioned endpoint and alias share this contract. The GraphQL explorer includes a direct endpoint link for clients without JavaScript.

Public API responses are CORS-enabled according to `server.cors.allowed_origins`, `server.cors.allow_credentials`, and `server.cors.max_age`. Defaults permit any origin for this public dataset API; wildcard origins are not returned with credential permission. JSON is the default representation; clients can request plain text with `Accept: text/plain` or use supported `.txt` routes. API details and limits are in the [API reference](api.md).

## MCP clients

The MCP Streamable HTTP endpoint is `POST /api/v1/server/mcp`. The `/api/mcp` and `/mcp` paths are aliases. Use protocol revision `2026-07-28` and send a valid `Authorization: Bearer …` token on every request. Issue a primary token at `POST /api/v1/server/preferences/tokens/primary`, then create one linked token per MCP client at `/server/preferences/tokens`; linked tokens can be revoked independently. A `read` token may call only tools whose MCP annotation sets `readOnlyHint`; `read-write` and `global` tokens may call all tools. A denied tool call returns `403` with `WWW-Authenticate: Bearer error="insufficient_scope"`. Cookies are ignored by MCP.

Configure the MCP client to use the server's origin and provide the protocol headers required by the current transport. The live `/server/help/mcp` page lists the endpoint details, tools, and example connection configuration. Do not put the operator token in an MCP client configuration.

## Browser application

The web application server-renders its pages and consolidates shared browser behavior in the external `/static/js/app.js`; page-specific search enhancements use declared files under `/static/js/pages/`. Pages do not depend on inline scripts. It includes a web app manifest at `/manifest.json` and a service worker at `/sw.js`. The worker precaches version-stamped CSS, JavaScript, the icon, and Swagger UI assets. Same-origin page navigations are network-first; only successful, non-redirected pages marked `X-Offline-Cache: public` are cached under variant-specific synthetic keys using the rendered theme, language, and consent state. Eligible pages expose that opaque variant in a meta tag, and the page tells the worker which variant is active. Pages with owner state or their own forms are not eligible. A request timeout or network failure uses the matching public copy, then a synthesized offline response; subresource failures return HTTP 504. API and protocol requests are not intercepted. Browser fetches time out after 30 seconds. API and event-stream responses carry the public `X-Build` stamp; a changed stamp offers a reload after the active request, with a warning when a form has unsaved edits. When a new worker is ready, the page offers an update prompt and reloads after acceptance.

## Discovery and security metadata

- `/.well-known/llms.txt` and `/llms.txt` publish a plain-text API overview and endpoint list.
- `/.well-known/security.txt` publishes the vulnerability-reporting URL and disclosure metadata.
- `/.well-known/pgp-key.asc` publishes the project's ASCII-armored OpenPGP key when the key exists and `web.security.publish_pgp_key` is enabled.
- `/robots.txt` publishes the configured crawler allow/deny entries.
- `/sitemap.xml` is generated for the registered public HTML pages and excludes paths denied by the crawler rules. When the URL count exceeds `server.seo.sitemap.max_urls`, it becomes a sitemap index with numbered `/sitemap-{n}.xml` child files.
- `/feed.xml` (Atom 1.0) and `/rss.xml` (RSS 2.0) are always available. Citylist has no public per-item pages with creation timestamps, so both feeds currently contain no entries.
- `/server/security/policy` serves the default or configured disclosure policy; `/server/security/thanks` lists opted-in researcher credits.

The sitemap and feeds use absolute URLs resolved for each request. They support `GET` and `HEAD`, set `ETag` and `Last-Modified`, and honor conditional requests. The feeds are not advertised by page links. HTML pages include route-aware robots directives, canonical URLs, OpenGraph and Twitter metadata, JSON-LD, and validated configured verification tags. `server.seo.noindex` also adds the `X-Robots-Tag` response header. `/favicon.ico` serves the configured favicon or embedded SVG fallback; `web.ui.accent` generates a theme-aware `/static/css/accent.css` when configured. The branding logo and social card image are served from same-origin routes so clearnet image hosts are not embedded into onion pages.

Branding images accept an HTTPS URL, a supported `data:` URI, or a file name from the private `{config_dir}/assets/` directory. Local image files are limited to 2 MiB; data URIs are limited to 256 KiB. Remote HTTPS images are fetched with a 10 MiB cap, a 30-second timeout, redirect validation, and private-network/localhost rejection; only image formats are accepted, and the in-memory remote cache revalidates after 24 hours. Failed or invalid values use the embedded SVG fallback. Raster logos, favicons, and social images receive the configured display-size variants; SVG is served only through `<img>`.

Unknown paths beneath `/.well-known/` return `404`; there is no arbitrary file serving. OpenPGP publication is conditional as described above, and operators can manage the key with `citylist --maintenance pgp` (see [Security](security.md)). OAuth/OIDC, federation, WebFinger, and app association files are not currently enabled.

## Notifications and webhooks

The operator can configure email and webhook recipients under `server.contact.admin`, `security`, `abuse`, and `general`. Webhook transports include Telegram, Discord, Slack, Mattermost, Pushover, Gotify, and generic HTTPS JSON. Role-specific destinations follow the fallback order in [Configuration](configuration.md). Each webhook is signed with its generated per-transport secret and receives an idempotency ID and delivery timestamp. Failed deliveries retry after 1 minute, 5 minutes, 15 minutes, 1 hour, 6 hours, and 24 hours before being dropped.

Webhooks carry notification summaries only. They never receive security-report bodies or submitter contact details; the complete encrypted security report is stored for operator retrieval and may also be delivered by email. Contact notifications are spam-filtered before dispatch. Webhooks are operator-configured destinations, not caller-selectable URLs or a general-purpose callback API. For requests addressed to the configured onion host, clearnet webhooks are not called. A security report is still stored and receives the same successful response; webhook delivery is skipped without exposing that transport decision to the submitter.

## Data provenance

The global city JSON and US postal-code archive are embedded in the server binary. Their sources, import scope, snapshot hashes, licenses, and attribution are recorded in [Data sources](data-sources.md).
