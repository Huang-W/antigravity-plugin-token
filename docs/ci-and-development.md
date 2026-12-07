# CI & Local Development

## Local Development & Testing

Run Go unit tests:

```sh
make test
```

Build the native binary or cross-compile all release targets (`linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`, `windows/amd64`, `windows/arm64`) into `plugin/bin/`:

```sh
make build
make build-all
```

Rebuild, re-validate, and reinstall the plugin:

```sh
make test && make build-all && make reinstall-plugin
```

Run the end-to-end plugin smoke test locally:

```sh
make build
bash scripts/ci-smoke-test.sh
```

Other useful `Makefile` targets:

```sh
make dump-command-usage   # Print logged /tokens hook usage
make release-assets       # Build dist/antigravity-plugin-token-* and dist/checksums.txt
make clean                # Remove compiled binaries and dist/
```

## Continuous Integration

GitHub Actions ([`.github/workflows/ci.yml`](../.github/workflows/ci.yml)) runs a 3-stage build-once pipeline on every push to `main` and pull request:

- **`build`**: verifies `gofmt`, shell script syntax, and `go vet ./...` across all 6 `GOOS`/`GOARCH` targets, builds all 6 binaries once via `make build-all`, and uploads `built-binaries`.
- **`test`**: downloads `built-binaries` (without rebuilding), runs Go unit tests, and executes end-to-end plugin smoke tests ([`scripts/ci-smoke-test.sh`](../scripts/ci-smoke-test.sh)) across:
  - `linux/amd64` (`ubuntu-latest`)
  - `linux/arm64` (`ubuntu-24.04-arm`)
  - `darwin/amd64` (`macos-15-intel`)
  - `darwin/arm64` (`macos-15`)
  - `windows/amd64` (`windows-latest`)
  - `windows/arm64` (`windows-11-arm`)
- **`package`**: downloads `built-binaries`, generates and verifies `dist/checksums.txt`, and uploads the `release-assets` artifact.

## Weekly Updates

[`.github/workflows/weekly-updates.yml`](../.github/workflows/weekly-updates.yml) runs every Monday at 09:00 UTC to check for Go toolchain, Go module, and Antigravity (`agy`) updates and opens a PR (using `vars.UPDATE_BOT_APP_ID` / `secrets.UPDATE_BOT_PRIVATE_KEY` when configured) if no open update PR already exists.

See [Release & Promotion Process](release-process.md) for tagging, prerelease verification with `agy`, and release promotion.
