#!/usr/bin/env bash
set -euo pipefail

# Ultra-fast CI runner for mp-lint:
# - Zero Go toolchain / go install compilation (downloads prebuilt static release binary + SHA256 verify)
# - Zero Python setup / pip overhead (uses system python3 for stdlib plugins)
# - Zero actions/cache upload overhead (parallel curl fetch of mp-lint + ast-grep + rules_repo tarball)

MP_LINT_REPO="${INPUT_MP_LINT_REPO:-machinepulse-ai/mp-lint}"
MP_LINT_VERSION="${INPUT_MP_LINT_VERSION:-v0.2.4}"
AST_GREP_VERSION="${INPUT_AST_GREP_VERSION:-0.51.3}"
GITHUB_API_BASE="${MP_LINT_GITHUB_API_BASE:-https://api.github.com}"
GITHUB_WEB_BASE="${MP_LINT_GITHUB_WEB_BASE:-https://github.com}"
AST_GREP_RELEASE_BASE="${MP_LINT_AST_GREP_RELEASE_BASE:-https://github.com/ast-grep/ast-grep/releases/download}"
CURL_RETRY_COUNT="${MP_LINT_CURL_RETRIES:-3}"
CURL_RETRY_DELAY="${MP_LINT_CURL_RETRY_DELAY:-1}"
CURL_OPTS=(--retry "${CURL_RETRY_COUNT}" --retry-delay "${CURL_RETRY_DELAY}" --retry-all-errors)
INPUT_BASE_REF="${INPUT_BASE_REF:-}"
INPUT_FORMAT="${INPUT_FORMAT:-text}"
INPUT_STRICT="${INPUT_STRICT:-false}"
INPUT_ENABLE_JUDGE="${INPUT_ENABLE_JUDGE:-false}"
INPUT_REQUIRE_AST_GREP="${INPUT_REQUIRE_AST_GREP:-true}"
INPUT_RULES_REPO="${INPUT_RULES_REPO:-}"
INPUT_RULES_REF="${INPUT_RULES_REF:-}"
INPUT_RULES_PATHS="${INPUT_RULES_PATHS:-}"
INPUT_POLICY_PATH="${INPUT_POLICY_PATH:-}"
INPUT_PLUGINS="${INPUT_PLUGINS:-}"
INPUT_REPORT_PATH="${INPUT_REPORT_PATH:-}"
MP_LINT_INSTALL_TOKEN="${MP_LINT_INSTALL_TOKEN:-}"
MP_LINT_APP_OWNER="${MP_LINT_APP_OWNER:-}"

WORK_ROOT="${RUNNER_TEMP:-${TMPDIR:-/tmp}}/mp-lint-ci-$$"
BIN_DIR="${WORK_ROOT}/bin"
DL_DIR="${WORK_ROOT}/dl"
RULES_DIR="${WORK_ROOT}/rules"
mkdir -p "$BIN_DIR" "$DL_DIR" "$RULES_DIR"
cleanup_work() {
  rm -rf "$WORK_ROOT"
}
trap cleanup_work EXIT

verify_sha256() {
  local expected="$1"
  local file="$2"
  local actual
  if command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "$file" | awk '{print $1}')"
  else
    actual="$(shasum -a 256 "$file" | awk '{print $1}')"
  fi
  if [[ "$actual" != "$expected" ]]; then
    echo "error: sha256 mismatch for ${file}: expected ${expected}, got ${actual}" >&2
    return 1
  fi
}

# Fetch a GitHub API URL that redirects to a presigned storage URL without leaking Authorization headers cross-host.
gh_api_download() {
  local url="$1"
  local out="$2"
  local accept="${3:-application/octet-stream}"
  local hdr_args=(-H "Accept: ${accept}" -H "X-GitHub-Api-Version: 2022-11-28")
  if [[ -n "$MP_LINT_INSTALL_TOKEN" ]]; then
    hdr_args+=(-H "Authorization: Bearer ${MP_LINT_INSTALL_TOKEN}")
  fi
  local redirect_url
  redirect_url="$(curl -fsS "${CURL_OPTS[@]}" "${hdr_args[@]}" -o /dev/null -w '%{redirect_url}' "$url")"
  if [[ -n "$redirect_url" ]]; then
    curl -fsSL "${CURL_OPTS[@]}" "$redirect_url" -o "$out"
  else
    curl -fsSL "${CURL_OPTS[@]}" "${hdr_args[@]}" "$url" -o "$out"
  fi
}

fetch_mp_lint() {
  local os_raw arch_raw os arch ver tag asset_name
  os_raw="$(uname -s)"
  arch_raw="$(uname -m)"
  case "$os_raw" in
    Linux)  os="linux" ;;
    Darwin) os="darwin" ;;
    *) echo "error: unsupported OS: ${os_raw}" >&2; return 1 ;;
  esac
  case "$arch_raw" in
    x86_64|amd64)  arch="amd64" ;;
    aarch64|arm64) arch="arm64" ;;
    *) echo "error: unsupported arch: ${arch_raw}" >&2; return 1 ;;
  esac

  local use_token_for_mp_lint=false
  if [[ -n "$MP_LINT_INSTALL_TOKEN" ]]; then
    if [[ -z "$MP_LINT_APP_OWNER" || "$MP_LINT_APP_OWNER" == "${MP_LINT_REPO%%/*}" ]]; then
      use_token_for_mp_lint=true
    fi
  fi

  # If caller explicitly requests a raw 40-char commit SHA, fall back to go install only when go is available.
  if printf '%s' "$MP_LINT_VERSION" | grep -Eq '^[0-9a-fA-F]{40}$'; then
    if ! command -v go >/dev/null 2>&1; then
      echo "error: mp_lint_version='${MP_LINT_VERSION}' is a raw commit SHA and Go is not installed; pass a release tag (e.g. v0.2.3)" >&2
      return 1
    fi
    local git_cfg="${DL_DIR}/gitconfig-mplint"
    if [[ "$use_token_for_mp_lint" == "true" ]]; then
      export GOPRIVATE="github.com/${MP_LINT_REPO%%/*}/*"
      printf '[url "https://x-access-token:%s@github.com/"]\n\tinsteadOf = https://github.com/\n' "$MP_LINT_INSTALL_TOKEN" > "$git_cfg"
      GIT_CONFIG_GLOBAL="$git_cfg" GOBIN="$BIN_DIR" go install -trimpath "github.com/${MP_LINT_REPO}/cmd/mp-lint@${MP_LINT_VERSION}"
    else
      GOBIN="$BIN_DIR" go install -trimpath "github.com/${MP_LINT_REPO}/cmd/mp-lint@${MP_LINT_VERSION}"
    fi
    return 0
  fi

  ver="${MP_LINT_VERSION#v}"
  tag="v${ver}"
  asset_name="mp-lint_${ver}_${os}_${arch}.tar.gz"
  local tar_file="${DL_DIR}/${asset_name}"
  local sum_file="${DL_DIR}/checksums.txt"

  if [[ "$use_token_for_mp_lint" == "false" ]]; then
    # Public release downloads bypass api.github.com to avoid the 60 req/hr unauthenticated IP rate limit
    # and prevent sending a third-party org App token to another org's public release repository.
    local release_base="${GITHUB_WEB_BASE}/${MP_LINT_REPO}/releases/download/${tag}"
    curl -fsSL "${CURL_OPTS[@]}" "${release_base}/${asset_name}" -o "$tar_file" &
    local p1=$!
    curl -fsSL "${CURL_OPTS[@]}" "${release_base}/checksums.txt" -o "$sum_file" &
    local p2=$!
    wait "$p1"
    wait "$p2"
  else
    local rel_json="${DL_DIR}/mp-lint-release.json"
    local api_url="${GITHUB_API_BASE}/repos/${MP_LINT_REPO}/releases/tags/${tag}"
    local hdr_args=(-H "Accept: application/vnd.github+json" -H "X-GitHub-Api-Version: 2022-11-28" -H "Authorization: Bearer ${MP_LINT_INSTALL_TOKEN}")
    curl -fsSL "${CURL_OPTS[@]}" "${hdr_args[@]}" "$api_url" -o "$rel_json"

    local urls
    urls="$(python3 - "$rel_json" "$asset_name" <<'PY'
import json, sys
data = json.load(open(sys.argv[1], encoding="utf-8"))
assets = {a.get("name"): a.get("url") for a in data.get("assets", [])}
tar_url = assets.get(sys.argv[2], "")
sum_url = assets.get("checksums.txt", "")
if not tar_url or not sum_url:
    sys.stderr.write(f"missing release asset {sys.argv[2]} or checksums.txt in tag {data.get('tag_name')}\n")
    sys.exit(1)
print(tar_url)
print(sum_url)
PY
)"
    local tar_url sum_url
    tar_url="$(printf '%s\n' "$urls" | sed -n '1p')"
    sum_url="$(printf '%s\n' "$urls" | sed -n '2p')"

    gh_api_download "$tar_url" "$tar_file" "application/octet-stream" &
    local p1=$!
    gh_api_download "$sum_url" "$sum_file" "application/octet-stream" &
    local p2=$!
    wait "$p1"
    wait "$p2"
  fi

  local expected_sha
  expected_sha="$(awk -v name="$asset_name" '$2 == name {print $1}' "$sum_file")"
  if [[ -z "$expected_sha" ]]; then
    echo "error: ${asset_name} not found in checksums.txt" >&2
    return 1
  fi
  verify_sha256 "$expected_sha" "$tar_file"
  tar -xzf "$tar_file" -C "$BIN_DIR" mp-lint
  chmod +x "$BIN_DIR/mp-lint"
}

fetch_ast_grep() {
  if command -v ast-grep >/dev/null 2>&1; then
    if ast-grep --version 2>/dev/null | grep -Fq " ${AST_GREP_VERSION}"; then
      ln -sf "$(command -v ast-grep)" "$BIN_DIR/ast-grep"
      return 0
    fi
  fi
  local os_raw arch_raw asset expected_sha=""
  os_raw="$(uname -s)"
  arch_raw="$(uname -m)"
  case "${os_raw}:${arch_raw}" in
    Linux:x86_64)
      asset="app-x86_64-unknown-linux-gnu.zip"
      if [[ "$AST_GREP_VERSION" == "0.51.3" ]]; then
        expected_sha="22803eb0c5bf83164fb7fd76d4721d355ecf0c8466ef47342c1ec7d80897ca47"
      fi
      ;;
    Linux:aarch64|Linux:arm64)
      asset="app-aarch64-unknown-linux-gnu.zip"
      if [[ "$AST_GREP_VERSION" == "0.51.3" ]]; then
        expected_sha="5b44fd68e78744934b359b07badce347d4197ed50b341d50f1f99d056ecedb08"
      fi
      ;;
    Darwin:arm64|Darwin:aarch64)
      asset="app-aarch64-apple-darwin.zip"
      ;;
    Darwin:x86_64)
      asset="app-x86_64-apple-darwin.zip"
      ;;
    *) echo "error: unsupported platform for ast-grep: ${os_raw}/${arch_raw}" >&2; return 1 ;;
  esac

  local zip_file="${DL_DIR}/ast-grep.zip"
  local sg_dir="${DL_DIR}/sg-extract"
  mkdir -p "$sg_dir"
  local sg_url="${AST_GREP_RELEASE_BASE}/${AST_GREP_VERSION}/${asset}"
  curl -fsSL "${CURL_OPTS[@]}" "$sg_url" -o "$zip_file"
  if [[ -n "$expected_sha" ]]; then
    verify_sha256 "$expected_sha" "$zip_file"
  fi
  unzip -qo "$zip_file" -d "$sg_dir"
  mv "$sg_dir/ast-grep" "$BIN_DIR/ast-grep"
  chmod +x "$BIN_DIR/ast-grep"
}

fetch_rules_repo() {
  if [[ -z "$INPUT_RULES_REPO" ]]; then
    return 0
  fi
  if ! printf '%s' "$INPUT_RULES_REF" | grep -Eq '^[0-9a-fA-F]{40}$'; then
    echo "error: rules_ref must be an immutable 40-character hexadecimal commit SHA when rules_repo is set (got '${INPUT_RULES_REF}')" >&2
    return 2
  fi
  local rules_tgz="${DL_DIR}/rules-repo.tar.gz"
  if [[ -z "$MP_LINT_INSTALL_TOKEN" ]]; then
    curl -fsSL "${CURL_OPTS[@]}" "${GITHUB_WEB_BASE}/${INPUT_RULES_REPO}/archive/${INPUT_RULES_REF}.tar.gz" -o "$rules_tgz"
  else
    local rules_url="${GITHUB_API_BASE}/repos/${INPUT_RULES_REPO}/tarball/${INPUT_RULES_REF}"
    gh_api_download "$rules_url" "$rules_tgz" "application/vnd.github+json"
  fi
  tar -xzf "$rules_tgz" --strip-components=1 -C "$RULES_DIR"
}

# Fetch mp-lint binary, ast-grep binary, and external rules pack tarball in parallel.
fetch_mp_lint &
PID_MP=$!
fetch_ast_grep &
PID_SG=$!
fetch_rules_repo &
PID_RULES=$!

STATUS=0
wait "$PID_MP" || STATUS=$?
wait "$PID_SG" || STATUS=$?
wait "$PID_RULES" || STATUS=$?
if [[ "$STATUS" -ne 0 ]]; then
  exit "$STATUS"
fi

export PATH="${BIN_DIR}:${PATH}"
export AST_GREP="${BIN_DIR}/ast-grep"
export XDG_CONFIG_HOME="${WORK_ROOT}/xdg"
mkdir -p "${XDG_CONFIG_HOME}"
MP_LINT="${BIN_DIR}/mp-lint"

BASE_REF="${INPUT_BASE_REF}"
if [[ -z "$BASE_REF" ]]; then
  if [[ "${GITHUB_EVENT_NAME:-}" == "pull_request" || "${GITHUB_EVENT_NAME:-}" == "pull_request_target" ]] && git rev-parse --verify --quiet "HEAD^2^{commit}" >/dev/null 2>&1; then
    BASE_REF="HEAD^1"
  elif [[ -n "${GITHUB_BASE_REF:-}" ]]; then
    BASE_REF="origin/${GITHUB_BASE_REF}"
  fi
fi

ARGS=(check --format "${INPUT_FORMAT}")
if [[ -n "$BASE_REF" ]]; then
  ARGS+=(--base "$BASE_REF")
else
  ARGS+=(--all)
fi
if [[ "${INPUT_STRICT}" == "true" ]]; then
  ARGS+=(--strict)
fi
if [[ "${INPUT_ENABLE_JUDGE}" == "true" ]]; then
  ARGS+=(--judge)
fi
if [[ "${INPUT_REQUIRE_AST_GREP}" == "true" ]]; then
  ARGS+=(--require-ast-grep)
fi
if [[ -n "${INPUT_REPORT_PATH}" ]]; then
  ARGS+=(--report "${INPUT_REPORT_PATH}")
fi

if [[ -n "${INPUT_RULES_REPO}" ]]; then
  PACK_ROOT="$(python3 -c 'import os, sys; print(os.path.realpath(sys.argv[1]))' "${RULES_DIR}")"
  resolve_pack_path() {
    local rel="$1"
    local target
    target="$(python3 -c 'import os, sys; print(os.path.realpath(os.path.join(sys.argv[1], sys.argv[2])))' "${PACK_ROOT}" "${rel}")"
    case "$target" in
      "${PACK_ROOT}"|"${PACK_ROOT}/"*) ;;
      *) echo "refusing path outside rules_repo: ${rel}" >&2; exit 2 ;;
    esac
    printf '%s\n' "$target"
  }

  if [[ -n "${INPUT_RULES_PATHS}" ]]; then
    while IFS= read -r raw_item; do
      item="$(printf '%s' "$raw_item" | xargs)"
      [[ -z "$item" ]] && continue
      dir="$(resolve_pack_path "$item")"
      if [[ ! -d "$dir" ]]; then
        echo "rules_paths directory not found in rules_repo: ${item}" >&2
        exit 2
      fi
      ARGS+=(--rules-dir "$dir")
    done < <(printf '%s\n' "${INPUT_RULES_PATHS}" | tr ',' '\n')
  fi

  if [[ -n "${INPUT_POLICY_PATH}" ]]; then
    pol="$(resolve_pack_path "${INPUT_POLICY_PATH}")"
    if [[ ! -f "$pol" ]]; then
      echo "policy_path file not found in rules_repo: ${INPUT_POLICY_PATH}" >&2
      exit 2
    fi
    ARGS+=(--policy-file "$pol")
  fi

  if [[ -n "${INPUT_PLUGINS}" ]]; then
    while IFS= read -r raw_item; do
      item="$(printf '%s' "$raw_item" | xargs)"
      [[ -z "$item" ]] && continue
      pl="$(resolve_pack_path "$item")"
      if [[ ! -f "$pl" ]]; then
        echo "plugin script not found in rules_repo: ${item}" >&2
        exit 2
      fi
      if [[ "$pl" == *.py ]]; then
        ARGS+=(--plugin "python3 '${pl}'")
      else
        ARGS+=(--plugin "'${pl}'")
      fi
    done < <(printf '%s\n' "${INPUT_PLUGINS}" | tr ',' '\n')
  fi
fi

if [[ -f ".mp-lint-boundaries.yml" ]]; then
  "$MP_LINT" schema validate boundaries .mp-lint-boundaries.yml
fi

"$MP_LINT" "${ARGS[@]}"
