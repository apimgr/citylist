# CLI reference

`citylist-cli` sends bounded, read-only HTTP requests to a Citylist server. The default static artifact provides command mode and a responsive terminal interface. The native graphical interface is a separate optional artifact for Linux, macOS, and Windows. The lookup API remains public; a bearer token identifies the owner for token management and is required for MCP.

## Choose a server

The client resolves its server in this order: `--server URL`, `CITYLIST_SERVER_PRIMARY`, then `server.primary` in the CLI profile. A command-line URL is saved only when the profile has no valid primary URL; the environment override is never saved. Citylist does not define a compiled official-site default. On an interactive first run with no server resolved, the client prompts for a URL; non-interactive commands require one to be configured or passed explicitly.

The URL must be an absolute HTTP or HTTPS URL without embedded credentials, a query string, or a fragment. Requests are GET-only, use the configured `server.timeout` (default `30s`), and response bodies are capped at 2 MiB. The client retries eligible failed requests according to `server.retry` (default `3`) and `server.retry_delay` (default `1s`); configuration limits retries to 0–10 and requires a positive timeout.

## Commands

| Command | Arguments | Description |
|---|---|---|
| `city` | `ID` | Look up a GeoNames city ID. |
| `zipcode` | `ZIP` | Look up a US ZIP code. |
| `search` | `QUERY [COUNTRY]` | Search cities, optionally filtering by country code. |
| `zip-search` | `QUERY [STATE]` | Search ZIP locations, optionally filtering by state. |
| `country` | `CODE` | List cities for a country code. |
| `cities` | `[PAGE] [LIMIT]` | List a page of cities. |
| `stats` | — | Show dataset statistics. |
| `random` | — | Get a random city. |
| `nearest` | `LATITUDE LONGITUDE` | Find the nearest city. |
| `nearby` | `LATITUDE LONGITUDE RADIUS_KM` | Find nearby cities. |
| `zip-state` | `STATE [LIMIT]` | List ZIPs for a state. |
| `zip-nearby` | `LATITUDE LONGITUDE RADIUS_KM` | Find nearby ZIP locations. |

If the first positional argument is not a known command, the client treats the arguments as a city search. This makes `citylist-cli London` equivalent to `citylist-cli search London`.

```sh
citylist-cli --server https://YOUR_SERVER city 2643743
citylist-cli zipcode 10001
citylist-cli search London GB
citylist-cli zip-search York NY
citylist-cli country GB
citylist-cli cities 1 50
citylist-cli stats
citylist-cli random
citylist-cli nearest 51.5 -0.1
citylist-cli nearby 51.5 -0.1 25
citylist-cli zip-state NY 100
citylist-cli zip-nearby 40.75 -73.99 10
citylist-cli London
```

When the default client is started without a command, it opens the terminal interface when attached to a terminal. In non-interactive mode, provide a command. The default artifact is built without GUI support, so display detection never changes it into a graphical application.

## Optional native GUI

Download the separate `citylist-cli-gui-<os>-<arch>` release asset for Linux, macOS, or Windows to use the native graphical interface. This desktop-only artifact is built with GUI support and is dynamically linked. On Linux, it requires the runtime loader used by its build toolchain and may not run on distributions with a different loader. The static `citylist-cli-<os>-<arch>` artifact remains the portable command and terminal client; its update flow does not replace the GUI artifact.

## Output and language

Use `--output json`, `--output table`, or `--output plain` to select a format. The default is table output. `--json` is a shortcut for `--output json`. Plain output requests `text/plain` from the server where supported. Table output formats record arrays and individual records as columns.

The client embeds six language catalogs: English (`en`), Spanish (`es`), French (`fr`), Arabic (`ar`), German (`de`), and Italian (`it`). Its help, prompts, messages, errors, GUI, TUI, and shell completion labels use these catalogs. `--lang CODE` selects both the client output language and the `Accept-Language` sent with requests. Language precedence is `--lang`, profile `lang`, `LC_ALL`, `LANG`, then English. Unsupported values fall back to English. See [Translating](translating.md) for the catalog format, glossary, and contribution guidance.

## Flags

Options must precede the command because the standard Go flag parser stops at the first positional argument.

| Flag | Purpose |
|---|---|
| `--server URL` | Select the server URL. |
| `--token TOKEN` | Provide a Bearer token for token-protected endpoints; a token can be saved to the profile. |
| `--token-file FILE` | Read a token from a file for this invocation. |
| `--config NAME` | Select a profile filename in the standard CLI config directory; `.yml` is added when omitted. |
| `--output FORMAT` | Choose `json`, `table`, or `plain`. |
| `--json` | Shortcut for JSON output. |
| `--lang CODE` | Select a supported request language. |
| `--color MODE` | Accepts `auto`, `yes`, or `no`. |
| `--debug` | Enable debug logging for this invocation. |
| `--quiet` | Suppress non-essential output. |
| `--verbose` | Print request details to stderr. |
| `--shell completions [SHELL]` | Print completions for bash, zsh, fish, sh, dash, ksh, PowerShell, or pwsh. |
| `--shell init [SHELL]` | Print a shell initialization command. |
| `--version` | Print build information. `-v` is an alias. |
| `--help` | Print command and flag help. `-h` is an alias. |

Boolean flags accept a bare flag as true or an explicit `--flag=value`. Explicit values use the shared case-insensitive truthy/falsy vocabulary, including `yes/no`, `on/off`, and `enable/disable`; invalid values return an error.

Examples:

```sh
citylist-cli --output table --server https://YOUR_SERVER search London
citylist-cli --json stats
citylist-cli --shell completions bash
citylist-cli --shell init fish
```

## Configuration and runtime files

The default profile is `cli.yml` under `${XDG_CONFIG_HOME:-~/.config}/apimgr/citylist` on Unix-like systems or `%APPDATA%\apimgr\citylist` on Windows. It stores the server URL and request settings, optional token, output and language preferences, theme, display mode, terminal UI settings, logging, cache, and update preferences. Unix config directories are mode `0700`; the profile is mode `0600`.

`display.mode` accepts `auto`, `tui`, or `gui` and defaults to `auto`. The default static artifact can use command or terminal mode only: with `auto`, it chooses the TUI in an interactive terminal; explicitly selecting `gui` returns `gui_unavailable`. The separate GUI artifact can open its native interface on a local display; remote sessions use the TUI. With `TERM=dumb`, interactive display modes are disabled; provide a command for non-interactive use. `theme.mode` accepts `auto`, `dark`, or `light`.

The client creates private data, cache, and log directories in the invoking user's XDG locations or `%LOCALAPPDATA%`. These paths and the supported environment variables are documented in [Configuration](configuration.md).

## Server maintenance commands

The `citylist` server binary provides operator-only maintenance commands separately from `citylist-cli`. These commands read or change server state and are not available through the public HTTP API. Commands that require operator authorization accept the operator token through a hidden terminal prompt, or run as root. Token values are never printed by token maintenance.

| Command | Effect |
|---|---|
| `citylist --maintenance token list` | List owner and linked token prefixes, scope, metadata, and status. Raw tokens and token hashes are not shown. |
| `citylist --maintenance token revoke PREFIX` | Revoke one linked token, or revoke the primary token and all linked tokens for that owner. Type the exact prefix when prompted. |
| `citylist --maintenance token revoke PREFIX --yes` | Run the same revocation without the typed confirmation; intended for scripts. |
| `citylist --maintenance secret rotate installation_secret` | Rotate the installation HMAC root and re-encrypt the project PGP private key. Requires operator authorization and typed confirmation. |
| `citylist --maintenance secret rotate encryption_key` | Rotate the at-rest encryption key and re-encrypt stored token and security-report data. Requires operator authorization and typed confirmation. |
| `citylist --maintenance data export --owner PREFIX [--output FILE]` | Export an owner's metadata as a private JSON file. Use `--output -` to write JSON to standard output. The export does not contain token values. |
| `citylist --maintenance data delete --owner PREFIX [--yes]` | Delete the owner and associated tokens after typing the owner ID; `--yes` skips that confirmation for scripts. |
| `citylist --maintenance compliance report` | Print enabled standards, effective retention settings, aggregate counts, recent compliance-event count, and last backup time. |
| `citylist --maintenance backup [file] [--include-ssl] [--include-data]` | Create and verify a backup. A local SQLite database is included; a remote libSQL database and its derived local cache are not archived. Every `app_secrets` row is exported in `app_secrets.json`; the archived `secrets.yml` blanks the operator token and backup password. |
| `citylist --maintenance backup test [file]` | Verify the selected or newest backup archive and its integrity. |
| `citylist --maintenance restore [FILE]` | Restore configuration and local database state; with no file, restore the newest verified full backup. A restored database seeds an empty remote libSQL database; archived `app_secrets` replace local rows and initialize remote rows only when none exist. A remote key mismatch keeps live secret rows and PGP files and warns that archived-key reports may remain unreadable. |
| `citylist --maintenance tor status` | Show the running Tor service and vanity-search progress; when the server is stopped, read the saved onion address from disk. |
| `citylist --maintenance tor validate` | Validate the configured Tor options without starting a Tor process. When the server is stopped, validation uses the local configuration. |
| `citylist --maintenance tor restart` | Restart the Tor process owned by the running Citylist server. |
| `citylist --maintenance tor regenerate [--yes]` | Replace the onion identity. Requires typed confirmation unless `--yes` is provided. |
| `citylist --maintenance tor vanity start --prefix PREFIX [--workers COUNT]` | Start one background vanity-address search in the running server. Prefixes are 1–6 lowercase base32 characters; workers default to logical CPUs minus one. |
| `citylist --maintenance tor vanity stop` | Stop the current vanity search while preserving saved candidates. |
| `citylist --maintenance tor vanity apply [ADDRESS] [--yes]` | Apply a saved candidate; the address may be omitted when exactly one candidate exists. Requires typed confirmation unless `--yes` is provided. |
| `citylist --maintenance tor import-keys ABSOLUTE_PATH [--yes]` | Import an existing Tor key directory. Requires typed confirmation unless `--yes` is provided. |

These commands use the configured SQLite or libSQL database. `token revoke` confirms the prefix before changing state; revoking a primary token affects every linked token for that owner. Data export and deletion identify the owner using a prefix shown by `token list`. A remote database and its derived local SQLite cache are never included in a backup; `app_secrets` are exported to `app_secrets.json`. For all server options, run `citylist --help` or `citylist --maintenance --help`.

Tor maintenance commands use loopback-only internal server endpoints and require root or the configured operator token. Read-only status and validation can run with the server stopped; process-changing commands require a running server and report `Error: no running server detected — start the server first` otherwise. The server's `--status` output includes its port, mode, uptime, and enabled Tor and I2P overlay status.

## Scheduler commands

The `citylist` server binary exposes the persistent background scheduler for local operators. Task state and the latest 100 execution records per task are stored in the configured application database.

| Command | Effect |
|---|---|
| `citylist --maintenance scheduler list` | List registered tasks, enabled state, schedule, and last/next run times. |
| `citylist --maintenance scheduler show ID` | Show a task's state, run counts, and last error. |
| `citylist --maintenance scheduler run ID` | Run an enabled task immediately and wait for completion. |
| `citylist --maintenance scheduler enable ID` | Enable a registered task and persist the change. |
| `citylist --maintenance scheduler disable ID` | Disable a registered task and persist the change. |
| `citylist --maintenance scheduler history ID` | Show the task's recent execution history. |

Task IDs are listed by `citylist --maintenance scheduler list`. Tasks that depend on an inactive optional service are not registered. Scheduler output is written to the invoking terminal; normal scheduled execution writes to the configured logs. Each task uses a persistent database lease shared with the server; a CLI run cannot overlap an active server run. The default task timeout is `1h`, and a stale lease is taken over after twice that timeout (at least 10 minutes).

## Updates

The CLI supports `--update check` and `--update yes`. It discovers available platform versions and SHA-256 checksums from `/api/autodiscover`, downloads the matching asset from `/api/{api_version}/cli/binaries/{filename}`, verifies the checksum, atomically replaces its executable, and re-executes the command. A server publishes only matching, checksum-verified assets it finds in `{data_dir}/cli` (or `cli.binary_download.dir`): the release's `{project_name}-cli-{os}-{arch}[.exe]`, `version.txt`, and `sha256.txt` files. Operators or image/package builds provision these files; the server never builds or downloads them. Downloads are public by default; set `cli.binary_download.require_auth: true` in `server.d/maintenance.yml` to require a bearer token. An empty asset directory publishes no CLI versions and returns `404 NOT_FOUND` for binary requests. The server binary has separate manual update commands described in [Installation](installation.md).
