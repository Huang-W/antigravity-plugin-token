# agy-token

[![CI](https://github.com/Huang-W/antigravity-plugin-token/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/Huang-W/antigravity-plugin-token/actions/workflows/ci.yml)
[![Go Version](https://img.shields.io/github/go-mod/go-version/Huang-W/antigravity-plugin-token)](go.mod)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Release](https://img.shields.io/github/v/release/Huang-W/antigravity-plugin-token?include_prereleases)](https://github.com/Huang-W/antigravity-plugin-token/releases)

An Antigravity CLI (`agy`) plugin that watches `transcript.jsonl` conversation logs in the background, storing time-series token events in SQLite WAL for `/tokens` analytics. Uses prehooks to avoid token consumption on skill call.

<p align="center">
  <img src="assets/images/2026-12-06_02-25.png" alt="Logo" width="75%">
</p>

## Functionality

- **0-Token `/tokens` Slash Command**: Intercepts `/tokens` (including `/plan /tokens` and `/agy-token:tokens`) via a `PreInvocation` hook before any LLM turn, rendering analytics directly at zero model token cost.
- **Background Singleton Watcher**: Auto-starts a detached `daemon` on `SessionStart` (with `watcher.lock` singleton coordination) to tail `~/.gemini/antigravity-cli/brain/*/transcript.jsonl` and persist events to SQLite WAL.
- **Rich Visualizations & Exports**: Renders a multi-series `asciigraph` time-series chart by model (top 3 + `other`), a horizontal stacked bar and table by token type (`Cache Read`, `Input`, `Output`), and a full-window `By Model` breakdown across `chart`, `table`, `json`, and `csv` formats.
- **Cross-Platform Binary Resolution**: Supports Linux, macOS, and Windows (`amd64` and `arm64`). When installed without prebuilt binaries, the launcher builds locally via Go or auto-downloads and SHA-256 verifies the matching GitHub Release binary.

<a id="build--install"></a>
## Installation

### From a Repository Checkout

Validate, build, install, and enable the plugin in one step:

```sh
make setup
```

Or run the individual install/uninstall targets:

```sh
make build            # Build native binary into plugin/bin/ (or `make build-all` for all 6 targets)
make install-plugin   # Validate and install ./plugin with `agy`
make reinstall-plugin # Uninstall, reinstall, enable, and restart daemon
make uninstall-plugin # Disable and uninstall `agy-token`
```

### Automatic Binary Download (Source-Only Install)

Compiled binaries (`plugin/bin/antigravity-plugin-token-*`) are gitignored so the repository stays source-only. When `./plugin` is installed without a prebuilt binary in `plugin/bin/`, the launcher resolves the binary automatically (cached binary -> local Go 1.22+ build -> GitHub Release download + SHA-256 verification). See [Architecture & Binary Distribution](docs/architecture.md) for the full resolution order and offline troubleshooting.

## `/tokens` Usage

By default, `/tokens` queries a 2-week (`14d`) lookback window in the local timezone (`--tz local`) with auto-selected buckets and `--format chart` (line chart clamped to the latest 14 days; `table`, `json`, `csv`, and `By Model` support longer windows such as `30d` and `all`):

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

## Documentation

- [Architecture & Binary Distribution](docs/architecture.md) — directory layout, hooks/sidecar/SQLite WAL design, and binary resolution order.
- [Configuration & Environment Variables](docs/configuration.md) — storage paths, retention, download overrides, and display options.
- [CI & Local Development](docs/ci-and-development.md) — `Makefile` targets, smoke tests, 6-platform CI matrix, and weekly update checks.
- [Release & Promotion Process](docs/release-process.md) — version alignment, release-prep PRs, tag-triggered builds, `agy` GitHub URL verification, and prerelease promotion.

## License

Licensed under the [Apache License 2.0](LICENSE).
