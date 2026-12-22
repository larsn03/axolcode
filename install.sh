#!/usr/bin/env bash
# AxolCode installer — fetches the latest linux/amd64 release binary.
#   curl -fsSL https://raw.githubusercontent.com/larsn03/axolcode/main/install.sh | bash
set -euo pipefail

REPO="larsn03/axolcode"
BIN="axol"
PREFIX="${AXOLCODE_PREFIX:-$HOME/.local/bin}"
raw() { printf '\033[%sm%s\033[0m' "${1:-}" "${2:-}"; }

os="$(uname -s | tr '[:upper:]' '[:lower:]')"
arch="$(uname -m)"
if [ "$os" != "linux" ] || [ "$arch" != "x86_64" ]; then
  echo "AxolCode ships linux/amd64 binaries; got $os/$arch." >&2
  echo "Build from source instead: go build ./cmd/axol" >&2
  exit 1
fi

if command -v "$BIN" >/dev/null 2>&1 && [ "$(command -v "$BIN")" != "$PREFIX/$BIN" ] && [ -z "${AXOLCODE_FORCE:-}" ]; then
  echo "Found a different '$BIN' already on PATH at $(command -v "$BIN")." >&2
  echo "Re-run with AXOLCODE_FORCE=1 to install to $PREFIX anyway." >&2
  exit 1
fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

tag="$(curl -fsSL "https://api.github.com/repos/$REPO/releases/latest" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -1)"
[ -n "$tag" ] || { echo "could not determine latest release" >&2; exit 1; }

url="https://github.com/$REPO/releases/download/$tag/axolcode-linux-amd64.tar.gz"
echo "downloading $tag ($os/$arch) ..."
curl -fsSL "$url" -o "$tmp/axol.tar.gz"

if curl -fsSL "$url.sha256" -o "$tmp/axol.tar.gz.sha256" 2>/dev/null; then
  ( cd "$tmp" && echo "$(cut -d' ' -f1 axol.tar.gz.sha256)  axol.tar.gz" | sha256sum -c - ) || {
    echo "sha256 mismatch — refusing to install" >&2; exit 1; }
fi

tar -xzf "$tmp/axol.tar.gz" -C "$tmp" axolcode-linux-amd64
mkdir -p "$PREFIX"
mv "$tmp/axolcode-linux-amd64" "$PREFIX/$BIN"
chmod 755 "$PREFIX/$BIN"

echo "$(raw '38;5;213' 'installed') $PREFIX/$BIN ($tag)"
case ":$PATH:" in
  *":$PREFIX:"*) ;;
  *) echo "note: add $PREFIX to your PATH to run 'axol'" ;;
esac
echo "run $(raw 1 'axol doctor') to check your model endpoints, then $(raw 1 'axol') to start."
