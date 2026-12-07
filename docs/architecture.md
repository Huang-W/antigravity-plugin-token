# Architecture & Binary Distribution

## Directory Layout

```text
plugin/
├─ plugin.json                         # Plugin manifest (agy-token)
├─ assets/
│  └─ logo.svg                         # Plugin icon referenced by plugin.json
├─ hooks.json                          # SessionStart, PreInvocation (0-token /tokens), and PostInvocation hooks
├─ bin/
│  └─ antigravity-plugin-token         # POSIX launcher (dispatches OS/arch binary, builds via Go, or downloads release)
├─ sidecars/
│  └─ token_watcher/
│     └─ sidecar.json                  # Sidecar config invoking ${PLUGIN_ROOT}/bin/antigravity-plugin-token daemon
└─ skills/
   └─ tokens/
      └─ SKILL.md                      # /tokens slash command fallback skill
cmd/antigravity-plugin-token/          # Go CLI entrypoint (daemon, ensure-daemon, stop, restart, hook, query, status, dump-command-usage)
internal/                              # Config, schema, SQLite WAL store, watcher, query engine
```

## Components

- **Auto-Spawn Hook + Managed Sidecar + Singleton Lock**:
  [`plugin/hooks.json`](../plugin/hooks.json) registers a `SessionStart` hook (`./bin/antigravity-plugin-token ensure-daemon`) for `agy` CLI sessions that spawns a detached `daemon` process (`Setsid: true`, output redirected to `daemon.log`), alongside [`plugin/sidecars/token_watcher/sidecar.json`](../plugin/sidecars/token_watcher/sidecar.json) for IDE/Hub. A file lock (`watcher.lock`) guarantees only one leader instance actively tails transcripts; concurrent instances wait on standby until the leader exits.
- **0-Token `PreInvocation` Hook & `PostInvocation` Usage Logging**:
  [`plugin/hooks.json`](../plugin/hooks.json) registers a `PreInvocation` hook (`./bin/antigravity-plugin-token hook pre-invocation`) that intercepts `/tokens` commands (including `/plan /tokens` and `/agy-token:tokens`) before any LLM turn, queries SQLite, injects the rendered output via `injectSteps` (`"terminationBehavior": "terminate"`), and logs the invocation to `command_usage` at 0 LLM tokens. A `PostInvocation` hook (`./bin/antigravity-plugin-token hook post-invocation`) logs fallback or model-handled `/tokens` executions to `command_usage`.
- **Persistent Storage (SQLite WAL)**:
  Token events parsed from `~/.gemini/antigravity-cli/brain/*/transcript.jsonl` (via `fsnotify` + periodic rescan) and `/tokens` hook invocations (`command_usage`) are written to `watcher.db` in WAL mode under `~/.gemini/antigravity-cli/plugin_data/agy-token` (or `${PLUGIN_DATA}`).
- **On-Demand `/tokens` Skill Fallback**:
  [`plugin/skills/tokens/SKILL.md`](../plugin/skills/tokens/SKILL.md) provides a minimal fallback stub to `antigravity-plugin-token query` if the `PreInvocation` hook did not intercept, preserving `·` / `—` / `null` gaps when `agy` or the plugin was not running.

## Distribution & Prebuilt Binaries

Compiled binaries (`plugin/bin/antigravity-plugin-token-*`) are gitignored so the repository stays source-only. When the platform binary is not bundled in `plugin/bin/`, the POSIX launcher ([`plugin/bin/antigravity-plugin-token`](../plugin/bin/antigravity-plugin-token)) resolves it in this order:

1. **Bundled binary:** Executes `plugin/bin/antigravity-plugin-token-<os>-<arch>[.exe]` if present and executable.
2. **Cached binary:** Reuses `${PLUGIN_DATA}/bin/antigravity-plugin-token-<os>-<arch>-v<version>[.exe]` if already built or downloaded.
3. **Local repo Go fallback:** If running from a git checkout (`go.mod` present) and Go 1.22+ is installed, builds the binary locally into `${PLUGIN_DATA}/bin/`.
4. **GitHub Release auto-download:** Downloads `antigravity-plugin-token-<os>-<arch>[.exe]` and `checksums.txt` from `https://github.com/Huang-W/antigravity-plugin-token/releases/download/v<version>`, verifies the SHA-256 checksum, and caches it into `${PLUGIN_DATA}/bin/`.

If all resolution paths fail (for example, offline without a bundled binary or Go fallback), the launcher exits with:

```text
antigravity-plugin-token: missing prebuilt binary (antigravity-plugin-token-linux-amd64)
  expected: /path/to/plugin/bin/antigravity-plugin-token-linux-amd64
  download: https://github.com/Huang-W/antigravity-plugin-token/releases/download/v0.2.0/antigravity-plugin-token-linux-amd64
  cause:    failed to download https://github.com/Huang-W/antigravity-plugin-token/releases/download/v0.2.0/antigravity-plugin-token-linux-amd64
            (local fallback builds from a repo checkout require Go 1.22+)
  fix:      run `make build-all && make reinstall-plugin` from the repo,
            or install a release bundle containing plugin/bin/antigravity-plugin-token-linux-amd64
  docs:     https://github.com/Huang-W/antigravity-plugin-token#build--install
```

When invoked via `agy` (`PreInvocation` hook) for `/tokens`, the same error is returned inline as a formatted `HookOutput` message while unrelated prompts pass through untouched.

See [Configuration & Environment Variables](configuration.md) for download URL/TLS overrides and [Release & Promotion Process](release-process.md) for how release assets are built and verified.
