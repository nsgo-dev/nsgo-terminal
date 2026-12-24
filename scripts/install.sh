#!/bin/sh
set -eu

REPO="nsgo-dev/nsgo-terminal"
INSTALL_DIR="${WEFT_INSTALL_DIR:-$HOME/.local/bin}"
VERSION="${WEFT_VERSION:-latest}"

uname_s="$(uname -s)"
uname_m="$(uname -m)"

case "$uname_s" in
  Darwin) os="darwin" ;;
  Linux)  os="linux" ;;
  *)
    echo "weft install: unsupported OS '$uname_s'" >&2
    exit 1
    ;;
esac

case "$uname_m" in
  x86_64|amd64)   arch="amd64" ;;
  arm64|aarch64)  arch="arm64" ;;
  *)
    echo "weft install: unsupported architecture '$uname_m'" >&2
    exit 1
    ;;
esac

if [ "$VERSION" = "latest" ]; then
  base_url="https://github.com/${REPO}/releases/latest/download"
else
  base_url="https://github.com/${REPO}/releases/download/${VERSION}"
fi

asset="weft_${os}_${arch}.tar.gz"
tmp_dir="$(mktemp -d)"
trap 'rm -rf "$tmp_dir"' EXIT INT TERM

download() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$1" -o "$2"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$2" "$1"
  else
    echo "weft install: curl or wget is required" >&2
    exit 1
  fi
}

echo "Downloading ${asset}..."
download "${base_url}/${asset}" "${tmp_dir}/${asset}"
download "${base_url}/SHA256SUMS.txt" "${tmp_dir}/SHA256SUMS.txt"

expected="$(awk -v f="$asset" '$2 == f || $2 == ("*" f) { print $1; exit }' "${tmp_dir}/SHA256SUMS.txt")"
if [ -z "$expected" ]; then
  echo "weft install: checksum entry for ${asset} not found in SHA256SUMS.txt" >&2
  exit 1
fi

if command -v sha256sum >/dev/null 2>&1; then
  actual="$(sha256sum "${tmp_dir}/${asset}" | awk '{print $1}')"
elif command -v shasum >/dev/null 2>&1; then
  actual="$(shasum -a 256 "${tmp_dir}/${asset}" | awk '{print $1}')"
else
  echo "weft install: sha256sum or shasum is required to verify checksum" >&2
  exit 1
fi

if [ "$expected" != "$actual" ]; then
  echo "weft install: checksum mismatch for ${asset}" >&2
  echo "  expected: $expected" >&2
  echo "  actual:   $actual" >&2
  exit 1
fi

tar -C "$tmp_dir" -xzf "${tmp_dir}/${asset}" weft
mkdir -p "$INSTALL_DIR"
install -m 0755 "${tmp_dir}/weft" "${INSTALL_DIR}/weft"

echo "Installed weft to ${INSTALL_DIR}/weft"
case ":$PATH:" in
  *":${INSTALL_DIR}:"*) ;;
  *)
    echo "Add ${INSTALL_DIR} to your PATH:"
    echo "  export PATH=\"${INSTALL_DIR}:\$PATH\""
    ;;
esac
