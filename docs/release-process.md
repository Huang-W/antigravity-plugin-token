# Release & Promotion Process

This repository uses a two-phase, tag-gated release pipeline in [`.github/workflows/release.yml`](../.github/workflows/release.yml) to guarantee that:

1. Source code version metadata, Git tags, and compiled release binaries always match.
2. A release is verified end-to-end with `agy` against its live GitHub Release URL before it is promoted to `latest`.

---

## Why Version Alignment Matters

When `agy-token` is installed from source (without prebuilt binaries in `plugin/bin/`), the POSIX launcher ([`plugin/bin/antigravity-plugin-token`](../plugin/bin/antigravity-plugin-token)) reads `"version"` from [`plugin/plugin.json`](../plugin/plugin.json) (falling back to its hardcoded `VERSION` if unreadable) and downloads:

```text
https://github.com/Huang-W/antigravity-plugin-token/releases/download/v<VERSION>/antigravity-plugin-token-<OS>-<ARCH>[.exe]
https://github.com/Huang-W/antigravity-plugin-token/releases/download/v<VERSION>/checksums.txt
```

Because Git tags are immutable pointers to a commit, **version files must be updated on `main` before the `vX.Y.Z` tag is created**. Three source locations must stay in sync with the tag:

- [`plugin/plugin.json`](../plugin/plugin.json) (`"version": "X.Y.Z"`)
- [`cmd/antigravity-plugin-token/main.go`](../cmd/antigravity-plugin-token/main.go) (`var version = "X.Y.Z"`)
- [`plugin/bin/antigravity-plugin-token`](../plugin/bin/antigravity-plugin-token) (`VERSION="X.Y.Z"` fallback)

---

## Release Workflow Overview

### Phase 1: Prepare Release PR (`workflow_dispatch`)
Trigger the **Release** workflow manually with a target semver version (e.g. `0.2.0` or `0.2.0-rc.1`). The `prepare-release-pr` job:

1. Validates the semver input (`X.Y.Z` or `X.Y.Z-prerelease`) and checks that neither tag `vX.Y.Z` nor an open `chore/release-vX.Y.Z` PR already exists.
2. Updates the three version references listed above.
3. Runs `gofmt`, `sh -n`, `bash -n`, `go vet ./...`, and `go test -count=1 -race ./...`.
4. Pushes `chore/release-vX.Y.Z` and opens a pull request targeting `main`.

### Phase 2: Tag, Verify, and Promote (`push` on tag `v*`)
Once the release PR is reviewed and merged into `main`, pushing tag `vX.Y.Z` triggers four chained jobs:

```text
tag push (vX.Y.Z)
  │
  ▼
verify-and-build
  ├── fails fast if plugin.json, main.go, or launcher fallback != X.Y.Z
  ├── runs gofmt, shell syntax checks, 6-target go vet, and go test -race
  └── runs `make release-assets LDFLAGS="-s -w -X main.version=X.Y.Z"`
  │
  ▼
publish-prerelease
  └── uploads all 6 binaries + checksums.txt as a GitHub **prerelease**
  │
  ▼
verify-agy-load  (clean runner: no repo checkout, no Go toolchain)
  ├── installs `agy` CLI from https://antigravity.google/cli/install.sh
  ├── runs `agy plugin validate --strict https://github.com/<repo>/tree/vX.Y.Z/plugin`
  ├── downloads tagged source archive, runs `agy plugin install`, checks `agy plugin list --json`
  ├── invokes installed launcher -> forces live download from GitHub prerelease + SHA-256 check
  └── asserts `version` output == `antigravity-plugin-token X.Y.Z (linux/amd64)` and `status --json` runs
  │
  ▼
promote-release  (skipped automatically if tag has a `-prerelease` suffix)
  └── promotes the GitHub Release via `gh release edit vX.Y.Z --prerelease=false --latest`
```

---

## Step-by-Step Release Instructions

1. **Open the Release-Prep PR**:
   - In GitHub Actions, select **Release** -> **Run workflow**, enter `version` (for example `0.2.0`), and run it.
   - Alternatively, using GitHub CLI:
     ```sh
     gh workflow run release.yml -f version=0.2.0
     ```
2. **Review and merge** the generated `chore(release): prepare v0.2.0` pull request into `main` once CI passes.
3. **Tag `main` and push the tag**:
   ```sh
   git checkout main && git pull --ff-only
   git tag -a v0.2.0 -m "Release v0.2.0"
   git push origin v0.2.0
   ```
4. **Monitor the `Release` workflow** on the `v0.2.0` tag until `promote-release` completes.

---

## How the Promotion Gate Works

- **Why prerelease instead of draft?**
  GitHub **draft** release assets return `404` to unauthenticated HTTP requests, which prevents testing the launcher's real download URL (`https://github.com/.../releases/download/vX.Y.Z/...`). Publishing first as a **prerelease** makes the assets publicly downloadable for `verify-agy-load` while keeping `latest` (and the README release badge) pinned to the previous verified release until verification passes.
- **No-fallback isolation in `verify-agy-load`:**
  The verification job runs without `actions/checkout` and without `actions/setup-go`. Installing from the tagged source tarball into `~/.gemini/config/plugins/agy-token/` ensures there are no prebuilt binaries in `plugin/bin/` and no `go.mod` nearby, forcing the launcher through its real GitHub Release auto-download and `checksums.txt` SHA-256 verification path.
- **Semver prereleases (`vX.Y.Z-rc.1`):**
  Tags containing `-` set `is_prerelease=true`, so `promote-release` is skipped and the release intentionally stays marked as a prerelease.

---

## Failure & Recovery

- **Version mismatch in `verify-and-build`:**
  The commit on the tag does not have matching versions across `plugin/plugin.json`, `cmd/antigravity-plugin-token/main.go`, and `plugin/bin/antigravity-plugin-token`. Fix the versions on `main` (via the `workflow_dispatch` PR or a manual PR), delete the bad tag (`git push origin :refs/tags/vX.Y.Z && git tag -d vX.Y.Z`), and re-tag the fixed `main` commit.
- **Failure in `verify-agy-load`:**
  The `latest` release remains untouched at the previous good version. Inspect the failed step:
  - If the failure was transient (such as an `agy` installer or GitHub network hiccup), re-run the failed job in GitHub Actions.
  - If the failure uncovered a packaging or launcher bug, delete the prerelease (`gh release delete vX.Y.Z --yes`) and tag, fix on `main`, and re-release.

---

## Credentials & Permissions

- **`prepare-release-pr`** uses the same GitHub App credentials as [`.github/workflows/weekly-updates.yml`](../.github/workflows/weekly-updates.yml): repository variable `vars.UPDATE_BOT_APP_ID` and secret `secrets.UPDATE_BOT_PRIVATE_KEY` (falling back to `github.token` when not configured). Using a GitHub App token ensures PR creation works smoothly with branch protection on `main` and triggers standard `pull_request` CI checks on the release PR.
- **Tag-triggered jobs** (`verify-and-build`, `publish-prerelease`, `verify-agy-load`, `promote-release`) use `github.token` with `contents: write` scoped strictly to `publish-prerelease` and `promote-release`.
