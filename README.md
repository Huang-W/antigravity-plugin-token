# agy-token

[![CI](https://github.com/Huang-W/antigravity-plugin-token/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/Huang-W/antigravity-plugin-token/actions/workflows/ci.yml)
[![Go Version](https://img.shields.io/github/go-mod/go-version/Huang-W/antigravity-plugin-token)](go.mod)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Release](https://img.shields.io/github/v/release/Huang-W/antigravity-plugin-token?include_prereleases)](https://github.com/Huang-W/antigravity-plugin-token/releases)

An Antigravity CLI (`agy`) plugin that watches `transcript.jsonl` conversation logs in the background, storing time-series token events in SQLite WAL for `/tokens` analytics. Uses prehooks to avoid token consumption on skill call.

![readme](./assets/images/2026-12-06_02-25.png)

## Architecture & Directory Layout

```
plugin/
├─ plugin.json                         # Plugin manifest (agy-token)
├─ assets/
│  └─ logo.svg                         # Plugin icon referenced by plugin.json
├─ hooks.json                          # SessionStart, PreInvocation (0-token /tokens), and PostInvocation hooks
├─ bin/
│  └─ antigravity-plugin-token         # POSIX launcher (dispatches OS/arch binary or builds via Go fallback)
├─ sidecars/
│  └─ token_watcher/
│     └─ sidecar.json                  # Sidecar config invoking ${PLUGIN_ROOT}/bin/antigravity-plugin-token daemon
└─ skills/
   └─ tokens/
      └─ SKILL.md                      # /tokens slash command skill
cmd/antigravity-plugin-token/          # Go CLI entrypoint (daemon, ensure-daemon, stop, restart, hook, query, status, dump-command-usage)
internal/                              # Config, schema, SQLite WAL store, watcher, query engine
```

- **Auto-Spawn Hook + Managed Sidecar + Singleton Lock (`flock`)**: `plugin/hooks.json` registers a `SessionStart` hook (`./bin/antigravity-plugin-token ensure-daemon`) for `agy` CLI sessions that spawns a detached `daemon` process (`Setsid: true`, output redirected to `daemon.log`), alongside `plugin/sidecars/token_watcher/sidecar.json` for IDE/Hub. A file lock (`watcher.lock`) guarantees only one leader instance actively tails transcripts; any concurrent instances remain on standby until the leader exits.
- **0-Token `PreInvocation` Hook & `PostInvocation` Usage Logging**: `plugin/hooks.json` also registers a `PreInvocation` hook (`./bin/antigravity-plugin-token hook pre-invocation`) that intercepts `/tokens` commands before any LLM turn, queries SQLite, injects the rendered output via `injectSteps` (`"terminationBehavior": "terminate"`), and logs the invocation to `command_usage` at 0 LLM tokens. A `PostInvocation` hook (`./bin/antigravity-plugin-token hook post-invocation`) logs fallback or model-handled `/tokens` executions to `command_usage`.
- **Persistent Storage (SQLite WAL)**: Token events parsed from `~/.gemini/antigravity-cli/brain/*/transcript.jsonl` (via `fsnotify` + periodic rescan) and `/tokens` hook invocations (`command_usage`) are written to `watcher.db` in WAL mode under `~/.gemini/antigravity-cli/plugin_data/agy-token` (or `${PLUGIN_DATA}`).
- **On-Demand `/tokens` Skill Fallback**: `plugin/skills/tokens/SKILL.md` provides a minimal fallback stub to `antigravity-plugin-token query` if the `PreInvocation` hook did not intercept, preserving `·` / `—` / `null` gaps when `agy` or the plugin was not running.

## Build & Install

Run tests:

```sh
make test
```

Build the native binary or cross-compile all release targets (`linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`, `windows/amd64`, `windows/arm64`) into `plugin/bin/`:

```sh
make build
make build-all
```

Validate and install the plugin bundle (`./plugin`):

```sh
make install-plugin
```

Or run the full one-step setup (`build-all`, `install-plugin`, and `agy plugin enable agy-token`):

```sh
make setup
```

To rebuild and reinstall the plugin:

```sh
make test && make build-all && make reinstall-plugin
```

To disable and uninstall the plugin, dump logged `/tokens` hook usage, or clean compiled binaries:

```sh
make uninstall-plugin
make dump-command-usage
make clean
```

### Distribution & Prebuilt Binaries

Compiled binaries (`plugin/bin/antigravity-plugin-token-*`) are gitignored so the repository stays source-only. When the platform binary is not bundled in `plugin/bin/`:

1. **Cached binary:** Reuses `${PLUGIN_DATA}/bin/antigravity-plugin-token-<os>-<arch>-v<version>` if already built or downloaded.
2. **Local repo Go fallback:** If running from a git checkout (`go.mod` present) and Go 1.22+ is installed, builds the binary locally into `${PLUGIN_DATA}/bin/`.
3. **GitHub Release auto-download:** Downloads `antigravity-plugin-token-<os>-<arch>` and `checksums.txt` from `https://github.com/Huang-W/antigravity-plugin-token/releases/download/v<version>`, verifies the SHA256 checksum, and caches it into `${PLUGIN_DATA}/bin/`.

To prepare assets for a GitHub Release (`dist/antigravity-plugin-token-*` and `dist/checksums.txt`), run:

```sh
make release-assets
```

If all resolution paths fail (for example, offline without a bundled binary or Go fallback), the launcher exits with:

```text
antigravity-plugin-token: missing prebuilt binary (antigravity-plugin-token-linux-amd64)
  expected: /path/to/plugin/bin/antigravity-plugin-token-linux-amd64
  download: https://github.com/Huang-W/antigravity-plugin-token/releases/download/v0.1.0/antigravity-plugin-token-linux-amd64
  cause:    failed to download https://github.com/Huang-W/antigravity-plugin-token/releases/download/v0.1.0/antigravity-plugin-token-linux-amd64
            (local fallback builds from a repo checkout require Go 1.22+)
  fix:      run `make build-all && make reinstall-plugin` from the repo,
            or install a release bundle containing plugin/bin/antigravity-plugin-token-linux-amd64
  docs:     https://github.com/Huang-W/antigravity-plugin-token#build--install
```

When invoked via `agy` (`PreInvocation` hook) for `/tokens`, the same error is returned inline as a formatted `HookOutput` message while unrelated prompts pass through untouched.

## `/tokens` Usage Examples

By default, `/tokens` queries a 2-week (`14d`) lookback window in the local timezone (`--tz local`) with auto-selected buckets and `--format chart`, rendering a multi-series `asciigraph` line chart of token usage by model (top 3 + `other`, clamped to the latest 14 days), a horizontal stacked bar + table for token breakdown by type (`Cache Read`, `Input`, `Output`), and a full-window `By Model` table. Tables (`table`, `json`, `csv`, and `By Model`) support longer windows such as `30d` and `all`.

- `/tokens` (defaults to `--window 14d --format chart --tz local`)
- `/tokens 24h` / `/tokens today` / `/tokens 2w table` / `/tokens 3mo` (positional shorthands in any order: `<N>h`, `<N>d`, `<N>w`, `<N>mo`, `today`, `all`, `chart|table|json|csv`)
- `/tokens --session` (filter to the current conversation; use `--conversation <id-or-prefix>` on the CLI)
- `/tokens --metric <total|input|output|cache_read>` (select which token metric to plot and rank)
- `/tokens --model <pattern>` (filter events by model substring or glob, e.g. `*claude*`)
- `/tokens --tz utc` / `/tokens --tz America/Los_Angeles`
- `/tokens --width <cols>` (override rendered output width in columns; `0` auto-detects terminal width)
- `/tokens --no-color` (disable ANSI color codes in chart output)
- `/tokens --window 30d --format csv`
- `/tokens status` / `/tokens status --json`
- `/tokens help` (or `/tokens --help`)
- `antigravity-plugin-token version` / `antigravity-plugin-token stop` / `antigravity-plugin-token restart` (CLI version and daemon lifecycle management)

## Environment Variables

| Variable | Default | Description |
| --- | --- | --- |
| `PLUGIN_DATA` | `~/.gemini/antigravity-cli/plugin_data/agy-token` | Base state directory for `watcher.db`, `watcher.lock`, `watcher.sock`, and `daemon.log`. |
| `AGY_TOKEN_DB_PATH` | `${PLUGIN_DATA}/watcher.db` | Explicit SQLite database file path override. |
| `AGY_TOKEN_BRAIN_DIR` | `~/.gemini/antigravity-cli/brain` | Directory containing per-conversation `transcript.jsonl` files. |
| `AGY_TOKEN_RESCAN_INTERVAL` | `1m` | Interval between periodic filesystem rescans of `AGY_TOKEN_BRAIN_DIR`. |
| `AGY_TOKEN_RETENTION` | `365d` | Maximum age of stored `token_events` by timestamp (supports `1y`, `90d`, Go durations, or `0`/`none` to disable). |
| `AGY_TOKEN_DOWNLOAD_URL` | `https://github.com/Huang-W/antigravity-plugin-token/releases/download/v<version>` | Override base URL used by the launcher to auto-download release binaries and `checksums.txt`. |
| `AGY_TOKEN_DOWNLOAD_PROTOCOL` | `https` (from URL) | Override URL protocol/scheme (e.g., `http`, `https`) used by the launcher when downloading release binaries. |
| `AGY_TOKEN_DOWNLOAD_PORT` | unset (from URL) | Override port used by the launcher when downloading release binaries from HTTP/HTTPS URLs. |
| `AGY_TOKEN_DOWNLOAD_INSECURE` | `0` | Set to `1`, `true`, or `yes` to disable TLS certificate verification when downloading release binaries. |
| `AGY_TOKEN_NO_DOWNLOAD` | `0` | Set to `1` to disable automatic GitHub Release binary download on startup. |
| `NO_COLOR` | unset | When non-empty, disables ANSI color codes in chart output (`--no-color`). |
| `COLUMNS` / `LINES` | auto-detected (`100x30` fallback) | Terminal dimensions fallback when `TIOCGWINSZ` ioctl is unavailable. |

## Continuous Integration

GitHub Actions (`.github/workflows/ci.yml`) runs a 3-stage build-once pipeline on every push to `main` and pull request:

- **`build`**: verifies `gofmt`, shell script syntax, and `go vet ./...` across all 6 `GOOS`/`GOARCH` targets, builds all 6 binaries once via `make build-all`, and uploads `built-binaries`.
- **`test`**: downloads `built-binaries` (without rebuilding), runs Go unit tests, and executes end-to-end plugin smoke tests (`scripts/ci-smoke-test.sh`) across:
  - `linux/amd64` (`ubuntu-latest`)
  - `linux/arm64` (`ubuntu-24.04-arm`)
  - `darwin/amd64` (`macos-15-intel`)
  - `darwin/arm64` (`macos-15`)
  - `windows/amd64` (`windows-latest`)
  - `windows/arm64` (`windows-11-arm`)
- **`package`**: downloads `built-binaries`, generates and verifies `dist/checksums.txt`, and uploads the `release-assets` artifact.
- **Weekly Updates** (`.github/workflows/weekly-updates.yml`): runs every Monday at 09:00 UTC to check for Go toolchain, Go module, and Antigravity (`agy`) updates and opens a PR (using `UPDATE_BOT_APP_ID` / `UPDATE_BOT_PRIVATE_KEY` when configured) if no open update PR already exists.

To run the end-to-end plugin smoke test locally:

```bash
make build
bash scripts/ci-smoke-test.sh
```

## License

Licensed under the [Apache License 2.0](LICENSE).
