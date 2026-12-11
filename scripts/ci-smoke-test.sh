#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${REPO_ROOT}"

TARGET_OS="${TARGET_OS:-$(go env GOOS)}"
TARGET_ARCH="${TARGET_ARCH:-$(go env GOARCH)}"
BIN_EXT=""
if [ "${TARGET_OS}" = "windows" ]; then
  BIN_EXT=".exe"
fi

BIN_NAME="antigravity-plugin-token-${TARGET_OS}-${TARGET_ARCH}${BIN_EXT}"
BIN_PATH="${REPO_ROOT}/plugin/bin/${BIN_NAME}"
LAUNCHER="${REPO_ROOT}/plugin/bin/antigravity-plugin-token"

native_path() {
  if command -v cygpath >/dev/null 2>&1; then
    cygpath -w "$1"
  else
    printf '%s' "$1"
  fi
}

file_url() {
  if command -v cygpath >/dev/null 2>&1; then
    printf 'file:///%s' "$(cygpath -m "$1")"
  else
    printf 'file://%s' "$1"
  fi
}

validate_json() {
  if command -v python3 >/dev/null 2>&1; then
    python3 -m json.tool >/dev/null
  elif command -v python >/dev/null 2>&1; then
    python -m json.tool >/dev/null
  elif command -v jq >/dev/null 2>&1; then
    jq . >/dev/null
  else
    echo "error: no JSON validator available (python3, python, or jq)" >&2
    return 1
  fi
}

sha256_file() {
  local path="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum < "${path}" | awk '{sub(/^\\/, "", $1); print $1}' | tr -d '\r'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 < "${path}" | awk '{sub(/^\\/, "", $1); print $1}' | tr -d '\r'
  elif command -v openssl >/dev/null 2>&1; then
    openssl dgst -sha256 < "${path}" | awk '{print $NF}' | tr -d '\r'
  else
    echo "error: no SHA256 tool available (sha256sum, shasum, or openssl)" >&2
    return 1
  fi
}

assert_contains() {
  local haystack="$1"
  local needle="$2"
  local label="$3"
  if [[ "${haystack}" != *"${needle}"* ]]; then
    echo "FAIL [${label}]: expected output to contain '${needle}'" >&2
    echo "--- actual output ---" >&2
    printf '%s\n' "${haystack}" >&2
    echo "---------------------" >&2
    exit 1
  fi
}

TMP_BASE="${TMPDIR:-/tmp}"
TMP_BASE="${TMP_BASE%/}"
TMP_ROOT="$(mktemp -d "${TMP_BASE}/agy-ci.XXXXXX")"
TEST_PLUGIN_DATA="${TMP_ROOT}/pdata"
TEST_BRAIN_DIR="${TMP_ROOT}/brain"
mkdir -p "${TEST_PLUGIN_DATA}" "${TEST_BRAIN_DIR}"

cleanup() {
  [ -d "${TMP_ROOT}" ] && find "${TMP_ROOT}" -type f -print0 | xargs -0 rm -f; find "${TMP_ROOT}" -type d -empty -print0 | xargs -0 rmdir 2>/dev/null || true
}
trap cleanup EXIT

echo "=== [1/4] Validating plugin JSON manifests ==="
for mf in plugin/plugin.json plugin/hooks.json; do
  validate_json < "${mf}"
  echo "  OK: ${mf}"
done

echo "=== [2/4] Verifying bundled binary (${TARGET_OS}/${TARGET_ARCH}) ==="
[ -x "${LAUNCHER}" ] || chmod +x "${LAUNCHER}"
if [ ! -f "${BIN_PATH}" ]; then
  echo "  Building missing binary ${BIN_NAME}..."
  CGO_ENABLED=0 GOOS="${TARGET_OS}" GOARCH="${TARGET_ARCH}" \
    go build -trimpath -ldflags="-s -w" -o "${BIN_PATH}" ./cmd/antigravity-plugin-token
fi
[ -x "${BIN_PATH}" ] || chmod +x "${BIN_PATH}"

VERSION_OUT="$("${LAUNCHER}" version)"
echo "  version: ${VERSION_OUT}"
assert_contains "${VERSION_OUT}" "(${TARGET_OS}/${TARGET_ARCH})" "version"

"${LAUNCHER}" query --help >/dev/null
echo "  OK: query --help"

echo "=== [3/4] Running end-to-end sync, query, hook, and status tests ==="
export PLUGIN_DATA="$(native_path "${TEST_PLUGIN_DATA}")"
export AGY_TOKEN_BRAIN_DIR="$(native_path "${TEST_BRAIN_DIR}")"
export NO_COLOR=1
export COLUMNS=100

CONV_LOG_DIR="${TEST_BRAIN_DIR}/conv-ci-1/.system_generated/logs"
mkdir -p "${CONV_LOG_DIR}"
NOW_UTC="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
cat > "${CONV_LOG_DIR}/transcript.jsonl" <<EOF
{"step_index":0,"source":"USER","type":"USER_INPUT","status":"DONE","created_at":"${NOW_UTC}","input_tokens":0,"cache_read_tokens":0,"output_tokens":0}
{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"${NOW_UTC}","model":"gemini-2.5-pro","input_tokens":1000,"cache_read_tokens":200,"output_tokens":300}
{"step_index":2,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"${NOW_UTC}","model":"claude-sonnet-4-5","input_tokens":500,"cache_read_tokens":100,"output_tokens":150}
EOF

"${LAUNCHER}" sync --background

STATUS_OUT=""
READY=0
for _ in $(seq 1 30); do
  STATUS_OUT="$("${LAUNCHER}" status --json 2>/dev/null || true)"
  if [ -n "${STATUS_OUT}" ] \
    && printf '%s' "${STATUS_OUT}" | grep -Eq '"token_event_count"[[:space:]]*:[[:space:]]*([2-9]|[1-9][0-9]+)'; then
    READY=1
    break
  fi
  sleep 0.2
done

if [ "${READY}" != "1" ]; then
  echo "FAIL [sync readiness]: timed out waiting for token_event_count >= 2" >&2
  echo "status output: ${STATUS_OUT}" >&2
  if [ -f "${TEST_PLUGIN_DATA}/sync.log" ]; then
    echo "--- sync.log ---" >&2
    cat "${TEST_PLUGIN_DATA}/sync.log" >&2
  fi
  exit 1
fi
printf '%s' "${STATUS_OUT}" | validate_json
echo "  OK: sync --background ingested >= 2 events"

Q_JSON="$("${LAUNCHER}" query --window 24h --format json)"
printf '%s' "${Q_JSON}" | validate_json
assert_contains "${Q_JSON}" "gemini-2.5-pro" "query json model 1"
assert_contains "${Q_JSON}" "claude-sonnet-4-5" "query json model 2"
echo "  OK: query --window 24h --format json"

Q_TABLE="$("${LAUNCHER}" query 72h --format table)"
assert_contains "${Q_TABLE}" "gemini-2.5-pro" "query table"
echo "  OK: query 72h --format table"

Q_CSV="$("${LAUNCHER}" query 2w --format csv)"
assert_contains "${Q_CSV}" "gemini-2.5-pro" "query csv"
echo "  OK: query 2w --format csv"

Q_CHART="$("${LAUNCHER}" query 3mo --format chart)"
assert_contains "${Q_CHART}" "Window: 3mo" "query chart"
echo "  OK: query 3mo --format chart"

HOOK_1="$(printf '{"lastUserInput":"/tokens 24h --format table","invocationNum":0}\n' | "${LAUNCHER}" hook pre-invocation)"
printf '%s' "${HOOK_1}" | validate_json
assert_contains "${HOOK_1}" '"terminationBehavior":"terminate"' "hook /tokens terminate"
assert_contains "${HOOK_1}" '"injectSteps"' "hook /tokens injectSteps"

HOOK_2="$(printf '{"lastUserInput":"/agy-token:tokens 72h","invocationNum":0}\n' | "${LAUNCHER}" hook pre-invocation)"
printf '%s' "${HOOK_2}" | validate_json
assert_contains "${HOOK_2}" '"terminationBehavior":"terminate"' "hook /agy-token:tokens terminate"

HOOK_PASS="$(printf '{"lastUserInput":"hello world","invocationNum":0}\n' | "${LAUNCHER}" hook pre-invocation)"
if [ "${HOOK_PASS}" != "{}" ]; then
  echo "FAIL [hook passthrough]: expected '{}', got '${HOOK_PASS}'" >&2
  exit 1
fi

HOOK_POST="$(printf '{"conversationId":"conv-ci-1"}\n' | "${LAUNCHER}" hook post-invocation)"
if [ "${HOOK_POST}" != "{}" ]; then
  echo "FAIL [hook post-invocation]: expected '{}', got '${HOOK_POST}'" >&2
  exit 1
fi
cat >> "${CONV_LOG_DIR}/transcript.jsonl" <<EOF
{"step_index":3,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"${NOW_UTC}","model":"gemini-2.5-pro","input_tokens":200,"cache_read_tokens":50,"output_tokens":50}
EOF
HOOK_POST2="$(printf '{"conversationId":"conv-ci-1"}\n' | "${LAUNCHER}" hook post-invocation)"
if [ "${HOOK_POST2}" != "{}" ]; then
  echo "FAIL [hook post-invocation 2]: expected '{}', got '${HOOK_POST2}'" >&2
  exit 1
fi
POST_STATUS="$("${LAUNCHER}" status --json)"
if ! printf '%s' "${POST_STATUS}" | grep -Eq '"token_event_count"[[:space:]]*:[[:space:]]*3'; then
  echo "FAIL [post-invocation incremental sync]: expected token_event_count == 3" >&2
  printf '%s\n' "${POST_STATUS}" >&2
  exit 1
fi
echo "  OK: hook pre-invocation and post-invocation (incremental sync)"

DUMP_OUT="$("${LAUNCHER}" dump-command-usage)"
assert_contains "${DUMP_OUT}" "/tokens" "dump-command-usage"
echo "  OK: dump-command-usage"

echo "=== [4/4] Testing launcher auto-download, checksum verification, and env overrides ==="
ISO_PLUGIN="${TMP_ROOT}/isolated/plugin"
ISO_LAUNCHER="${ISO_PLUGIN}/bin/antigravity-plugin-token"
mkdir -p "${ISO_PLUGIN}/bin"
cp "${LAUNCHER}" "${ISO_LAUNCHER}"
cp "${REPO_ROOT}/plugin/plugin.json" "${ISO_PLUGIN}/plugin.json"
chmod +x "${ISO_LAUNCHER}"

DIST_DIR="${TMP_ROOT}/dist"
mkdir -p "${DIST_DIR}"
cp "${BIN_PATH}" "${DIST_DIR}/${BIN_NAME}"
BIN_SHA="$(sha256_file "${DIST_DIR}/${BIN_NAME}")"
printf '%s  %s\n' "${BIN_SHA}" "${BIN_NAME}" > "${DIST_DIR}/checksums.txt"

# 4a: AGY_TOKEN_NO_DOWNLOAD=1 must fail with clear message
PD_4A="${TMP_ROOT}/pd-4a"
mkdir -p "${PD_4A}"
set +e
OUT_4A="$(PLUGIN_DATA="$(native_path "${PD_4A}")" AGY_TOKEN_NO_DOWNLOAD=1 "${ISO_LAUNCHER}" version 2>&1)"
RC_4A=$?
set -e
if [ "${RC_4A}" -eq 0 ]; then
  echo "FAIL [4a NO_DOWNLOAD]: expected non-zero exit" >&2
  exit 1
fi
assert_contains "${OUT_4A}" "auto-download disabled" "4a NO_DOWNLOAD"
echo "  OK: 4a AGY_TOKEN_NO_DOWNLOAD=1"

# 4b: file:// auto-download + SHA256 verification + binary caching
PD_4B="${TMP_ROOT}/pd-4b"
mkdir -p "${PD_4B}"
DIST_URL="$(file_url "${DIST_DIR}")"
OUT_4B="$(PLUGIN_DATA="$(native_path "${PD_4B}")" AGY_TOKEN_DOWNLOAD_URL="${DIST_URL}" "${ISO_LAUNCHER}" version)"
assert_contains "${OUT_4B}" "(${TARGET_OS}/${TARGET_ARCH})" "4b file:// download"
if ! ls "${PD_4B}/bin/"*"${BIN_EXT}" >/dev/null 2>&1; then
  echo "FAIL [4b cache]: expected cached binary in ${PD_4B}/bin/" >&2
  exit 1
fi
echo "  OK: 4b file:// auto-download and SHA256 verification"

# 4c: Corrupt checksums.txt must fail with SHA256 checksum mismatch
BAD_DIST_DIR="${TMP_ROOT}/bad-dist"
mkdir -p "${BAD_DIST_DIR}"
cp "${DIST_DIR}/${BIN_NAME}" "${BAD_DIST_DIR}/${BIN_NAME}"
printf '0000000000000000000000000000000000000000000000000000000000000000  %s\n' "${BIN_NAME}" > "${BAD_DIST_DIR}/checksums.txt"
PD_4C="${TMP_ROOT}/pd-4c"
mkdir -p "${PD_4C}"
BAD_DIST_URL="$(file_url "${BAD_DIST_DIR}")"
set +e
OUT_4C="$(PLUGIN_DATA="$(native_path "${PD_4C}")" AGY_TOKEN_DOWNLOAD_URL="${BAD_DIST_URL}" "${ISO_LAUNCHER}" version 2>&1)"
RC_4C=$?
set -e
if [ "${RC_4C}" -eq 0 ]; then
  echo "FAIL [4c checksum mismatch]: expected non-zero exit" >&2
  exit 1
fi
assert_contains "${OUT_4C}" "SHA256 checksum mismatch" "4c checksum mismatch"
echo "  OK: 4c SHA256 checksum mismatch detection"

# 4d: Protocol, port, and insecure TLS overrides
PD_4D="${TMP_ROOT}/pd-4d"
mkdir -p "${PD_4D}"
set +e
OUT_4D="$(PLUGIN_DATA="$(native_path "${PD_4D}")" \
  AGY_TOKEN_DOWNLOAD_URL="https://127.0.0.1/releases" \
  AGY_TOKEN_DOWNLOAD_PROTOCOL="http" \
  AGY_TOKEN_DOWNLOAD_PORT="19999" \
  AGY_TOKEN_DOWNLOAD_INSECURE="1" \
  "${ISO_LAUNCHER}" version 2>&1)"
RC_4D=$?
set -e
if [ "${RC_4D}" -eq 0 ]; then
  echo "FAIL [4d overrides]: expected non-zero exit" >&2
  exit 1
fi
assert_contains "${OUT_4D}" "http://127.0.0.1:19999/releases/${BIN_NAME}" "4d protocol/port override"
echo "  OK: 4d download protocol/port/insecure overrides"

echo "=== All smoke tests passed for ${TARGET_OS}/${TARGET_ARCH} ==="
