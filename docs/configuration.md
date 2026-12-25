# Configuration

Citylist reads `server.yml`, byte-wise ordered YAML drop-ins from `server.d/`, and `secrets.yml`. A fresh install creates only the node-specific `server.yml` and `secrets.yml`; built-in defaults supply other settings until an operator creates a drop-in or an existing all-in-one `server.yml` is migrated. The configuration directory is enforced as mode `0700`; `server.yml`, drop-ins, and `secrets.yml` are enforced as mode `0600`. There is no web administration panel. Watched configuration files reload when changed; restart the process for settings that are only read during startup. Successful reloads and rejected edits create `config.file_changed` and `config.reload_rejected` audit events containing changed or rejected key names only, never values. A rejected edit leaves the last known good configuration active and the file untouched.

Earlier releases used `yaml.d/`. On startup, Citylist renames it to `server.d/` when no `server.d/` exists. If both directories exist, `server.d/` is active and `yaml.d/` is ignored with a warning. If a read-only configuration directory prevents the rename, Citylist reads the legacy directory as `server.d/` and warns.

On first server startup, Citylist also creates `secrets.yml` with mode `0600`. It contains a randomly generated `adm_` operator token, a 32-byte AES encryption key, and separate `mtr_` bearer tokens for the Prometheus, Grafana, and Loki metrics endpoints. The operator token is printed once to the server's standard output; the metrics tokens are read from `secrets.yml`. These values are merged into runtime configuration and are never written to `server.yml`. `citylist --status` reads listener settings without creating secrets.

## Files

| File | Purpose |
|---|---|
| `{config_dir}/server.yml` | Base configuration, created on the first run. |
| `{config_dir}/server.d/*.yml` and `*.yaml` | Optional overrides, merged in byte-wise filename order. Hidden files, backups, other extensions, and subdirectories are ignored; symlinked drop-ins are read through their links. |
| `{config_dir}/secrets.yml` | The single file for credentials and generated secrets. |

| Platform | Configuration directory |
|---|---|
| Linux/BSD user | `~/.config/apimgr/citylist` |
| Linux/BSD root | `/etc/apimgr/citylist` |
| macOS user | `~/Library/Application Support/apimgr/Citylist` |
| macOS root | `/Library/Application Support/apimgr/Citylist` |
| Windows | `%ProgramData%\apimgr\Citylist` |
| Docker image | `/config/citylist` |

The directory is mode `0700`; `server.yml`, drop-ins, and `secrets.yml` are mode `0600`.

## Precedence

Configuration is merged from lowest to highest priority: built-in defaults, `server.yml`, drop-ins in byte-wise filename order, `secrets.yml`, every-start environment variables, and command-line flags. A higher layer replaces a scalar or list and merges maps by key. `secrets.yml` contains credentials only.

For example, `server.yml` can set `server.port: 64001`, `server.d/20-listener.yml` can set `server.port: 64002`, and `PORT=64003` overrides both. `--port 64004` overrides all three.

## Missing, empty, and invalid values

Missing and `null` values do not override a lower layer. Empty strings, lists, and maps also fall through unless a key defines an empty value. An invalid value is ignored with one warning naming the file, line, and key, and the next lower layer applies. A file that cannot be parsed is skipped at startup; while the server is running, its last good configuration stays active.

Empty is meaningful for optional values including `server.fqdn`, `update.cli_min_version`, `log.custom`, `log.access.custom`, `page.contact.captcha_site_key`, `page.contact.captcha_secret_key`, each `contact.{admin,security,abuse,general}.webhooks_{telegram,discord,slack,generic}` URL and its `_secret` sibling, `ssl.letsencrypt.email`, `notify.email.smtp_host`, `notify.email.smtp_username`, `notify.email.smtp_password`, `notify.email.from_name`, `notify.email.from_email`, `notify.email.reply_to`, `branding.tagline`, `seo.keywords`, `seo.author`, `web.ui.accent`, and `web.security.policy`. Empty webhook URLs disable that transport; other optional empty values have the effect stated in their reference row.

## Where changes are saved

When Citylist writes a setting, it updates the file that currently supplies the effective value. If only a built-in default supplies the value, it writes `server.yml`; credentials are written to `secrets.yml`. The update changes only that key, preserves the rest of the file, key order, and comments, and replaces the file atomically. If the supplying file is read-only, the change is refused with an error naming that file; the server does not save the value somewhere else. The server does not split files or move settings between `server.yml` and drop-ins, except that a credential found outside `secrets.yml` is migrated to `secrets.yml`.

## Environment variables

Every-start variables override file values for that process and are never written to a configuration file. Init-only variables seed configuration on the first run only; after setup, change those settings in `server.yml` or a drop-in. Credential values are saved to `secrets.yml`.

### Every-start variables

| Variable | Effect |
|---|---|
| `NO_COLOR` | Disables ANSI color output when set and non-empty. |
| `TERM` | `TERM=dumb` disables terminal-control sequences and forces CLI mode. |
| `DOMAIN` | Highest-priority configured FQDN input for public URL resolution. |
| `HOSTNAME` | Operating-system or container hostname fallback after `os.Hostname()`. |
| `PORT` | Listener port after `--port` and before the early `server.port` value. |
| `LISTEN` | Bind address after `--address` and before the early `server.address` value. |
| `MODE` | Run mode; `--mode` takes precedence. |
| `DEBUG` | Enables the per-run debug flag unless `--debug` overrides it. |
| `PID_FILE` | PID file path after `--pid`; it has no configuration key. |
| `TZ` | Server timestamp formatting timezone. |
| `CITYLIST_OUTPUT_COLOR`, `CITYLIST_OUTPUT_EMOJI` | Terminal color and emoji behavior for Citylist binaries. |
| `CONFIG_DIR`, `DATA_DIR`, `CACHE_DIR`, `LOG_DIR`, `BACKUP_DIR` | Select the corresponding directory; the matching command-line flag takes precedence. |
| `DATABASE_DIR` | SQLite database directory; it has no configuration key. |
| `CITYLIST_SERVER_PRIMARY`, `CITYLIST_TOKEN` | CLI defaults for the server URL and optional bearer token; CLI flags take precedence. |

### Init-only variables

| Variable | Seeds on the first run |
|---|---|
| `APPLICATION_NAME`, `APPLICATION_TAGLINE` | `branding.title` and `branding.tagline`. |
| `DATABASE_URL` | Database connection; credentials are stored in `secrets.yml`. It takes precedence over separate `DB_*` variables. |
| `DB_TYPE`, `DB_HOST`, `DB_PORT`, `DB_NAME`, `DB_USER`, `DB_PASSWORD`, `DB_TOKEN` | Separate database settings when `DATABASE_URL` is unset; credentials are stored in `secrets.yml`. `DATABASE_DRIVER` is a deprecated alias for `DB_TYPE`. |
| `CACHE_URL` | Cache connection; credentials are stored in `secrets.yml`. It takes precedence over separate `CACHE_*` variables. |
| `CACHE_TYPE`, `CACHE_HOST`, `CACHE_PORT`, `CACHE_DB`, `CACHE_USER`, `CACHE_PASSWORD` | Separate cache settings when `CACHE_URL` is unset; credentials are stored in `secrets.yml`. |
| `I2P_ENABLED` | `i2p.enabled`. |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_USERNAME`, `SMTP_TLS` | SMTP relay settings; an unset `SMTP_HOST` leaves autodetection enabled. |
| `SMTP_PASSWORD` | SMTP credential in `secrets.yml`. |
| `SMTP_FROM_NAME`, `SMTP_FROM_EMAIL` | SMTP sender name and address. |

## Upgrading

On startup, Citylist renames `yaml.d/` to `server.d/` when `server.d/` does not exist. If both exist, `server.d/` is active and `yaml.d/` is ignored with a warning; if the directory is read-only, Citylist reads the legacy directory and warns. Legacy setting names are renamed in place, and the original file is preserved in a `.bak` copy.

## Reference

Citylist has no configurable well-known settings. Its `/.well-known/` resources are fixed routes, and `healthz.root.enabled` is the public health alias toggle. The owner-token cookie name is the stable `owner_token` project variable in `IDEA.md` (`citylist_owner_token_lgqdhqtw`); it is not operator-editable.

| YAML path | Type | Default | Restart | Description and current behavior |
|---|---|---|---|---|
| `server.port` | string | Random unused `64000–64999` on native first start; `80` in the container | Yes | The selected native first-run port is saved to `server.yml`. The `--port` flag takes precedence, followed by `PORT`, then the configured value; a string can also express dual ports. |
| `server.address` | string | `[::]` | Yes | Dual-stack HTTP bind address. The `--address` flag takes precedence, followed by `LISTEN`, then the configured value. IPv4-only hosts fall back to `0.0.0.0`. |
| `server.baseurl` | string | `/` | No | URL prefix under which the server mounts its pages and APIs; changes are applied by rebuilding the router. |
| `server.daemonize` | boolean | `false` | Yes | Starts the server in daemon mode. |
| `server.pid` | boolean | `true` | Yes | Creates and checks the PID file at startup; false disables it outside containers. |
| `config.dir` | string | platform default | Yes | Configuration directory containing `server.yml`, `server.d/`, and `secrets.yml`. |
| `data.dir` | string | platform default | Yes | Persistent application data directory. |
| `cache.dir` | string | platform default | Yes | Application cache directory. |
| `log.dir` | string | platform default | Yes | Application log directory. |
| `backup.dir` | string | platform default | Yes | Backup archive directory. |
| `server.fqdn` | string | detected host name | No | Public hostname used for the optional `Canonical` line in `/.well-known/security.txt` and MCP origin validation; `DOMAIN` can set it during first-run initialization. |
| `server.token` | string | generated | No | Operator bearer token. Runtime value is stored only in `secrets.yml`, never `server.yml`; it authenticates operator checks and MCP requests. |
| `security.encryption_key` | string | generated | No | Base64-encoded 32-byte encryption key stored only in `secrets.yml`; encrypts recoverable owner and linked token values at rest. |
| `security.encryption_key_version` | integer | `1` | No | Version of the encryption key stored in `secrets.yml`. |
| `i18n.default_language` | string | `en` | No | Language used when no supported query, cookie, or `Accept-Language` match is available. |
| `i18n.available_languages` | array | `en, es, fr, de, it, ar` | No | Must contain the six embedded locales exactly once; invalid or partial lists fall back to the complete registry. |
| `scheduler.timezone` | string | `America/New_York` | No | Time zone used when evaluating scheduled task times. |
| `scheduler.catch_up_window` | string | `1h` | No | Maximum missed schedule interval that is run after recovery. |
| `scheduler.cookie_key_rotation.schedule` | string | `20 3 * * *` | No | Scheduled rotation time for the cookie signing key. |
| `scheduler.public_ip_refresh.enabled` | boolean | `true` | No | Enables scheduled public IP refresh. |
| `scheduler.public_ip_refresh.schedule` | string | `@every 12h` | No | Schedule for public IP refresh. |
| `scheduler.ip_block_cleanup.enabled` | boolean | `true` | No | Enables cleanup of expired IP blocks. |
| `scheduler.ip_block_cleanup.schedule` | string | `@every 1m` | No | Schedule for expired IP block cleanup. |
| `scheduler.health_probe.enabled` | boolean | `true` | No | Enables the health probe task. |
| `scheduler.health_probe.schedule` | string | `@every 30s` | No | Schedule for the health probe task. |
| `compliance.gdpr` | boolean | `false` | No | Enables GDPR compliance reporting labels. |
| `compliance.ccpa` | boolean | `false` | No | Enables CCPA compliance reporting labels. |
| `compliance.hipaa` | boolean | `false` | No | Enables HIPAA compliance reporting labels. |
| `compliance.soc2` | boolean | `false` | No | Enables SOC 2 compliance reporting labels. |
| `compliance.pci_dss` | boolean | `false` | No | Enables PCI DSS compliance reporting labels. |
| `compliance.iso27001` | boolean | `false` | No | Enables ISO 27001 compliance reporting labels. |
| `compliance.fedramp` | boolean | `false` | No | Enables FedRAMP compliance reporting labels. |
| `compliance.lgpd` | boolean | `false` | No | Enables LGPD compliance reporting labels. |
| `compliance.pipeda` | boolean | `false` | No | Enables PIPEDA compliance reporting labels. |
| `compliance.appi` | boolean | `false` | No | Enables APPI compliance reporting labels. |
| `compliance.pdpa` | boolean | `false` | No | Enables PDPA compliance reporting labels. |
| `tor.binary` | string | auto-detected | No | Optional Tor executable path. When empty, Citylist searches common locations and `PATH`. |
| `tor.use_network` | boolean | `false` | No | Route app-originated outbound HTTP through the managed Tor SOCKS client. Inbound request data cannot select outbound destinations. |
| `tor.max_circuits` | integer | `32` | No | Maximum simultaneous Tor circuits. |
| `tor.startup_timeout` | integer | `60` seconds | No | Time allowed for the Tor process to start. |
| `tor.circuit_timeout` | integer | `60` seconds | No | Maximum circuit establishment time. |
| `tor.bootstrap_timeout` | integer | `180` seconds | No | Maximum time allowed for Tor bootstrap. |
| `tor.safe_logging` | boolean | `true` | No | Enables Tor's safe logging mode. |
| `tor.max_streams_per_circuit` | integer | `100` | No | Maximum streams attached to one circuit. |
| `tor.close_circuit_on_stream_limit` | boolean | `true` | No | Closes a circuit when its stream limit is reached. |
| `tor.bandwidth_rate` | string | `1 MB` | No | Configures Tor's bandwidth rate. |
| `tor.bandwidth_burst` | string | `2 MB` | No | Configures Tor's bandwidth burst. |
| `tor.max_monthly_bandwidth` | string | `100 GB` | No | Monthly bandwidth ceiling for the managed Tor process. |
| `tor.num_intro_points` | integer | `3` | No | Number of hidden-service introduction points. |
| `tor.virtual_port` | integer | `80` | No | Hidden-service virtual port forwarded to the local backend. |
| `i2p.enabled` | boolean | host/VM `false`; container `true` | No | Optional I2P eepsite. `I2P_ENABLED` seeds the first-run setting; later changes are made in configuration. |
| `i2p.binary` | string | auto-detected | No | Optional app-owned `i2pd` executable path; when unavailable, the configured SAM bridge is used. |
| `i2p.sam_address` | string | `127.0.0.1:7656` | No | SAMv3 bridge used when a dedicated `i2pd` process is not selected. |
| `i2p.virtual_port` | integer | `80` | No | I2P address port forwarded to Citylist's dedicated local backend. |
| `i2p.inbound_length` | integer | `3` | No | Inbound I2P tunnel length. |
| `i2p.outbound_length` | integer | `3` | No | Outbound I2P tunnel length. |
| `i2p.inbound_quantity` | integer | `5` | No | Number of inbound I2P tunnels. |
| `i2p.outbound_quantity` | integer | `5` | No | Number of outbound I2P tunnels. |
| `i2p.signature_type` | integer | `7` | No | SAM destination signature type (EdDSA-SHA512-Ed25519). |
| `i2p.bootstrap_timeout` | integer | `300` seconds | No | Maximum time to wait for I2P tunnel construction. |
| `server.mode` | string | `production` | Yes | Application mode: `production`, `development`, or `debug`. |
| `output.emoji` | boolean | unset (automatic) | No | Optional terminal emoji override. An explicit value overrides automatic detection; `NO_COLOR` and `TERM=dumb` disable emoji output. |
| `server.api_version` | string | `v1` | No | Version segment used for native REST routes, such as `/api/v1/cities`. Invalid values fall back to `v1`. |
| `ssl.enabled` | boolean | `false` | Yes | Enables TLS on the public listener. |
| `ssl.cert` | string | empty | Yes | TLS certificate file path. |
| `ssl.key` | string | empty | Yes | TLS private key file path. |
| `ssl.min_version` | string | `TLS1.2` | Yes | Minimum accepted TLS protocol version. |
| `ssl.letsencrypt.enabled` | boolean | `false` | No | Enables automatic certificate issuance and renewal. |
| `ssl.letsencrypt.email` | string | empty | No | Optional ACME account contact; Citylist does not invent an admin address. |
| `ssl.letsencrypt.challenge` | string | `http-01` | No | ACME challenge method. |
| `ssl.letsencrypt.staging` | boolean | `false` | No | Uses the ACME staging service. |
| `ssl.letsencrypt.dns_provider` | string | empty | No | DNS provider used for DNS-01 certificate issuance. |
| `ssl.letsencrypt.dns_credentials` | object | `{}` | No | Provider-specific DNS credentials; kept in `secrets.yml`. |
| `ssl.letsencrypt.domains` | array | `[]` | No | Explicit certificate domains. |
| `update.branch` | string | `stable` | No | Release channel: `stable`, `beta`, or `devel`. Legacy channel labels `daily`, `rolling`, `dev`, and `development` normalize to `devel`. |
| `update.auto_install` | boolean | `false` | No | Reserved for scheduled updater installation; Citylist currently supports manual update checks and installation only. |
| `update.defer_days` | integer | `0` | No | Reserved for scheduled stable/beta update eligibility; manual checks and installation are never deferred. |
| `update.cli_min_version` | string | empty | No | Minimum companion CLI version published by `/api/autodiscover`. Set it only when a compatible release is provisioned. |
| `tracking.type` | string | empty | No | Selects the optional browser analytics provider; empty disables tracking. |
| `tracking.id` | string | empty | No | Provider-specific analytics site or beacon identifier. |
| `tracking.url` | string | empty | No | Provider endpoint URL when the selected analytics provider requires one. |
| `data.security_dir` | string | `{data_dir}/security` | No | Directory for downloaded security data. |
| `data.cve.source` | string | NVD CVE API URL | No | HTTPS source for vulnerability feed updates. |
| `data.cve.filter_by_cpe` | boolean | `false` | No | Filters CVE results by configured CPE data. |
| `data.cve.api_key` | string | empty | No | Optional NVD API key. |
| `data.trivy.enabled` | boolean | `false` | No | Enables optional Trivy database updates. |
| `data.trivy.source` | string | `ghcr.io/aquasecurity/trivy-db:2` | No | Trivy vulnerability database source. |
| `security.reports.retention_days` | integer | `365` | No | Retention period for security report records. |
| `security.blocklists.enabled` | boolean | `true` | No | Enables downloaded security blocklists. |
| `security.blocklists.extra_sources` | array | `[]` | No | Additional operator supplied blocklist sources. |
| `security.allowlist` | array | `[]` | No | IPs and CIDR ranges exempt from blocklists and country blocking. Entries may include a description. |
| `security.blocked_ips` | array | `[]` | No | IP addresses and CIDR ranges blocked at startup. |
| `geoip.enabled` | boolean | `true` | No | Enables GeoIP data and lookups. |
| `cli.binary_download.dir` | string | `{data_dir}/cli` | No | Directory containing operator-provisioned CLI release files (`{project_name}-cli-{os}-{arch}[.exe]`, `version.txt`, and `sha256.txt`). |
| `cli.binary_download.require_auth` | boolean | `false` | No | Require an `Authorization: Bearer` token for CLI binary downloads. Public downloads are the default. |
| `db.driver` | string | `sqlite` | Yes | Database driver: local SQLite or remote libSQL/Turso. |
| `db.host` | string | `localhost` | Yes | Database host used to construct a connection URL. |
| `db.port` | integer | empty | Yes | Database port used to construct a connection URL. |
| `db.name` | string | `{project_name}` | Yes | Database name used to construct a connection URL. |
| `db.username` | string | `{project_name}` | Yes | Database username, stored in `secrets.yml`. |
| `db.password` | string | empty | Yes | Database password, stored in `secrets.yml`. |
| `db.sslmode` | string | empty | Yes | Database TLS mode used when constructing a connection URL. |
| `db.ssl_ca` | string | empty | Yes | Private CA path for database mutual TLS where supported. |
| `db.ssl_cert` | string | empty | Yes | Client certificate path for database mutual TLS where supported. |
| `db.ssl_key` | string | empty | Yes | Client key path for database mutual TLS where supported. |
| `db.url` | string | derived | Yes | SQLite file path or libSQL URL, according to the selected driver. `{data_dir}` is replaced with the selected data directory for SQLite; relative SQLite paths resolve under it. |
| `db.token` | string | secret file or environment | Yes | Authentication token for a remote libSQL/Turso database. Keep it in `secrets.yml` or provide it through the supported environment reference; do not put credentials in a public config file. |
| `db.cache.enabled` | boolean | `false` | Yes | Enables the separate local SQLite read replica. This option requires the `libsql` driver. |
| `db.cache.path` | string | unset | Yes | Cache database path; required when enabled. Relative paths resolve under the server data directory. The path may contain `${DATA_DIR}`. |
| `db.cache.sync_interval` | string | `30s` | Yes | How often a transactional reconciliation copies remote state into the cache. |
| `db.cache.offline_mode` | boolean | `true` when cache is enabled | Yes | Existing cached data can serve reads while libSQL is unavailable; writes still fail until the remote is available. Set it to `false` to require the remote and enter maintenance while it is unavailable. |
| `db.cache.max_age` | string | `1h` | Yes | Maximum replica age used for cache reads. Older data is read from the remote, with cache fallback only when offline mode is enabled and the remote is unavailable. |
| `db.pool.max_open` | integer | `25` | Yes | Maximum number of read connections. Writes use a separate one-connection pool. |
| `db.pool.max_idle` | integer | `5` | Yes | Maximum number of idle read connections. |
| `db.pool.max_lifetime` | string | `5m` | Yes | Maximum lifetime for read connections. |
| `db.pool.max_idle_time` | string | `1m` | Yes | Maximum idle time for read connections. |
| `cache.type` | string | `memory` | No | Selects the memory or Redis-compatible cache backend. |
| `cache.url` | string | empty | No | Optional cache connection URL. |
| `cache.host` | string | `localhost` | No | Cache service host. |
| `cache.port` | integer | `6379` | No | Cache service port. |
| `cache.username` | string | empty | No | Cache service username. |
| `cache.password` | string | empty | No | Cache service password, stored in `secrets.yml`. |
| `cache.db` | integer | `0` | No | Redis database number. |
| `cache.tls` | boolean | `false` | No | Enables TLS for the cache connection. |
| `cache.tls_skip_verify` | boolean | `true` | No | Skips certificate verification for the cache TLS connection. |
| `cache.tls_ca` | string | empty | No | CA certificate path for cache TLS. |
| `cache.tls_cert` | string | empty | No | Client certificate path for cache TLS. |
| `cache.tls_key` | string | empty | No | Client private key path for cache TLS. |
| `cache.pool_size` | integer | `10` | No | Maximum cache connection pool size. |
| `cache.min_idle` | integer | `2` | No | Minimum idle cache connections. |
| `cache.timeout` | string | `5s` | No | Cache operation timeout. |
| `cache.prefix` | string | `{project_name}:` | No | Prefix applied to cache keys to avoid collisions. |
| `cache.ttl` | string | `1h` | No | Default cache entry lifetime. |
| `healthz.root.enabled` | boolean | `false` | No | Mounts `/healthz` as a direct alias of `/server/healthz` for tools that require a root-level probe. |
| `limit.read.requests` | integer | `120` | No | Maximum read requests per client during the read window. |
| `limit.read.window` | integer | `60` seconds | No | Read rate-limit window. |
| `limit.write.requests` | integer | `10` | No | Maximum write requests per client during the write window. |
| `limit.write.window` | integer | `60` seconds | No | Write rate-limit window. |
| `limit.health.requests` | integer | `120` | No | Maximum health requests per client during the health window. |
| `limit.health.window` | integer | `60` seconds | No | Health rate-limit window. |
| `limit.strict.requests` | integer | `10` | No | Maximum requests for strict endpoint classes. |
| `limit.strict.window` | integer | `900` seconds | No | Strict rate-limit window. |
| `limit.auth_failures.requests` | integer | `5` | No | Failed authentication attempts before throttling. |
| `limit.auth_failures.window` | integer | `900` seconds | No | Failed authentication rate-limit window. |
| `limit.auth_failures.prefix_requests` | integer | `20` | No | Failed comparisons against one token prefix allowed across all IP addresses. |
| `limit.auth_failures.global_requests` | integer | `1000` | No | Failed authentication attempts allowed server-wide. |
| `limit.global_burst` | integer | `240` | No | Overall burst ceiling across rate-limited traffic. |
| `limit.max_body_size` | string | `10MB` | No | Largest request body accepted. |
| `limit.max_active_requests` | integer | CPU-scaled | No | Active request limit; default is max(32, min(4096, logical CPUs × 64)). |
| `limit.read_timeout` | string | `30s` | No | HTTP request read timeout; applied by graceful reload. |
| `limit.write_timeout` | string | `30s` | No | HTTP response write timeout; applied by graceful reload. |
| `limit.idle_timeout` | string | `120s` | No | HTTP keep-alive idle timeout; applied by graceful reload. |
| `compression.enabled` | boolean | `true` | No | Compresses responses when the client accepts gzip or Brotli. |
| `compression.level` | integer | `5` | No | Compression level from 1 through 9. |
| `compression.types` | array | `[text/html, text/css, text/javascript, application/json, application/xml]` | No | MIME types eligible for response compression. |
| `metrics.enabled` | boolean | `true` | No | Enables Prometheus, Grafana dashboard, and Loki endpoints. All endpoints require their own bearer token from `secrets.yml` by default. |
| `metrics.root.enabled` | boolean | `true` | No | Mounts direct `/metrics[/{service}]` aliases in addition to the `/server/metrics` and API aliases. |
| `metrics.allow_unauthenticated` | boolean | `false` | No | Disables bearer-token checks for all metrics services. Use only on a firewalled internal network. |
| `metrics.prometheus.token` | string | generated | No | Bearer token for Prometheus metrics, stored in `secrets.yml`. |
| `metrics.grafana.token` | string | generated | No | Bearer token for the Grafana dashboard, stored in `secrets.yml`. |
| `metrics.loki.url` | string | empty | No | Loki push URL; it must end in `/loki/api/v1/push`. |
| `metrics.loki.token.push` | string | empty | No | Bearer token sent to Loki for log pushes. |
| `metrics.loki.token.pull` | string | generated | No | Token protecting the Loki delivery-status endpoint, stored in `secrets.yml`. |
| `metrics.loki.enabled` | boolean | `false` | No | Enables log forwarding to Loki when a valid URL is configured. |
| `metrics.loki.debug` | boolean | `false` | No | Forwards debug events to the Loki sink. |
| `metrics.loki.tenant` | string | empty | No | Loki tenant ID sent as `X-Scope-OrgID`. |
| `metrics.loki.username` | string | empty | No | Basic authentication username for Loki. |
| `metrics.loki.password` | string | empty | No | Basic authentication password for Loki. |
| `metrics.loki.environment` | string | empty | No | Value of the Loki `environment` label. |
| `metrics.include_system` | boolean | `true` | No | Collects CPU, memory, and data-volume disk metrics. |
| `metrics.include_runtime` | boolean | `true` | No | Collects Go runtime memory, goroutine, and garbage-collection metrics. |
| `metrics.loki.max_entries` | integer | `1000` | No | Maximum number of recent structured log entries exposed by the Loki service (hard cap: 10,000). |
| `metrics.loki.max_age` | string | `1h` | No | Maximum age of entries returned by the Loki service. |
| `metrics.duration_buckets` | array | built-in | No | Histogram buckets for HTTP request duration, in seconds. |
| `metrics.size_buckets` | array | built-in | No | Histogram buckets for HTTP request and response sizes, in bytes. |

| `log.level` | string | mode-dependent | No | Minimum application log level: `debug`, `info`, `warn`, or `error`. Empty uses `info` in production and `debug` in development/debug mode. |
| `log.access.file` | string | `access.log` | No | Access log file name inside `log.dir`. |
| `log.error.file` | string | `error.log` | No | Error log file name inside `log.dir`. |
| `log.server.type` | string | `text` | No | Server log format. |
| `log.error.type` | string | `text` | No | Error log format. |
| `log.audit.type` | string | `json` | No | Audit log format. |
| `log.security.type` | string | `fail2ban` | No | Security log format. |
| `log.debug.type` | string | `text` | No | Debug log format. |
| `log.debug.enabled` | boolean | `false` | No | Enables the debug log for troubleshooting. |
| `log.custom` | string | empty | No | Fallback access log format string used when `log.access.type` is `custom`. |
| `log.access.custom` | string | empty | No | Access log's own custom format string; takes precedence over `log.custom`. |
| `log.rotate` | string | `weekly,50MB` | No | Rotation policy inherited by log kinds without an override. |
| `log.keep` | string | `none` | No | Rotated log retention inherited by log kinds without an override. |
| `log.compress` | boolean | `false` | No | Compresses rotated logs; audit log may override this setting. |
| `log.access.rotate` | string | `monthly` | No | Access log rotation policy. |
| `log.audit.enabled` | boolean | `true` | No | Enables or disables the audit log. |
| `log.audit.file` | string | `audit.log` | Yes | Audit log file name inside `log.dir`; changing it needs restart for system-mode permissions and audit chain handling. |
| `log.audit.group` | string | empty | Yes | Existing group allowed to read the audit log in system mode; empty means no group. |
| `log.audit.rotate` | string | `daily` | No | Audit log rotation policy. |
| `log.audit.keep` | string | inherited | No | Audit log archive retention. |
| `log.audit.compress` | boolean | `false` | No | Compresses rotated audit logs. |
| `log.audit.events.configuration` | boolean | `true` | No | Records configuration events. |
| `log.audit.events.security` | boolean | `true` | No | Records security events. |
| `log.audit.events.backup` | boolean | `true` | No | Records backup events. |
| `log.audit.events.server` | boolean | `true` | No | Records server events. |
| `log.audit.include_user_agent` | boolean | `true` | No | Includes request user-agent values in audit records. |
| `log.audit.mask_emails` | boolean | `true` | No | Masks email addresses in audit records. |
| `log.audit.token_usage` | boolean | `false` | No | Records token usage in audit events. |
| `log.syslog.enabled` | boolean | `false` | No | Enables forwarding log events to syslog. |
| `log.syslog.forward_debug` | boolean | `false` | No | Also forwards debug events to the syslog sink. |
| `log.syslog.address` | string | empty | No | Syslog host, host and port, or absolute Unix socket path; empty disables forwarding. |
| `log.syslog.transport` | string | `udp` | No | Syslog transport: UDP, TCP, or TLS. |
| `log.syslog.app_name` | string | `{project_name}` | No | Syslog APP-NAME value. |
| `log.syslog.facility` | string | `user` | No | Syslog facility. |
| `log.syslog.tls_verify_peer` | boolean | `true` | No | Verifies the syslog server certificate when TLS is used. |
| `log.syslog.tls_ca_file` | string | empty | No | CA bundle path for the syslog server. |
| `log.syslog.tls_client_cert_file` | string | empty | No | Client certificate path for mutual TLS to syslog. |
| `log.syslog.tls_client_key_file` | string | empty | No | Client private key path for mutual TLS to syslog. |
| `output.color` | string | `auto` | No | Terminal color behavior; `NO_COLOR` overrides it when non-empty. |
| `privacy.data.sold` | boolean | `false` | No | States whether personal information is sold or shared. When true, the preferences form exposes the CCPA opt-out control. |
| `privacy.data.stored_on_server` | boolean | `true` | No | States that application data is stored on the server. |
| `privacy.data.sharing` | array | built-in conditions | No | Describes conditional data sharing for analytics, email, and user-initiated actions. |
| `privacy.retention.period` | string | built-in retention notice | No | Publicly displayed data-retention description. |
| `privacy.retention.export_available` | boolean | `true` | No | Reports whether user data export is available. |
| `privacy.retention.deletion_available` | boolean | `true` | No | Reports whether user data deletion is available. |
| `privacy.cookies.essential.enabled` | boolean | `true` | No | Marks essential cookies as enabled; essential cookies cannot be disabled. |
| `privacy.cookies.essential.description` | string | built-in description | No | Description of essential cookies. |
| `privacy.cookies.preferences.enabled` | boolean | `true` | No | Enables the preferences cookie category by default. |
| `privacy.cookies.preferences.description` | string | built-in description | No | Description of preference cookies. |
| `privacy.cookies.analytics.enabled` | boolean | `true` | No | Enables the analytics cookie category by default; tracking still requires visitor consent. |
| `privacy.cookies.analytics.description` | string | built-in description | No | Description of analytics cookies. |
| `privacy.cookies.analytics.description_suffix_not_sold` | string | built-in text | No | Additional analytics description when data is not sold/shared. |
| `privacy.cookies.analytics.description_suffix_sold` | string | built-in text | No | Additional analytics description when data may be sold/shared. |
| `privacy.third_party.services` | array | `[]` | No | Declares third-party services, their purpose, data sent, and policy URL. |
| `web.headers.honor_sec_gpc` | boolean | `true` | No | Honors `Sec-GPC: 1` for the request: suppresses behavioral analytics and preference cookies, records `compliance.gpc_honored`, and shows the opt-out notice on privacy/preferences pages. |
| `web.headers.honor_dnt` | boolean | `false` | No | When enabled, honors `DNT: 1` by suppressing preference and analytics cookies and behavioral analytics, recording `compliance.dnt_honored`, and showing a notice. It does not change the visitor's data sale or sharing choice. |
| `web.hsts.enabled` | boolean | `true` | No | Enables HTTPS-only HSTS responses; omitted on HTTP. |
| `web.hsts.max_age_seconds` | integer | `63072000` | No | HSTS max-age in seconds. |
| `web.hsts.include_subdomains` | boolean | `true` | No | Adds the HSTS includeSubDomains directive. |
| `web.hsts.preload` | boolean | `true` | No | Adds the HSTS preload directive when its requirements are met. |
| `web.reports.rate_limit_per_minute` | integer | `60` | No | Weighted per-IP reports ceiling per minute across CSP, NEL, and default reports. |
| `web.reports.rate_limit_per_ip_burst` | integer | `10` | No | Weighted per-IP reports burst ceiling per ten seconds. |
| `web.csp.enabled` | boolean | `true` | No | Enables Content Security Policy. |
| `web.csp.mode` | string | automatic | No | Selects enforce or report-only mode; defaults to report-only in development/debug. |
| `web.csp.default_src_extra` | string | empty | No | Adds trusted sources to `default-src`. |
| `web.csp.script_src_extra` | string | empty | No | Adds trusted sources to `script-src`. |
| `web.csp.style_src_extra` | string | empty | No | Adds trusted sources to `style-src`. |
| `web.csp.img_src_extra` | string | empty | No | Adds trusted sources to `img-src`. |
| `web.csp.font_src_extra` | string | empty | No | Adds trusted sources to `font-src`. |
| `web.csp.connect_src_extra` | string | empty | No | Adds trusted sources to `connect-src`. |
| `web.csp.media_src_extra` | string | empty | No | Adds trusted sources to `media-src`. |
| `web.csp.worker_src_extra` | string | empty | No | Adds trusted sources to `worker-src`. |
| `web.csp.manifest_src_extra` | string | empty | No | Adds trusted sources to `manifest-src`. |
| `web.csp.frame_src_extra` | string | empty | No | Adds trusted sources to `frame-src`. |
| `web.csp.frame_ancestors_extra` | string | empty | No | Adds trusted sources to `frame-ancestors`. |
| `web.csp.base_uri_extra` | string | empty | No | Adds trusted sources to `base-uri`. |
| `web.csp.form_action_extra` | string | empty | No | Adds trusted sources to `form-action`. |
| `web.csp.object_src_extra` | string | empty | No | Adds trusted sources to `object-src`. |
| `web.csp.default_src_override` | string | empty | No | Replaces the `default-src` directive. |
| `web.csp.script_src_override` | string | empty | No | Replaces the `script-src` directive. |
| `web.csp.style_src_override` | string | empty | No | Replaces the `style-src` directive. |
| `web.csp.img_src_override` | string | empty | No | Replaces the `img-src` directive. |
| `web.csp.font_src_override` | string | empty | No | Replaces the `font-src` directive. |
| `web.csp.connect_src_override` | string | empty | No | Replaces the `connect-src` directive. |
| `web.csp.media_src_override` | string | empty | No | Replaces the `media-src` directive. |
| `web.csp.worker_src_override` | string | empty | No | Replaces the `worker-src` directive. |
| `web.csp.manifest_src_override` | string | empty | No | Replaces the `manifest-src` directive. |
| `web.csp.frame_src_override` | string | empty | No | Replaces the `frame-src` directive. |
| `web.csp.frame_ancestors_override` | string | empty | No | Replaces the `frame-ancestors` directive. |
| `web.csp.base_uri_override` | string | empty | No | Replaces the `base-uri` directive. |
| `web.csp.form_action_override` | string | empty | No | Replaces the `form-action` directive. |
| `web.csp.object_src_override` | string | empty | No | Replaces the `object-src` directive. |
| `web.csp.reports_enabled` | boolean | `true` | No | Enables browser CSP report intake. |
| `web.csp.reports_sample_rate` | number | `1.0` | No | Fraction of responses carrying report directives, from `0.0` to `1.0`. |
| `web.headers.coop` | string | `unsafe-none` | No | Sets Cross-Origin-Opener-Policy. |
| `web.headers.coep` | string | `unsafe-none` | No | Sets Cross-Origin-Embedder-Policy. |
| `web.headers.corp` | string | `cross-origin` | No | Sets Cross-Origin-Resource-Policy. |
| `web.headers.origin_agent_cluster` | boolean | `true` | No | Enables Origin-Agent-Cluster. |
| `web.headers.cross_domain_policies` | string | `none` | No | Sets the Adobe legacy cross-domain policy header. |
| `web.headers.dns_prefetch_control` | string | empty | No | Optional DNS-prefetch behavior header. |
| `web.headers.sec_fetch_validation` | boolean | `true` | No | Rejects present `Sec-Fetch-Site: cross-site` state-changing requests on frontend routes. API, compatibility routes, missing headers, and Bearer requests pass this layer. |
| `web.headers.server_timing_in_debug_only` | boolean | `true` | No | Restricts request timing details to debug mode; production responses must not expose `Server-Timing`. |
| `web.headers.clear_site_data_on_token_revocation` | boolean | `true` | No | Sends `Clear-Site-Data` when an owner token is revoked. |
| `web.headers.clear_site_data_on_consent_withdrawal` | boolean | `true` | No | Sends `Clear-Site-Data` when consent is withdrawn. |
| `web.headers.clear_site_data_execution_contexts` | boolean | `false` | No | Adds `executionContexts` to configured clear-site-data responses. |
| `web.headers.nel_enabled` | boolean | `true` | No | Enables Network Error Logging response headers. |
| `web.headers.nel_max_age_seconds` | integer | `2592000` | No | NEL policy age in seconds. |
| `web.headers.nel_include_subdomains` | boolean | `true` | No | Includes subdomains in the NEL policy. |
| `web.headers.nel_sample_rate` | number | `1.0` | No | Fraction of eligible failures sampled for NEL. |
| `web.llms.include_endpoints` | boolean | `true` | No | Generates the endpoint list in `/server/llms.txt`. |
| `web.llms.include_schemas` | boolean | `false` | No | Adds request and response schemas to `/server/llms.txt`. |
| `web.llms.custom_sections` | array | `[]` | No | Appends operator-supplied sections to `/server/llms.txt`. |

| `privacy.consent.show_until_acknowledged` | boolean | `true` | No | Compatibility setting for the required consent banner; the banner remains mandatory until a valid consent choice is recorded. |
| `privacy.consent.message` | string | built-in notice | No | Main consent text when personal data is not sold/shared; unchanged built-in text uses the translated locale. |
| `privacy.consent.message_if_sold` | string | built-in notice | No | Consent text selected when `privacy.data.sold` is true. |
| `privacy.consent.policy.text` | string | `Privacy Policy` | No | Label for the banner privacy-policy link. |
| `privacy.consent.policy.url` | string | `/server/privacy` | No | Destination for the banner privacy-policy link. |
| `privacy.consent.buttons.decline` | string | `Decline` | No | Decline action label. |
| `privacy.consent.buttons.accept` | string | `I Agree` | No | Accept action label. |
| `privacy.consent.show_preferences` | boolean | `true` | No | Displays the link that opens granular consent controls. |
| `privacy.consent.preferences_text` | string | `Manage Preferences` | No | Label for the granular consent controls link. |
| `privacy.consent.policy_text` | string | `Privacy Policy` | No | Privacy policy link label. |
| `privacy.consent.policy_url` | string | `/server/privacy` | No | Privacy policy link target. |
| `privacy.consent.policy_version` | string | `1` | No | Policy version recorded with each consent event. |
| `privacy.consent.buttons_decline` | string | `Decline` | No | Decline button text. |
| `privacy.consent.buttons_accept` | string | `I Agree` | No | Accept button text. |
| `privacy.cookies.preferences_enabled` | boolean | `true` | No | Offers the preferences cookie category. |
| `privacy.cookies.analytics_enabled` | boolean | `true` | No | Offers the analytics cookie category. |
| `web.csrf.enabled` | boolean | `true` | No | Enables double-submit CSRF validation for frontend `POST`, `PUT`, `PATCH`, and `DELETE` requests without Bearer authentication. Disable only when no browser forms exist. |
| `web.csrf.secure` | string | `auto` | No | Sets the CSRF cookie's `Secure` attribute: `auto` follows the effective request scheme; `true` always sets it; `false` omits it. |
| `web.csrf.exempt_paths` | array | `[]` | No | Glob patterns for explicitly exempt frontend paths. Backend and compatibility routes are outside CSRF scope and must not be listed. |
| `web.cors` | string or array | `*` | No | CORS policy: `*`, `fqdn`, `remote`, explicit origins, or a mix; empty disables CORS headers. |
| `page.contact.enabled` | boolean | `true` | No | Enables the contact and security-report forms and their API endpoint. |
| `page.contact.captcha` | string | `simple` | No | Challenge type: `simple`, `recaptcha`, or `hcaptcha`. The external options require site and secret keys. |
| `page.contact.captcha_site_key` | string | empty | No | Public site key for the configured external CAPTCHA provider. |
| `page.contact.captcha_secret_key` | string | empty | No | Secret key for external CAPTCHA verification; keep it private. |
| `page.contact.success_message` | string | `Thank you for your message. We'll respond soon.` | No | Message shown after successful form submission. |
| `page.contact.antispam.honeypot` | boolean | `true` | No | Enables the hidden honeypot field. |
| `page.contact.antispam.min_fill_seconds` | integer | `3` | No | Minimum form completion time. |
| `page.contact.antispam.max_age_seconds` | integer | `43200` | No | Maximum age of a submitted form challenge. |
| `page.contact.antispam.per_ip` | integer | `5` | No | Per-IP submission limit in the configured window. |
| `page.contact.antispam.per_email` | integer | `3` | No | Per-email submission limit in the configured window. |
| `page.contact.antispam.global` | integer | `60` | No | Global submission limit in the configured window. |
| `page.contact.antispam.window` | string | `1h` | No | Window for contact submission limits. |
| `page.contact.antispam.max_links` | integer | `10` | No | Maximum links allowed in a submitted message. |
| `page.contact.antispam.reject_markup` | boolean | `true` | No | Rejects markup in submitted messages. |
| `page.contact.antispam.blocked_words` | array | `[]` | No | Words that cause a message to be rejected. |
| `page.contact.antispam.blocked_email_domains` | array | `[]` | No | Email domains that cause a message to be rejected. |
| `page.contact.antispam.strikes` | integer | `3` | No | Rejected submissions before a temporary ban. |
| `page.contact.antispam.ban_hours` | integer | `24` | No | Duration of a contact-form temporary ban. |
| `page.contact.antispam.review_min_seconds` | integer | `2` | No | Minimum review timing bound. |
| `page.contact.antispam.review_max_seconds` | integer | `900` | No | Maximum review timing bound. |
| `page.contact.antispam.duplicate_window_hours` | integer | `24` | No | Duplicate-message suppression window. |
| `page.help.content` | string | empty | No | Optional content for the public help page. |
| `page.help.mcp` | string | built-in Citylist tool guidance | No | Guidance included with the MCP tool descriptions. |
| `contact.admin.email` | string | `webmaster@{fqdn}` | No | Server-internal RFC 2142 webmaster recipient; empty is treated as unset. |
| `contact.security.email` | string | `security@{fqdn}` | No | Security contact and default security-report recipient. |
| `contact.abuse.email` | string | empty | No | Abuse-report recipient. |
| `contact.general.email` | string | empty | No | General contact recipient. |
| `contact.dpo.name` | string | empty | No | Optional public data-protection contact name. |
| `contact.dpo.email` | string | empty | No | Optional public data-protection contact address. |
| `contact.admin.webhooks_telegram` | string | empty | No | telegram webhook URL for admin notifications. |
| `contact.admin.webhooks_telegram_secret` | string | generated when its webhook URL is set | No | Generated per-webhook signing secret for telegram admin notifications; stored in `secrets.yml`. |
| `contact.admin.webhooks_discord` | string | empty | No | discord webhook URL for admin notifications. |
| `contact.admin.webhooks_discord_secret` | string | generated when its webhook URL is set | No | Generated per-webhook signing secret for discord admin notifications; stored in `secrets.yml`. |
| `contact.admin.webhooks_slack` | string | empty | No | slack webhook URL for admin notifications. |
| `contact.admin.webhooks_slack_secret` | string | generated when its webhook URL is set | No | Generated per-webhook signing secret for slack admin notifications; stored in `secrets.yml`. |
| `contact.admin.webhooks_generic` | string | empty | No | generic webhook URL for admin notifications. |
| `contact.admin.webhooks_generic_secret` | string | generated when its webhook URL is set | No | Generated per-webhook signing secret for generic admin notifications; stored in `secrets.yml`. |
| `contact.security.webhooks_telegram` | string | empty | No | telegram webhook URL for security notifications. |
| `contact.security.webhooks_telegram_secret` | string | generated when its webhook URL is set | No | Generated per-webhook signing secret for telegram security notifications; stored in `secrets.yml`. |
| `contact.security.webhooks_discord` | string | empty | No | discord webhook URL for security notifications. |
| `contact.security.webhooks_discord_secret` | string | generated when its webhook URL is set | No | Generated per-webhook signing secret for discord security notifications; stored in `secrets.yml`. |
| `contact.security.webhooks_slack` | string | empty | No | slack webhook URL for security notifications. |
| `contact.security.webhooks_slack_secret` | string | generated when its webhook URL is set | No | Generated per-webhook signing secret for slack security notifications; stored in `secrets.yml`. |
| `contact.security.webhooks_generic` | string | empty | No | generic webhook URL for security notifications. |
| `contact.security.webhooks_generic_secret` | string | generated when its webhook URL is set | No | Generated per-webhook signing secret for generic security notifications; stored in `secrets.yml`. |
| `contact.abuse.webhooks_telegram` | string | empty | No | telegram webhook URL for abuse notifications. |
| `contact.abuse.webhooks_telegram_secret` | string | generated when its webhook URL is set | No | Generated per-webhook signing secret for telegram abuse notifications; stored in `secrets.yml`. |
| `contact.abuse.webhooks_discord` | string | empty | No | discord webhook URL for abuse notifications. |
| `contact.abuse.webhooks_discord_secret` | string | generated when its webhook URL is set | No | Generated per-webhook signing secret for discord abuse notifications; stored in `secrets.yml`. |
| `contact.abuse.webhooks_slack` | string | empty | No | slack webhook URL for abuse notifications. |
| `contact.abuse.webhooks_slack_secret` | string | generated when its webhook URL is set | No | Generated per-webhook signing secret for slack abuse notifications; stored in `secrets.yml`. |
| `contact.abuse.webhooks_generic` | string | empty | No | generic webhook URL for abuse notifications. |
| `contact.abuse.webhooks_generic_secret` | string | generated when its webhook URL is set | No | Generated per-webhook signing secret for generic abuse notifications; stored in `secrets.yml`. |
| `contact.general.webhooks_telegram` | string | empty | No | telegram webhook URL for general notifications. |
| `contact.general.webhooks_telegram_secret` | string | generated when its webhook URL is set | No | Generated per-webhook signing secret for telegram general notifications; stored in `secrets.yml`. |
| `contact.general.webhooks_discord` | string | empty | No | discord webhook URL for general notifications. |
| `contact.general.webhooks_discord_secret` | string | generated when its webhook URL is set | No | Generated per-webhook signing secret for discord general notifications; stored in `secrets.yml`. |
| `contact.general.webhooks_slack` | string | empty | No | slack webhook URL for general notifications. |
| `contact.general.webhooks_slack_secret` | string | generated when its webhook URL is set | No | Generated per-webhook signing secret for slack general notifications; stored in `secrets.yml`. |
| `contact.general.webhooks_generic` | string | empty | No | generic webhook URL for general notifications. |
| `contact.general.webhooks_generic_secret` | string | generated when its webhook URL is set | No | Generated per-webhook signing secret for generic general notifications; stored in `secrets.yml`. |
| `notify.email.smtp_host` | string | empty | No | SMTP relay hostname; empty enables configured autodetection. |
| `notify.email.smtp_port` | integer | `587` | No | SMTP relay port. |
| `notify.email.smtp_username` | string | empty | No | SMTP authentication username. |
| `notify.email.smtp_password` | string | empty | No | SMTP authentication password, stored in `secrets.yml`. |
| `notify.email.smtp_tls` | string | `auto` | No | SMTP transport security: `auto`, `starttls`, `tls`, or `none`. |
| `notify.webui.position` | string | `top-right` | No | Position of public toast notifications. |
| `notify.webui.duration` | integer | `3` seconds | No | Success/info toast duration; zero requires manual dismissal. |
| `notify.webui.warning_duration` | integer | `5` seconds | No | Warning toast duration; zero requires manual dismissal. |
| `notify.email.from_name` | string | empty | No | Sender display name for outbound notification mail; empty uses the application title. |
| `notify.email.from_email` | string | empty | No | Sender address for outbound notification mail; empty uses `no-reply@{fqdn}`. |
| `notify.email.reply_to` | string | empty | No | Reply-To address for outbound mail; empty omits the header. |
| `notify.email.events_startup` | boolean | `false` | No | Sends operator email when the server starts. |
| `notify.email.events_shutdown` | boolean | `false` | No | Sends operator email when the server shuts down. |
| `notify.email.events_backup_complete` | boolean | `false` | No | Sends operator email after a successful backup. |
| `notify.email.events_backup_failed` | boolean | `true` | No | Sends operator email after a failed backup. |
| `notify.email.events_ssl_expiring` | boolean | `true` | No | Sends certificate expiry warnings at 7, 3, and 1 day. |
| `notify.email.events_ssl_renewed` | boolean | `false` | No | Sends operator email after successful certificate renewal. |
| `notify.email.events_ssl_renewal_failed` | boolean | `true` | No | Sends operator email after failed certificate renewal. |
| `notify.email.events_security_alert` | boolean | `true` | No | Sends operator email for security alerts. |
| `notify.email.events_scheduler_error` | boolean | `true` | No | Sends operator email for scheduler errors. |
| `notify.email.events_update_available` | boolean | `false` | No | Sends operator email when an update is available. |
| `notify.email.events_update_installed` | boolean | `true` | No | Sends operator email after an update is installed. |
| `notify.email.events_update_failed` | boolean | `true` | No | Sends operator email after an update fails. |
| `notify.email.events_update_staged` | boolean | `true` | No | Sends operator email when an update is staged. |
| `notify.email.events_ip_blocked` | boolean | `false` | No | Sends operator email for an IP block outside abuse-detection blocks. |
| `notify.database_error.enabled` | boolean | `true` | No | Enables database failure probes and alerts. |
| `notify.database_error.failures` | integer | `3` | No | Consecutive failures required before alerting. |
| `notify.database_error.repeat` | string | `24h` | No | Minimum interval before repeating an unresolved database alert. |
| `notify.disk_low.enabled` | boolean | `true` | No | Enables scheduled low disk capacity checks. |
| `notify.disk_low.threshold_percent` | integer | `85` | No | Disk usage percentage that triggers low space notification. |
| `notify.disk_low.repeat` | string | `24h` | No | Minimum interval before repeating an unresolved low disk alert. |
| `token.cookie_max_age` | string | `1y` | No | Lifetime of the browser's primary owner-token cookie; valid uses refresh the expiry. |
| `token.max_linked` | integer | `25` | No | Maximum active linked API tokens for one owner. |
| `token.idle_purge_days` | integer | `0` | No | Disabled by default; when positive, purges owners with no resources after that many idle days. |
| `web.ui.theme` | string | `dark` | No | The configuration value is stored, but the current browser theme form reads the visitor's `theme` cookie instead. |
| `web.announcements.enabled` | boolean | `true` | No | Enables scheduled server-rendered site banners. |
| `web.announcements.messages` | array | `[]` | No | Ordered notices with `id`, `type`, `title`, `message`, optional RFC3339 `start`/`end`, and `dismissible`. Dismissals are stored in a visitor cookie. |
| `web.robots.allow` | array | `[/, /api]` | No | Paths emitted as `Allow` entries in `/robots.txt`. |
| `web.robots.deny` | array | `[/debug]` | No | Paths emitted as `Disallow` entries in `/robots.txt`. |
| `branding.title` | string | `citylist` | No | Display name used in the page title, shared header, footer, manifest, Swagger UI, and syndication channels. |
| `branding.tagline` | string | empty | No | Optional text appended to the configured page title. |
| `branding.description` | string | built-in Citylist description | No | Description used in generated SEO metadata and RSS channel metadata. |
| `branding.content.header.format` | string | empty | No | Content format for the optional shared page header. |
| `branding.content.header.body` | string/object | empty | No | Optional sanitized content added to the shared page header. |
| `branding.content.footer.format` | string | empty | No | Content format for the optional footer. |
| `branding.content.footer.body` | string/object | empty | No | Optional content used in place of the built-in footer branding block. |
| `branding.content.about.format` | string | empty | No | Content format for the About page extension. |
| `branding.content.about.body` | string/object | empty | No | Optional language-aware About content extending built-in content. |
| `branding.content.privacy.format` | string | empty | No | Content format for the privacy page extension. |
| `branding.content.privacy.body` | string/object | empty | No | Optional language-aware privacy content extending built-in content. |
| `branding.content.terms.format` | string | empty | No | Content format for the terms page. |
| `branding.content.terms.body` | string/object | empty | No | Optional language-aware content replacing the built-in terms text. |
| `seo.keywords` | array | `[]` | No | Optional generated keywords metadata. |
| `seo.author` | string | empty | No | Optional generated author metadata. |
| `seo.title_separator` | string | ` - ` | No | Separator between the configured title and tagline; values longer than eight characters reset to the default. |
| `seo.meta_tags` | object | `{}` | No | Up to 20 additional metadata names and values. Invalid names and generated names are ignored; values are HTML-escaped. |
| `seo.canonical` | string | empty | No | Optional absolute HTTPS origin for canonical and OpenGraph URLs. The request path is appended. |
| `seo.noindex` | boolean | `false` | No | Marks all pages `noindex,nofollow` and sets `X-Robots-Tag`; otherwise only registered public pages are indexable. |
| `seo.opengraph.enabled` | boolean | `true` | No | Enables OpenGraph metadata. |
| `seo.opengraph.type` | string | `website` | No | OpenGraph object type. |
| `seo.opengraph.site_name` | string | empty | No | Optional OpenGraph site name. |
| `seo.twitter.enabled` | boolean | `true` | No | Enables Twitter card metadata. |
| `seo.twitter.card` | string | `summary_large_image` | No | Twitter card type; invalid values reset to this default. |
| `seo.twitter.creator` | string | empty | No | Optional Twitter creator handle. |
| `seo.og_image` | string | empty | No | Optional social card image URL or local asset; invalid values use the embedded fallback. |
| `seo.twitter_handle` | string | empty | No | Optional site social handle. |
| `seo.verification.google` | string | empty | No | Google site ownership verification value. |
| `seo.verification.bing` | string | empty | No | Bing site ownership verification value. |
| `seo.verification.yandex` | string | empty | No | Yandex site ownership verification value. |
| `seo.verification.baidu` | string | empty | No | Baidu site ownership verification value. |
| `seo.verification.pinterest` | string | empty | No | Pinterest site ownership verification value. |
| `seo.verification.facebook` | string | empty | No | Facebook site ownership verification value. |
| `seo.verification.custom` | array | `[]` | No | Additional validated verification meta tags with name or property and content. |
| `seo.sitemap.max_urls` | integer | `50000` | No | Maximum public frontend URLs emitted by `/sitemap.xml`; values outside 1–50,000 reset to the default. |
| `seo.sitemap.include_images` | boolean | `false` | No | Adds the configured OpenGraph image URL to each sitemap page entry when available. |
| `seo.feed.max_items` | integer | `50` | No | Maximum recent public items per Atom/RSS feed; values outside 1–200 reset to the default. Citylist currently has no per-item public pages, so both feeds are valid and empty. |
| `seo.feed.title` | string | empty | No | Optional title shared by the Atom and RSS channels. |
| `web.ui.accent` | string | empty | No | Optional `#RRGGBB` accent. A valid value generates `/static/css/accent.css`, with theme-specific colors adjusted for 4.5:1 contrast. |
| `branding.favicon`, `branding.logo` | string | empty | No | Optional HTTPS URL, supported `data:` URI, or file name under `{data_dir}/assets/`; local files are limited to 2 MiB and data URIs to 256 KiB. Remote images are fetched over HTTPS with SSRF protections, cached privately under the configured cache directory, and refreshed every 24 hours; cached images remain available if a refresh fails. |
| `web.security.report_url` | string | GitHub private reporting URL | No | Primary security-report destination used by the security page and `security.txt`. |
| `web.security.contact` | string | `security@{fqdn}` | No | Configured security contact used by the security page and `security.txt`; falls back to `contact.security.email`. |
| `web.security.expires` | string | `{1year}` | No | Expiry value for `security.txt`; invalid values fall back to one year from the current time. |
| `web.security.policy` | string | empty | No | Optional Markdown replacement for the built-in disclosure policy. Rendered links and markup are sanitized. |
| `web.security.keyservers` | array | `[]` | No | OpenPGP keyservers used by key publication/rotation maintenance. |
| `web.security.publish_pgp_key` | boolean | `true` | No | Enables `/.well-known/pgp-key.asc` and the `Encryption` line when a keypair exists. |
| `maintenance.self_healing.retry_interval` | string | `30s` | No | Time between recovery attempts; validated to be at least 10 seconds. |
| `maintenance.self_healing.max_attempts` | integer | `0` | No | Failed recovery attempts before retries stop; zero retries indefinitely. |
| `maintenance.cleanup.disk_threshold` | integer | `90` | No | Disk usage percentage that starts log, project temporary directory, and backup retention cleanup. |
| `maintenance.cleanup.log_retention_days` | integer | `7` | No | Age after which inactive regular log files can be removed during disk pressure cleanup. |
| `maintenance.notify.on_enter` | boolean | `true` | No | Enables operator notification when maintenance starts. |
| `maintenance.notify.on_exit` | boolean | `true` | No | Enables operator notification when maintenance ends. |
| `scheduler.ssl_renewal.schedule` | string | `0 3 * * *` | No | Schedule for the `ssl_renewal` task. |
| `scheduler.ssl_renewal.enabled` | boolean | `true` | No | Enables the `ssl_renewal` task. |
| `scheduler.ssl_renewal.retry_on_fail` | boolean | `false` | No | Retries `ssl_renewal` after failure when enabled. |
| `scheduler.ssl_renewal.retry_delay` | string | `` | No | Delay before retrying `ssl_renewal`; used only when retry is enabled. |
| `scheduler.ssl_renewal.timeout` | string | `1h` | No | Execution timeout for `ssl_renewal`; its lease is twice this value, with a ten-minute minimum. |
| `scheduler.geoip_update.schedule` | string | `0 3 * * 0` | No | Schedule for the `geoip_update` task. |
| `scheduler.geoip_update.enabled` | boolean | `true` | No | Enables the `geoip_update` task. |
| `scheduler.geoip_update.retry_on_fail` | boolean | `false` | No | Retries `geoip_update` after failure when enabled. |
| `scheduler.geoip_update.retry_delay` | string | `` | No | Delay before retrying `geoip_update`; used only when retry is enabled. |
| `scheduler.geoip_update.timeout` | string | `1h` | No | Execution timeout for `geoip_update`; its lease is twice this value, with a ten-minute minimum. |
| `scheduler.blocklist_update.schedule` | string | `0 4 * * *` | No | Schedule for the `blocklist_update` task. |
| `scheduler.blocklist_update.enabled` | boolean | `true` | No | Enables the `blocklist_update` task. |
| `scheduler.blocklist_update.retry_on_fail` | boolean | `true` | No | Retries `blocklist_update` after failure when enabled. |
| `scheduler.blocklist_update.retry_delay` | string | `1h` | No | Delay before retrying `blocklist_update`; used only when retry is enabled. |
| `scheduler.blocklist_update.timeout` | string | `1h` | No | Execution timeout for `blocklist_update`; its lease is twice this value, with a ten-minute minimum. |
| `scheduler.security_cleanup.schedule` | string | `30 3 * * *` | No | Schedule for the `security_cleanup` task. |
| `scheduler.security_cleanup.enabled` | boolean | `true` | No | Enables the `security_cleanup` task. |
| `scheduler.security_cleanup.retry_on_fail` | boolean | `false` | No | Retries `security_cleanup` after failure when enabled. |
| `scheduler.security_cleanup.retry_delay` | string | `` | No | Delay before retrying `security_cleanup`; used only when retry is enabled. |
| `scheduler.security_cleanup.timeout` | string | `1h` | No | Execution timeout for `security_cleanup`; its lease is twice this value, with a ten-minute minimum. |
| `scheduler.keyserver_retry.schedule` | string | `@every 15m` | No | Schedule for the `keyserver_retry` task. |
| `scheduler.keyserver_retry.enabled` | boolean | `true` | No | Enables the `keyserver_retry` task. |
| `scheduler.keyserver_retry.retry_on_fail` | boolean | `false` | No | Retries `keyserver_retry` after failure when enabled. |
| `scheduler.keyserver_retry.retry_delay` | string | `` | No | Delay before retrying `keyserver_retry`; used only when retry is enabled. |
| `scheduler.keyserver_retry.timeout` | string | `1h` | No | Execution timeout for `keyserver_retry`; its lease is twice this value, with a ten-minute minimum. |
| `scheduler.cve_update.schedule` | string | `0 5 * * *` | No | Schedule for the `cve_update` task. |
| `scheduler.cve_update.enabled` | boolean | `true` | No | Enables the `cve_update` task. |
| `scheduler.cve_update.retry_on_fail` | boolean | `true` | No | Retries `cve_update` after failure when enabled. |
| `scheduler.cve_update.retry_delay` | string | `1h` | No | Delay before retrying `cve_update`; used only when retry is enabled. |
| `scheduler.cve_update.timeout` | string | `1h` | No | Execution timeout for `cve_update`; its lease is twice this value, with a ten-minute minimum. |
| `scheduler.update_check.schedule` | string | `0 6 * * *` | No | Schedule for the `update_check` task. |
| `scheduler.update_check.enabled` | boolean | `true` | No | Enables the `update_check` task. |
| `scheduler.update_check.retry_on_fail` | boolean | `false` | No | Retries `update_check` after failure when enabled. |
| `scheduler.update_check.retry_delay` | string | `` | No | Delay before retrying `update_check`; used only when retry is enabled. |
| `scheduler.update_check.timeout` | string | `1h` | No | Execution timeout for `update_check`; its lease is twice this value, with a ten-minute minimum. |
| `scheduler.token_cleanup.schedule` | string | `@every 15m` | No | Schedule for the `token_cleanup` task. |
| `scheduler.token_cleanup.enabled` | boolean | `true` | No | Enables the `token_cleanup` task. |
| `scheduler.token_cleanup.retry_on_fail` | boolean | `false` | No | Retries `token_cleanup` after failure when enabled. |
| `scheduler.token_cleanup.retry_delay` | string | `` | No | Delay before retrying `token_cleanup`; used only when retry is enabled. |
| `scheduler.token_cleanup.timeout` | string | `1h` | No | Execution timeout for `token_cleanup`; its lease is twice this value, with a ten-minute minimum. |
| `scheduler.log_rotation.schedule` | string | `0 0 * * *` | No | Schedule for the `log_rotation` task. |
| `scheduler.log_rotation.enabled` | boolean | `true` | No | Enables the `log_rotation` task. |
| `scheduler.log_rotation.retry_on_fail` | boolean | `false` | No | Retries `log_rotation` after failure when enabled. |
| `scheduler.log_rotation.retry_delay` | string | `` | No | Delay before retrying `log_rotation`; used only when retry is enabled. |
| `scheduler.log_rotation.timeout` | string | `1h` | No | Execution timeout for `log_rotation`; its lease is twice this value, with a ten-minute minimum. |
| `scheduler.backup_daily.schedule` | string | `0 2 * * *` | No | Schedule for the `backup_daily` task. |
| `scheduler.backup_daily.enabled` | boolean | `true` | No | Enables the `backup_daily` task. |
| `scheduler.backup_daily.retry_on_fail` | boolean | `false` | No | Retries `backup_daily` after failure when enabled. |
| `scheduler.backup_daily.retry_delay` | string | `` | No | Delay before retrying `backup_daily`; used only when retry is enabled. |
| `scheduler.backup_daily.timeout` | string | `1h` | No | Execution timeout for `backup_daily`; its lease is twice this value, with a ten-minute minimum. |
| `scheduler.backup_hourly.schedule` | string | `@hourly` | No | Schedule for the `backup_hourly` task. |
| `scheduler.backup_hourly.enabled` | boolean | `false` | No | Enables the `backup_hourly` task. |
| `scheduler.backup_hourly.retry_on_fail` | boolean | `false` | No | Retries `backup_hourly` after failure when enabled. |
| `scheduler.backup_hourly.retry_delay` | string | `` | No | Delay before retrying `backup_hourly`; used only when retry is enabled. |
| `scheduler.backup_hourly.timeout` | string | `1h` | No | Execution timeout for `backup_hourly`; its lease is twice this value, with a ten-minute minimum. |
| `scheduler.disk_check.schedule` | string | `@every 5m` | No | Schedule for the `disk_check` task. |
| `scheduler.disk_check.enabled` | boolean | `true` | No | Enables the `disk_check` task. |
| `scheduler.disk_check.retry_on_fail` | boolean | `false` | No | Retries `disk_check` after failure when enabled. |
| `scheduler.disk_check.retry_delay` | string | `` | No | Delay before retrying `disk_check`; used only when retry is enabled. |
| `scheduler.disk_check.timeout` | string | `1h` | No | Execution timeout for `disk_check`; its lease is twice this value, with a ten-minute minimum. |
| `scheduler.healthcheck_self.schedule` | string | `@every 5m` | No | Schedule for the `healthcheck_self` task. |
| `scheduler.healthcheck_self.enabled` | boolean | `true` | No | Enables the `healthcheck_self` task. |
| `scheduler.healthcheck_self.retry_on_fail` | boolean | `false` | No | Retries `healthcheck_self` after failure when enabled. |
| `scheduler.healthcheck_self.retry_delay` | string | `` | No | Delay before retrying `healthcheck_self`; used only when retry is enabled. |
| `scheduler.healthcheck_self.timeout` | string | `1h` | No | Execution timeout for `healthcheck_self`; its lease is twice this value, with a ten-minute minimum. |
| `scheduler.database_check.schedule` | string | `@every 1m` | No | Schedule for the `database_check` task. |
| `scheduler.database_check.enabled` | boolean | `true` | No | Enables the `database_check` task. |
| `scheduler.database_check.retry_on_fail` | boolean | `false` | No | Retries `database_check` after failure when enabled. |
| `scheduler.database_check.retry_delay` | string | `` | No | Delay before retrying `database_check`; used only when retry is enabled. |
| `scheduler.database_check.timeout` | string | `1h` | No | Execution timeout for `database_check`; its lease is twice this value, with a ten-minute minimum. |
| `scheduler.tor_health.schedule` | string | `@every 10m` | No | Schedule for the `tor_health` task. |
| `scheduler.tor_health.enabled` | boolean | `true` | No | Enables the `tor_health` task. |
| `scheduler.tor_health.retry_on_fail` | boolean | `false` | No | Retries `tor_health` after failure when enabled. |
| `scheduler.tor_health.retry_delay` | string | `` | No | Delay before retrying `tor_health`; used only when retry is enabled. |
| `scheduler.tor_health.timeout` | string | `1h` | No | Execution timeout for `tor_health`; its lease is twice this value, with a ten-minute minimum. |
| `scheduler.i2p_health.schedule` | string | `@every 10m` | No | Schedule for the `i2p_health` task. |
| `scheduler.i2p_health.enabled` | boolean | `true` | No | Enables the `i2p_health` task. |
| `scheduler.i2p_health.retry_on_fail` | boolean | `false` | No | Retries `i2p_health` after failure when enabled. |
| `scheduler.i2p_health.retry_delay` | string | `` | No | Delay before retrying `i2p_health`; used only when retry is enabled. |
| `scheduler.i2p_health.timeout` | string | `1h` | No | Execution timeout for `i2p_health`; its lease is twice this value, with a ten-minute minimum. |
| `scheduler.dataset_health.schedule` | string | `@every 60s` | No | Schedule for the `dataset_health` task. |
| `scheduler.dataset_health.enabled` | boolean | `true` | No | Enables the `dataset_health` task. |
| `scheduler.dataset_health.retry_on_fail` | boolean | `false` | No | Retries `dataset_health` after failure when enabled. |
| `scheduler.dataset_health.retry_delay` | string | `` | No | Delay before retrying `dataset_health`; used only when retry is enabled. |
| `scheduler.dataset_health.timeout` | string | `1h` | No | Execution timeout for `dataset_health`; its lease is twice this value, with a ten-minute minimum. |
| `scheduler.maintenance_health.schedule` | string | `@every 10s` | No | Schedule for the `maintenance_health` task. |
| `scheduler.maintenance_health.enabled` | boolean | `true` | No | Enables the `maintenance_health` task. |
| `scheduler.maintenance_health.retry_on_fail` | boolean | `false` | No | Retries `maintenance_health` after failure when enabled. |
| `scheduler.maintenance_health.retry_delay` | string | `` | No | Delay before retrying `maintenance_health`; used only when retry is enabled. |
| `scheduler.maintenance_health.timeout` | string | `1h` | No | Execution timeout for `maintenance_health`; its lease is twice this value, with a ten-minute minimum. |
| `backup.encryption_password` | string | empty | No | Optional backup encryption password, stored encrypted in `secrets.yml`. |
| `backup.encryption.password` | string | empty | No | Optional backup encryption password, stored in `secrets.yml`. |
| `backup.encryption.enabled` | boolean | derived | No | Read-only effective flag; true exactly when an encryption password is configured. |
| `backup.retention.max_backups` | integer | `1` | No | Maximum retained backups. |
| `backup.retention.keep_weekly` | integer | `0` | No | Number of weekly backups to retain. |
| `backup.retention.keep_monthly` | integer | `0` | No | Number of monthly backups to retain. |
| `backup.retention.keep_yearly` | integer | `0` | No | Number of yearly backups to retain. |
| `backup.retention.max_total_size` | string | `10%` | No | Maximum total size for retained backups. |
| `backup.disk_threshold` | integer | `90` | No | Disk usage percentage that starts backup cleanup. |
| `restore.max_archive_size` | string | `1G` | No | Maximum backup archive size accepted for restore. |
| `restore.max_expanded_size` | string | `4G` | No | Maximum expanded restore size. |
| `restore.max_files` | integer | `10000` | No | Maximum number of files accepted in a restore archive. |
| `restore.max_file_size` | string | `512M` | No | Maximum individual file size accepted in a restore archive. |
| `restore.max_ratio` | integer | `100` | No | Maximum archive expansion ratio. |
| `restore.max_path_length` | integer | `4096` | No | Maximum archive entry path length in bytes. |
| `proxy.trusted` | array | `[]` | No | Additional trusted proxy IP addresses and CIDR ranges. |
| `proxy.ip_header` | string | `auto` | No | Header used to identify the client IP address. |
| `url_detection.learning` | boolean | `true` | No | Enables learning hostnames from trusted proxy requests. |
| `url_detection.min_samples` | integer | `3` | No | Trusted-proxy samples required before accepting a learned host. |
| `url_detection.sample_window` | string | `5m` | No | Time window for hostname pattern analysis. |
| `url_detection.log_changes` | boolean | `true` | No | Logs learned hostname changes. |
| `url_detection.live_reload` | boolean | `true` | No | Applies learned hostname changes without restart. |
| `tor.enabled` | boolean | `true` | No | Starts the Tor hidden service when the Tor binary is available. |
| `tor.contact_email` | string | empty | No | Optional contact address shown on Tor responses. |
| `tor.expose` | boolean | `false` | No | Publishes the `.onion` address in autodiscovery. |
| `i2p.expose` | boolean | `false` | No | Publishes the `.b32.i2p` address in autodiscovery. |
| `geoip.deny_countries` | array | `[]` | No | ISO country codes denied by GeoIP policy. |
| `geoip.allow_countries` | array | `[]` | No | ISO country codes allowed by GeoIP policy; takes precedence over deny. |
| `geoip.unknown_behavior` | string | `allow` | No | Behavior for successful GeoIP lookups that return no country: `allow` or `block`. |
| `geoip.tor_behavior` | string | `allow` | No | Behavior for Tor requests: `allow` or `block`. |
| `geoip.content_restrictions` | object | `{}` | No | Maps ISO country codes to restricted content identifiers. |
| `geoip.presets` | object | `{}` | No | Named country lists reusable by allow and deny policies. |
| `third_party.maps.enabled` | boolean | `false` | No | Enables the map tile integration. |
| `third_party.maps.provider` | string | `openstreetmap` | No | Map tile provider: `openstreetmap` or `custom`. |
| `third_party.maps.tile_url` | string | `https://tile.openstreetmap.org/{z}/{x}/{y}.png` | No | Tile URL template. |
| `third_party.maps.attribution` | string | `© OpenStreetMap contributors` | No | Attribution shown with map tiles. |
| `third_party.maps.proxy` | boolean | `false` | No | Proxies tile requests through the server, including for Tor and I2P visitors. |
| `third_party.maps.geocoder_url` | string | `https://nominatim.openstreetmap.org` | No | Geocoder service URL. |

### Metrics endpoints

Metrics remain internal operational endpoints and are not advertised by the public API. Each service uses its own bearer token from `secrets.yml`:

| Endpoint | Response | Token |
|---|---|---|
| `/server/metrics` and `/server/metrics/prometheus` | Prometheus text exposition | `metrics.prometheus.token` |
| `/server/metrics/grafana` | Importable Grafana 12+ dashboard JSON (`schemaVersion` 42) | `metrics.grafana.token` |
| `/server/metrics/loki` | Recent bounded Loki-compatible JSON log stream | `metrics.loki.token.pull` |

The same handlers are mounted at `/api/{api_version}/server/metrics[/{service}]` and `/api/metrics[/{service}]`. When `metrics.root.enabled` is true, they are also mounted at `/metrics[/{service}]`. These aliases respond directly and do not redirect. Send credentials only in `Authorization: Bearer <token>`; query-string tokens are not accepted. Set `metrics.allow_unauthenticated: true` only when network controls already restrict all metrics routes to trusted monitoring systems.

`tracking` configures an optional browser analytics provider. Supported types include Google Analytics, Matomo/Piwik, Open Web Analytics, Fathom, Plausible, Umami, Simple Analytics, and Cloudflare Web Analytics. The provider-specific `id` and, where applicable, `url` are configured in `server.d/privacy.yml`. Tracking remains disabled unless the provider and analytics cookie category are enabled and the visitor grants analytics consent; GPC, CCPA opt-out, Tor, and I2P requests suppress it. The privacy page reports the configured provider. Provider requests leave the visitor’s browser when tracking is allowed.

### Effective default settings

The block is a merged reference view of the defaults; it is not a literal `server.yml`. Citylist also has additional empty contact-recipient and SMTP fields listed in the reference below. `server.yml` holds this node's listener, identity, database, cache, SSL, and trusted-proxy settings. Any setting may be placed in server.yml or a drop-in; a higher drop-in overrides the base file key by key.

```yaml
server:
  port: ""
  fqdn: ""
  address: "[::]"
  baseurl: /
  mode: production
  api_version: v1

db:
  driver: sqlite
  pool:
    max_open: 25
    max_idle: 5
    max_lifetime: 5m
    max_idle_time: 1m

healthz:
  root:
    enabled: false

metrics:
  enabled: true
  root:
    enabled: true
  include_system: true
  include_runtime: true
  loki:
    max_entries: 1000
    max_age: 1h
  duration_buckets: [0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10]
  size_buckets: [100, 1000, 10000, 100000, 1000000, 10000000]

log:
  level: info
  defaults:
    rotate: weekly,50MB
    keep: none
  access:
    type: apache
    rotate: monthly
  server:
    type: text
  error:
    type: text

privacy:
  data:
    sold: false
  consent:
    show_until_acknowledged: true
    message: "In accordance with the EU GDPR law this message is being displayed. We use cookies for essential site functionality and, with your consent, for preferences and analytics. Your data is stored on our servers and is never sold."
    message_if_sold: "In accordance with the EU GDPR law this message is being displayed. We use cookies for essential site functionality and, with your consent, for preferences and analytics. Your data may be shared with or sold to third parties as described in our Privacy Policy."
    policy:
      text: Privacy Policy
      url: /server/privacy
    buttons:
      decline: Decline
      accept: I Agree
    show_preferences: true
    preferences_text: Manage Preferences

web:
  cors:
    allowed_origins: ["*"]
    allow_credentials: false
    max_age: 86400
  csrf:
    enabled: true
    secure: auto
  ui:
    theme: dark
  hsts:
    enabled: true
    max_age_seconds: 63072000
    include_subdomains: true
    preload: true

contact:
  security:
    email: security@{fqdn}
  dpo:
    name: ""
    email: ""

page:
  contact:
    enabled: true
    captcha: simple

notify:
  webui:
    position: top-right
    duration: 3
    warning_duration: 5
  email:
    smtp:
      host: ""
      port: 587
      username: ""
      tls: auto
    from:
      name: ""
      email: ""
    events:
      ssl_expiring: true
      ssl_renewed: false
      ssl_renewal_failed: true
```

The optional CLI download settings can be placed in `server.yml` or any operator-managed drop-in:

```yaml
cli:
  binary_download:
    dir: "{data_dir}/cli"
    require_auth: false
```

The `?lang=` query parameter selects a supported language for the current request and saves it in the `lang` cookie for one year only when preference-cookie consent is enabled. Subsequent requests use that choice until it is cleared or changed in `/server/preferences`. Without an allowed saved selection, language detection uses the best supported `Accept-Language` match, then `i18n.default_language`. `i18n` has two settings: `default_language` and `available_languages`; the cookie name (`lang`) and one-year lifetime are fixed. Locale catalogs provide date, time, and datetime layouts plus optional day-period and digit maps. User-facing timestamps use the configured IANA `TZ` environment value or `America/New_York` by default; Tor responses always format them in UTC.

### Configuration drop-ins

Citylist merges built-in defaults, `server.yml`, `.yml` and `.yaml` files in `server.d/` in byte-wise filename order, `secrets.yml`, every-start environment variables, and command-line flags. Higher layers override lower layers key by key; `secrets.yml` is the credential layer, and for non-credential settings drop-ins override `server.yml`. Nested maps merge by key; a scalar or list replaces the earlier value, and lists are never appended. Missing and `null` values do not override a lower layer. Empty values also fall through unless that setting defines an empty value. Hidden files, backups, other extensions, and subdirectories are ignored. Symlinked drop-ins are read through their links. The directory is private (`0700`) and drop-in files are private (`0600`).

For example, if `server.yml` sets `server.port` to `64001`, `server.d/20-listener.yml` sets it to `64002`, and `PORT` is `64003`, the effective port is `64003`. A `--port 64004` flag overrides all three. Remove the higher-precedence value to let the next layer take effect.

Settings stay in the file where the operator places them; Citylist does not split or move settings between `server.yml` and drop-ins. For example, an operator may keep overlay settings in `server.d/i2p.yml`:

```yaml
server:
  i2p:
    enabled: false
```

The persistent scheduler registers `ssl_renewal`, `geoip_update`, `blocklist_update`, `security_cleanup`, `keyserver_retry`, `cve_update`, `update_check`, `token_cleanup`, `log_rotation`, `backup_daily`, `backup_hourly`, `disk_check`, `database_check`, `healthcheck_self`, `dataset_health`, and `maintenance_health`. `dataset_health` refreshes registered dataset checks every 60 seconds. `maintenance_health` checks recovery every 10 seconds and cannot be disabled or rescheduled; recovery attempts follow `maintenance.self_healing.retry_interval`. `database_check` probes both database handles at `notify.database_error.check_interval`; its threshold and repeat interval control operator alerts. `keyserver_retry` checks durable retry state every 15 minutes and makes no network request until an attempt is due. Branding images refresh independently at startup and every 24 hours. `tor_health` and `i2p_health` are registered only when their services are enabled. Disabled GeoIP and blocklist features do not register update tasks. Other configurable tasks use `scheduler.tasks`; each accepts a positive `timeout` (default `1h`) that sets its distributed lease to twice the timeout, with a 10-minute minimum. A configured task without a registered implementation is skipped.

The supported I2P controls are `i2p.enabled`, `binary`, `sam_address`, `virtual_port`, `inbound_length`, `outbound_length`, `inbound_quantity`, `outbound_quantity`, `signature_type`, and `bootstrap_timeout`. I2P defaults off on a host or VM and on in a container. `I2P_ENABLED` seeds `i2p.enabled` on the first run only; after setup, change the setting in `server.yml` or a drop-in. If enabled without a local `i2pd` process, Citylist may connect to the configured SAM bridge.

Tor hidden service support starts automatically when a `tor` binary is available. Its settings may be placed in `server.yml` or an operator-managed drop-in; `use_network` controls only app-originated outbound HTTP requests. Tor and I2P use dedicated loopback backends and do not change the public listener.
## Directories

The server derives native paths from the current user and operating system. Docker paths are set by the image entrypoint.

| Operating system | Config | Data | Logs |
|---|---|---|---|
| Linux/BSD user | `~/.config/apimgr/citylist` | `~/.local/share/apimgr/citylist` | `~/.local/state/apimgr/citylist` |
| Linux/BSD root | `/etc/apimgr/citylist` | `/var/lib/apimgr/citylist` | `/var/log/apimgr/citylist` |
| macOS user | `~/Library/Application Support/apimgr/Citylist` | `~/Library/Application Support/apimgr/Citylist/data` | `~/Library/Logs/apimgr/Citylist` |
| macOS root | `/Library/Application Support/apimgr/Citylist` | `/Library/Application Support/apimgr/Citylist/data` | `/Library/Logs/apimgr/Citylist` |
| Windows | `%ProgramData%\apimgr\Citylist` | `%ProgramData%\apimgr\Citylist\data` | `%ProgramData%\apimgr\Citylist\logs` |
| Docker image | `/config/citylist` | `/data/citylist` | `/logs` |

The SQLite database defaults to `{data_dir}/db/db` natively and `/data/db/sqlite/db` in Docker unless `DATABASE_DIR` or `db.url` selects another path.

The CLI stores its profile at `${XDG_CONFIG_HOME:-~/.config}/apimgr/citylist/cli.yml` on Unix-like systems and `%APPDATA%\apimgr\citylist\cli.yml` on Windows. The profile stores the primary server URL, request settings, optional API token, output and language preferences, theme, display mode, terminal UI settings, logging, cache, and update preferences. Its directory is mode `0700` and the file is mode `0600` on Unix-like systems. `--config NAME` selects another profile name in the same directory. Server selection order is `--server`, `CITYLIST_SERVER_PRIMARY`, then the profile's `server.primary`; a command-line URL is saved only if the profile has no valid primary URL, and the environment value is not saved. Language precedence is `--lang`, profile `lang`, `LC_ALL`, `LANG`, then English. See [CLI reference](cli.md) for display modes and the separate optional GUI artifact.

The CLI also creates private data, cache, and log directories under the platform's XDG locations (or `%LOCALAPPDATA%` on Windows). It creates `cli.log` with mode `0600` on Unix-like systems.

The server creates its schema idempotently at startup. SQLite uses separate read-only and single-writer pools; its database directory is secured to mode `0700` and the database file to `0600`. SQLite must be on a local filesystem that supports WAL; network filesystems are not supported. Remote libSQL/Turso connections use the configured bounded connection pool and authentication token. Its optional local cache is a separate SQLite read replica, stored as a private `0600` file in a `0700` directory. It excludes `app_secrets`, `audit_log`, and `rate_limits`; generated secrets remain remote-only. The cache is derived data and is never included in backups. Each cached table has a `cache_meta` record with its last successful sync time and `updated_at` watermark; tables without `updated_at` are read in full during each sync. A table older than `max_age` is read from the remote while it is available. Remote state always wins; reconciliation applies changed rows and deletions in one local transaction, and cache data is never written back to libSQL. Reads bypass a dirty cache until a full sync commits. When a remote write succeeds but its local cache update fails, the remote success is returned and the affected cached row is deleted best-effort; a failed remote write does not change the cache. In offline mode, an existing synchronized cache serves reads that do not need remote-only secrets, and writes fail until the remote recovers. A cache that has never completed a sync is not served. Backups omit the derived cache, include `app_secrets.json`, and blank `server.token` and `backup.encryption_password` in the archived `secrets.yml`; the backup password is stored at rest as AES-256-GCM `enc:v1:` ciphertext under `security.encryption_key`.

Persistent rate limits store only an HMAC-SHA-256 key derived from the canonical client identity and endpoint class; raw IP addresses and Bearer tokens are never stored in `rate_limits`. Valid Bearer requests are counted per token. Anonymous and failed-authentication clearnet requests are counted per client IP. Tor requests use the exported circuit ID or an onion-wide fallback, and I2P requests use an I2P-wide bucket instead of the shared loopback address. Counts use a weighted current/previous fixed-window approximation and include rejected attempts. `server_state` stores non-secret process state, and scheduler task rows use database leases so CLI and server runs cannot overlap.

## Command-line overrides

The server accepts `--port`, `--address`, `--config`, `--data`, `--cache`, `--log`, `--backup`, `--pid`, `--baseurl`, `--shell`, `--lang`, `--service`, `--maintenance`, and `--update`. `server.baseurl` sets the default URL prefix in the merged configuration; `--baseurl /prefix` takes precedence and mounts the HTTP application under that path. A base URL change is applied by the config watcher. `--mode production|development|debug` selects the mode for the current run and overrides `MODE` and `server.mode`. Run `citylist --help` for the complete server command list.
