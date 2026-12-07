# Configuration & Environment Variables

All runtime behavior for the daemon, query engine, and launcher can be configured via environment variables:

## Storage & Watcher

| Variable | Default | Description |
| --- | --- | --- |
| `PLUGIN_DATA` | `~/.gemini/antigravity-cli/plugin_data/agy-token` | Base state directory for `watcher.db`, `watcher.lock`, `watcher.sock`, and `daemon.log`. |
| `AGY_TOKEN_DB_PATH` | `${PLUGIN_DATA}/watcher.db` | Explicit SQLite database file path override. |
| `AGY_TOKEN_BRAIN_DIR` | `~/.gemini/antigravity-cli/brain` | Directory containing per-conversation `transcript.jsonl` files. |
| `AGY_TOKEN_RESCAN_INTERVAL` | `1m` | Interval between periodic filesystem rescans of `AGY_TOKEN_BRAIN_DIR`. |
| `AGY_TOKEN_RETENTION` | `365d` | Maximum age of stored `token_events` by timestamp (supports `1y`, `90d`, Go durations, or `0`/`none` to disable). |

## Binary Download Overrides

| Variable | Default | Description |
| --- | --- | --- |
| `AGY_TOKEN_DOWNLOAD_URL` | `https://github.com/Huang-W/antigravity-plugin-token/releases/download/v<version>` | Override base URL used by the launcher to auto-download release binaries and `checksums.txt`. |
| `AGY_TOKEN_DOWNLOAD_PROTOCOL` | `https` (from URL) | Override URL protocol/scheme (e.g., `http`, `https`) used by the launcher when downloading release binaries. |
| `AGY_TOKEN_DOWNLOAD_PORT` | unset (from URL) | Override port used by the launcher when downloading release binaries from HTTP/HTTPS URLs. |
| `AGY_TOKEN_DOWNLOAD_INSECURE` | `0` | Set to `1`, `true`, or `yes` to disable TLS certificate verification when downloading release binaries. |
| `AGY_TOKEN_NO_DOWNLOAD` | `0` | Set to `1` to disable automatic GitHub Release binary download on startup. |

## Display & Terminal

| Variable | Default | Description |
| --- | --- | --- |
| `NO_COLOR` | unset | When non-empty, disables ANSI color codes in chart output (`--no-color`). |
| `COLUMNS` / `LINES` | auto-detected (`100x30` fallback) | Terminal dimensions fallback when `TIOCGWINSZ` ioctl is unavailable. |
