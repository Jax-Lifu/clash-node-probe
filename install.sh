#!/usr/bin/env sh
set -eu

REPO="${REPO:-Jax-Lifu/clash-node-probe}"
VERSION="${VERSION:-}"
INSTALL_DIR="${INSTALL_DIR:-}"
BINARY_NAME="clash-node-probe"

log() {
  printf '%s\n' "$*"
}

fail() {
  printf 'Error: %s\n' "$*" >&2
  exit 1
}

detect_downloader() {
  if command -v curl >/dev/null 2>&1; then
    printf 'curl'
  elif command -v wget >/dev/null 2>&1; then
    printf 'wget'
  else
    fail "curl or wget is required"
  fi
}

download_file() {
  downloader="$1"
  url="$2"
  dest="$3"
  if [ "$downloader" = "curl" ]; then
    curl -fsSL -o "$dest" "$url"
  else
    wget -qO "$dest" "$url"
  fi
}

fetch_text() {
  downloader="$1"
  url="$2"
  if [ "$downloader" = "curl" ]; then
    curl -fsSL "$url"
  else
    wget -qO- "$url"
  fi
}

resolve_latest_version() {
  downloader="$1"
  latest_url="https://github.com/${REPO}/releases/latest"
  tag=""

  if [ "$downloader" = "curl" ]; then
    effective_url="$(curl -fsSL -o /dev/null -w '%{url_effective}' "$latest_url" 2>/dev/null || true)"
    case "$effective_url" in
      */releases/tag/*)
        tag="${effective_url##*/releases/tag/}"
        tag="${tag%%[?#]*}"
        ;;
    esac
  else
    loc_line="$(wget --spider --max-redirect=0 "$latest_url" 2>&1 | grep -i '^Location:' | head -n 1 || true)"
    case "$loc_line" in
      */releases/tag/*)
        tag="${loc_line##*/releases/tag/}"
        tag="$(printf '%s' "$tag" | tr -d '\r\n' | sed 's/[[:space:]]*$//')"
        tag="${tag%%[?#]*}"
        ;;
    esac
  fi

  if [ -z "$tag" ]; then
    api_url="https://api.github.com/repos/${REPO}/releases/latest"
    api_json="$(fetch_text "$downloader" "$api_url" 2>/dev/null || true)"
    tag="$(printf '%s' "$api_json" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
  fi

  if [ -z "$tag" ]; then
    fail "failed to resolve latest release version for ${REPO} (you can set VERSION=v1.0.0 explicitly)"
  fi
  printf '%s' "$tag"
}

detect_os() {
  os_raw="$(uname -s)"
  case "$os_raw" in
    Darwin) printf 'darwin' ;;
    Linux) printf 'linux' ;;
    *) fail "unsupported OS: ${os_raw}" ;;
  esac
}

detect_arch() {
  arch_raw="$(uname -m)"
  case "$arch_raw" in
    x86_64|amd64) printf 'amd64' ;;
    arm64|aarch64) printf 'arm64' ;;
    *) fail "unsupported architecture: ${arch_raw}" ;;
  esac
}

compute_sha256() {
  file="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$file" | awk '{print tolower($1)}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$file" | awk '{print tolower($1)}'
  else
    fail "sha256sum or shasum is required for checksum verification"
  fi
}

lookup_expected_sha256() {
  sums_file="$1"
  asset_name="$2"
  awk -v target="$asset_name" '
    NF >= 2 {
      sum = tolower($1)
      file = $2
      sub(/^\*/, "", file)
      n = split(file, parts, "/")
      base = parts[n]
      if (file == target || base == target) {
        print sum
        exit 0
      }
    }
  ' "$sums_file"
}

main() {
  downloader="$(detect_downloader)"
  os="$(detect_os)"
  arch="$(detect_arch)"

  if [ -z "$VERSION" ]; then
    log "Resolving latest version for ${REPO}..."
    VERSION="$(resolve_latest_version "$downloader")"
  fi

  if [ -z "$INSTALL_DIR" ]; then
    if [ -d "/usr/local/bin" ] && [ -w "/usr/local/bin" ]; then
      INSTALL_DIR="/usr/local/bin"
    else
      INSTALL_DIR="${HOME}/.local/bin"
    fi
  fi

  asset_name="${BINARY_NAME}-${os}-${arch}"
  base_url="https://github.com/${REPO}/releases/download/${VERSION}"
  bin_url="${base_url}/${asset_name}"
  sums_url="${base_url}/SHA256SUMS.txt"

  tmp_dir="$(mktemp -d 2>/dev/null || mktemp -d -t "${BINARY_NAME}")"
  trap 'rm -rf "$tmp_dir"' EXIT INT TERM

  tmp_bin="${tmp_dir}/${asset_name}"
  tmp_sums="${tmp_dir}/SHA256SUMS.txt"

  log "Downloading ${asset_name} (${VERSION})..."
  download_file "$downloader" "$bin_url" "$tmp_bin" || fail "failed to download ${bin_url}"
  download_file "$downloader" "$sums_url" "$tmp_sums" || fail "failed to download ${sums_url}"

  expected_sum="$(lookup_expected_sha256 "$tmp_sums" "$asset_name")"
  if [ -z "$expected_sum" ]; then
    fail "checksum entry for ${asset_name} not found in SHA256SUMS.txt"
  fi

  actual_sum="$(compute_sha256 "$tmp_bin")"
  if [ "$actual_sum" != "$expected_sum" ]; then
    fail "SHA256 mismatch for ${asset_name} (expected ${expected_sum}, got ${actual_sum})"
  fi
  log "SHA256 verified: ${actual_sum}"

  mkdir -p "$INSTALL_DIR"
  target_path="${INSTALL_DIR}/${BINARY_NAME}"
  chmod 0755 "$tmp_bin"
  mv -f "$tmp_bin" "$target_path"

  log "Installed to ${target_path}"
  case ":${PATH:-}:" in
    *":${INSTALL_DIR}:"*) ;;
    *)
      log "Warning: ${INSTALL_DIR} is not in your PATH."
      log "Add it with: export PATH=\"${INSTALL_DIR}:\$PATH\""
      ;;
  esac

  "$target_path" --version
}

main "$@"
