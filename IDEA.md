## Project description

Citylist provides a global city and United States ZIP-code reference service through a browser application, REST and GraphQL APIs, MCP, and a companion command-line client. City records retain GeoNames identifiers, names, country codes, and coordinates; ZIP records provide postal codes, city, state, and coordinates. Lookups are public and read-only. Guest preferences and anonymous owner tokens support browser customization and token-gated integrations without visitor accounts.

## Project variables

project_name: citylist
project_org: apimgr
internal_name: citylist
internal_org: apimgr
app_name: CityList API
repo: https://github.com/apimgr/citylist
license: MIT
binary: citylist
client_binary: citylist-cli
api_version: v1
uses_geolocation: true
owner_token: citylist_owner_token_lgqdhqtw

## Business logic

### Product scope & non-goals

**In scope:**
- Global city list with GeoNames IDs (compatible with OpenWeatherMap city IDs)
- US zipcode dataset with city, state, and coordinates
- Search/filter cities by name and country code
- Lookup city by GeoNames ID; lookup US zipcode by postal code
- Optional Tor v3 hidden-service and I2P eepsite access to the same public lookup service; Tor starts when its executable is available, I2P is opt-in on hosts and VMs and enabled by default in application containers, and Tor lifecycle/key maintenance stays operator-only through the local CLI
- Browser application for city search, coordinate search, and ZIP lookups, with guest theme, language, consent, and conditional CCPA preferences
- Scheduled site-wide announcements rendered as accessible server-side banners, with optional visitor dismissal
- Operator-configured logo, favicon, and social-card images from HTTPS URLs, bounded data URIs, or private local assets, with safe fetching, cached scaled variants, and embedded fallbacks
- Six-language interface catalogs shared by the server and companion client
- Public pages: `/server/about`, `/server/help`, `/server/help/mcp`, `/server/contact`, `/server/security`, `/server/security/policy`, `/server/security/thanks`, `/server/security/report/{trackingID}`, `/server/healthz`, `/server/privacy`, `/server/dpo`, `/server/terms`, `/server/preferences`, `/server/preferences/tokens`, and `/server/preferences/sync`
- Anonymous owner and linked API tokens, including browser-based token management
- Operator-configured email and webhook notifications for administrative events, security reports, abuse reports, DMCA reports, and privacy requests
- CLI client (`citylist-cli`) for terminal queries, with a separate optional native GUI artifact for Linux, macOS, and Windows
- OpenAPI/Swagger at `/api/{api_version}/server/swagger` and `/server/docs/swagger`; read-only GraphQL queries over GET and POST at `/api/graphql` and `/api/{api_version}/server/graphql`, with a browser explorer and no-JavaScript endpoint link at `/server/docs/graphql`; machine discovery at `/.well-known/security.txt`, `/.well-known/pgp-key.asc` (when a key exists and publication is enabled), and `/.well-known/llms.txt`
- MCP lookup tools for clients using owner or operator bearer tokens
- Cross-device export/import of theme, language, and supported guest preferences
- Operator CLI for release checks, checksum-verified manual updates, and stable/beta/devel channel selection

**Non-goals:**
- No visitor accounts, registration, or login
- No admin web panel (operator settings use `server.yml`, `server.d/` area files, and `secrets.yml`)
- No mutation API for the embedded city and ZIP datasets (they remain read-only)
- No real-time population, weather, or timezone data beyond what is in the embedded dataset
- No paid tiers or differentiated rate-limit tiers

### Roles & permissions

There are no visitor accounts, passwords, or login flow. Anonymous visitors may issue a primary owner token and linked tokens for token-gated integrations such as MCP. Public lookup and informational endpoints remain available without a token. Owner-token management requires the owner's primary token; operator-only maintenance uses the operator token or local-root authorization and is not exposed as a web administration interface.

| Actor | Access |
|-------|--------|
| **Anonymous visitor (browser)** | Read access to public pages and lookup features; guest preference controls; contact and security-report forms; may issue or restore an owner token |
| **Anonymous API client (curl/CLI)** | Read access to public data endpoints and contact-form APIs; may update only its guest preference cookies |
| **Owner token holder** | Manage the owner's primary and linked tokens and access token-gated integrations such as MCP |
| **Server operator** | Configures the server through `server.yml`, `server.d/` area files, and `secrets.yml`; privileged maintenance uses the operator token or local root |

### Data model & sensitivity

**City record** (embedded at build time, no PII):

| Field | Type | Sensitivity |
|-------|------|-------------|
| `id` | integer — GeoNames city ID | Public |
| `name` | string — city name | Public |
| `country` | string — ISO 3166-1 alpha-2 code | Public |
| `coord.lat` | float — latitude | Public |
| `coord.lon` | float — longitude | Public |

**US Zipcode record** (embedded at build time, no PII):

| Field | Type | Sensitivity |
|-------|------|-------------|
| `zip` | string — 5-digit postal code | Public |
| `city` | string | Public |
| `state` | string — abbreviation | Public |
| `lat` | float | Public |
| `lon` | float | Public |

City and ZIP lookup records contain no PII. Contact submissions may contain names, email addresses, and message content and are delivered to configured recipients. Security reports and any contact details are stored encrypted for follow-up; tracking credentials are stored as hashes. Owner and linked tokens are sensitive credentials: hashes support authentication and encrypted values support authorized reveal/rotation flows. Audit records may include client IP addresses and token-action metadata.

### Trust boundaries & external services

| Boundary | Trust level | Notes |
|----------|-------------|-------|
| City and zipcode datasets (embedded at build) | Fully trusted | Static, compiled into binary |
| Incoming HTTP requests | **Untrusted** | All query parameters validated |
| Contact and security-report submitters | **Untrusted** | Submitted fields and attachments are bounded and validated before delivery or storage |
| Configured SMTP relay, notification webhooks, and CAPTCHA provider | External | SMTP delivers contact/report notices and operator events. Operator-configured webhooks receive role-specific notification summaries; security-report bodies and submitter contact details are not sent to webhooks. reCAPTCHA or hCaptcha is contacted only when that provider is configured |

City and ZIP lookup requests use only the embedded datasets and never call upstream data providers. Contact and report handling may send submitted data through the configured SMTP relay; operator-configured webhooks receive notification summaries without report bodies or submitter contact details. CAPTCHA verification contacts the selected external provider only when configured. These services do not supply lookup results.

### Threat model & abuse cases

**Primary assets:** service availability, operator and owner credentials, and the confidentiality of submitted security reports and contact data.

**Attacker/abuser goals:**
- DoS via high-rate requests or expensive city name searches
- Bulk scraping of the full dataset
- Owner-token theft or unauthorized token-management actions
- Contact-form spam, malicious submissions, or disclosure of security-report contents

**Defenses:**
- Rate limiting on all endpoints
- Request size limits on all inputs
- Contact-specific anti-abuse checks, CAPTCHA validation, CSRF protection, and bounded uploads
- Hashed and encrypted token storage, encrypted security reports, and token checks for report-status access
- Security-report contents and submitter contact details are excluded from webhook notifications; complete encrypted reports are delivered only through configured email recipients
- Anonymous access removes visitor account enumeration and credential-stuffing surfaces; privileged operator actions remain protected by the server operator token

### Security decisions & exceptions

- **No user accounts or login:** intentional. Public city and ZIP lookup routes do not require credentials. Operator-only management endpoints use the configured operator token and are not part of the public data API.
- **CORS is configurable under `server.cors`**: the default allowed origin is `*`; operators can restrict allowed origins, credentials, and preflight max age. Wildcard origins are not combined with credentialed CORS responses.

### API routes


The following routes are part of Citylist's user-facing product. `{api_version}` is the configured version segment (default `v1`). Public geographic lookups do not require a token and never mutate city or ZIP data. Browser preference and contact forms use CSRF protection. API preference operations affect only the caller's guest preference cookies; owner-token API operations require a primary owner Bearer token unless otherwise noted. JSON uses the `ok`/`data` envelope where applicable; supported pages and APIs negotiate text when requested.

| Method | Path | Auth | Purpose and request/response summary | GraphQL field |
|--------|------|------|-----------------------------------------|
| GET | `/api/graphql` | Public | Read-only GraphQL query endpoint; GET accepts `query`, optional JSON `variables`, and `operationName`.| - (Transport)  |
| POST | `/api/graphql` | Public | Read-only GraphQL query endpoint; accepts an `application/json` body with `query`, optional JSON `variables`, and `operationName`, or an `application/x-www-form-urlencoded` body with `query` and `operationName`.| -  |
| GET | `/api/{api_version}/server/graphql` | Public | Read-only GraphQL query endpoint; GET accepts `query`, optional JSON `variables`, and `operationName`.| - (Transport)  |
| POST | `/api/{api_version}/server/graphql` | Public | Read-only GraphQL query endpoint; accepts an `application/json` body with `query`, optional JSON `variables`, and `operationName`, or an `application/x-www-form-urlencoded` body with `query` and `operationName`.| -  |
| POST | `/api/{api_version}/server/mcp` | Bearer token required | MCP Streamable HTTP lookup tools; accepts owner or operator credentials.| -  |
| POST | `/api/mcp` | Bearer token required | MCP Streamable HTTP lookup tools; accepts owner or operator credentials.| -  |
| POST | `/mcp` | Bearer token required | MCP Streamable HTTP lookup tools; accepts owner or operator credentials.| -  |
| GET | `/api/{api_version}` | Public | API description and endpoint discovery. The trailing-slash form redirects to this canonical route.| api  |
| GET | `/api/{api_version}/homepage` | Public | Localized canonical homepage data, rendered by `/`.| homepage  |
| GET | `/api/{api_version}/cities` | Public | Paginated city list (`page`, `limit`).| cities  |
| GET | `/api/{api_version}/cities/search` | Public | Search by `q`, optional country code and limit.| searchCities  |
| GET | `/api/{api_version}/cities/{id}` | Public | Look up a GeoNames city ID.| city  |
| GET | `/api/{api_version}/cities/country/{code}` | Public | List cities by ISO country code.| citiesByCountry  |
| GET | `/api/{api_version}/cities/coordinates` | Public | Find the nearest city from the `latitude` and `longitude` query parameters.| nearestCity  |
| POST | `/api/{api_version}/cities/coordinates` | Public | Find the nearest city from a bounded JSON body containing `latitude` and `longitude`.| -  |
| GET | `/api/{api_version}/cities/nearby` | Public | Find nearby cities within a bounded radius.| nearbyCities  |
| GET | `/api/{api_version}/zipcodes/{zip}` | Public | Look up a five-digit US ZIP code.| zipcode  |
| GET | `/api/{api_version}/zipcodes/search` | Public | Search ZIP locations by city and optional state.| searchZipcodes  |
| GET | `/api/{api_version}/zipcodes/state/{state}` | Public | Paginated ZIP locations by state.| zipcodesByState  |
| GET | `/api/{api_version}/zipcodes/nearby` | Public | Find ZIP locations near coordinates.| nearbyZipcodes  |
| GET | `/api/{api_version}/random` | Public | Return a random city as JSON or text.| random  |
| GET | `/api/{api_version}/stats` | Public | Dataset statistics as JSON or text.| stats  |
| GET | `/api/{api_version}/count` | Public | City count as JSON or text.| count  |
| GET | `/api/{api_version}/server/about` | Public | JSON or negotiated text mirrors of informational pages.| serverAbout  |
| GET | `/api/{api_version}/server/help` | Public | JSON or negotiated text mirrors of informational pages.| serverHelp  |
| GET | `/api/{api_version}/server/help/mcp` | Public | JSON or negotiated text mirrors of informational pages.| serverHelpMcp  |
| GET | `/api/{api_version}/server/security` | Public | JSON or negotiated text mirrors of informational pages.| - (Stateful)  |
| GET | `/api/{api_version}/server/privacy` | Public | JSON or negotiated text mirrors of informational pages.| - (Personalized)  |
| GET | `/api/{api_version}/server/dpo` | Public | JSON or negotiated text mirrors of informational pages.| serverDpo  |
| GET | `/api/{api_version}/server/terms` | Public | JSON or negotiated text mirrors of informational pages.| serverTerms  |
| GET | `/api/{api_version}/server/contact` | Public | Contact form metadata or bounded submission API.| - (Stateful)  |
| POST | `/api/{api_version}/server/contact` | Public | Contact form metadata or bounded submission API.| -  |
| GET | `/api/{api_version}/server/preferences` | Public | Read or update guest preferences using JSON or form fields; no CSRF token is required.| - (Personalized)  |
| POST | `/api/{api_version}/server/preferences` | Public | Read or update guest preferences using JSON or form fields; no CSRF token is required.| -  |
| GET | `/api/{api_version}/server/preferences/sync` | Public | Export preference state, canonical URL, and short code as JSON.| - (Personalized)  |
| GET | `/api/{api_version}/server/preferences/sync/import` | Public | Import query or code values and return JSON.| - (Cookie write)  |
| GET | `/api/{api_version}/server/preferences/tokens` | Primary owner Bearer token | List owner tokens.| - (Authenticated)  |
| POST | `/api/{api_version}/server/preferences/tokens` | Primary owner Bearer token for linked-token creation; public for primary-token issuance | Create linked or primary owner tokens.| -  |
| POST | `/api/{api_version}/server/preferences/tokens/primary` | Primary owner Bearer token for linked-token creation; public for primary-token issuance | Create linked or primary owner tokens.| -  |
| POST | `/api/{api_version}/server/preferences/tokens/primary/reveal` | Primary owner Bearer token | Reveal or rotate the primary token.| -  |
| POST | `/api/{api_version}/server/preferences/tokens/primary/rotate` | Primary owner Bearer token | Reveal or rotate the primary token.| -  |
| DELETE | `/api/{api_version}/server/preferences/tokens/primary` | Primary owner Bearer token and confirmation of the token's final four characters | Revoke the primary token and delete its owner and linked tokens.| -  |
| POST | `/api/{api_version}/server/preferences/tokens/{id}/reveal` | Primary owner Bearer token | Reveal or rotate a linked token.| -  |
| POST | `/api/{api_version}/server/preferences/tokens/{id}/rotate` | Primary owner Bearer token | Reveal or rotate a linked token.| -  |
| PATCH | `/api/{api_version}/server/preferences/tokens/{id}` | Primary owner Bearer token | Rename, change expiry, or revoke a linked token.| -  |
| DELETE | `/api/{api_version}/server/preferences/tokens/{id}` | Primary owner Bearer token | Rename, change expiry, or revoke a linked token.| -  |
| GET | `/api/{api_version}/server/auth/check` | Bearer token | Validate operator or owner credentials without returning the raw token.| - (Authenticated)  |
| GET | `/api/{api_version}/server/healthz` | Public | Machine-readable public health response, including maintenance while dependencies recover.| health  |
| GET | `/api/healthz` | Public | Machine-readable public health response, including maintenance while dependencies recover.| health  |
| GET | `/api/{api_version}/server/security/policy` | Public | JSON mirrors of the disclosure policy and researcher acknowledgments.| serverSecurityPolicy  |
| GET | `/api/{api_version}/server/security/thanks` | Public | JSON mirrors of the disclosure policy and researcher acknowledgments.| serverSecurityThanks  |
| GET | `/api/{api_version}/server/swagger` | Public | OpenAPI JSON document.| - (Document)  |
| GET | `/api/swagger` | Public | OpenAPI JSON document.| - (Document)  |

### Page routes

Citylist provides server-rendered city search and coordinate lookup pages. The remaining server pages and form actions are template routes defined by AI.md.

| Path | Method | Page or action | Auth | Purpose | Form fields | Paired API route |
|------|--------|----------------|------|---------|-------------|------------------|
| `/` | GET | City lookup home page | Public | Search for a city or ZIP code from the home page. | N/A | `/api/{api_version}/homepage` |
| `/search` | GET | City and ZIP search page | Public | Search city and ZIP records by name and optional filters. | N/A | `/api/{api_version}/cities/search` and `/api/{api_version}/zipcodes/search` |
| `/coordinates` | GET | Coordinate lookup page | Public | Find the nearest city or ZIP location for supplied coordinates. | N/A | `/api/{api_version}/cities/coordinates` and `/api/{api_version}/zipcodes/nearby` |

### Homepage

- `title`: World Cities Database
- `description`: Access comprehensive city data from around the world. Search, filter, and discover cities with powerful geolocation capabilities.
- `actions`:
  - `search`: Start searching → `/search` (primary)
  - `api_docs`: View API documentation → `/server/docs/swagger`
- `stats`:
  - `cities`: Cities — the current embedded city count
  - `countries`: Countries — the current distinct country count
- `sections`, in order:
  - `features`: Powerful features — Everything you need to work with city data
    - `smart_search`: Smart search — Search cities by name with instant results. → `/search`
    - `geolocation`: Geolocation — Find the nearest city to any coordinates. → `/coordinates`
    - `rest_api`: REST API — A read-only REST API with JSON responses. → `/server/docs/swagger`
  - `quick_start`: Quick start — Try the API with these examples
    - `search_cities`: `bash`: `curl "{api_base}/cities/search?q=London"`
    - `find_nearest_city`: `bash`: `curl "{api_base}/cities/coordinates?latitude=51.5074&longitude=-0.1278"`
    - `cities_by_country`: `bash`: `curl "{api_base}/cities/country/US"`

The homepage has no badge or lead component. Command examples substitute the server's configured API base URL. The page and `GET /api/{api_version}/homepage` use this same content, localized per the homepage data contract in AI.md.

### UI components

Citylist has no project-specific reusable component blocks. Browser pages compose the shared components defined by `AI.md`; page-specific classes only set layout on the page root and wrappers. City lookup results use the shared info-list, status, and code/copy components rather than a separate result-card component.

| Name | Block and elements | Variants | States |
|------|-------------------|----------|--------|
| No project-specific component | Shared component catalog only | As defined by `AI.md` | As defined by `AI.md` |

### JavaScript features

| File | Page/component | User action | Why HTML and CSS cannot do it |
|------|---------------|-------------|-------------------------------|
| `static/js/pages/search.js` | `/search` | Submit a city or ZIP search and replace the results in place. | Updating the result list from the API without navigating requires a user-triggered fetch and DOM update. |
| `static/js/pages/coordinates.js` | `/coordinates` | Submit coordinates or request device location, then replace nearby-city results in place. | Updating the result list from the API without navigating requires a user-triggered fetch and DOM update; device coordinates require the browser Geolocation API. |
