#!/usr/bin/env bash
# Compatibility entry point. Keep positional verify/version-only arguments and
# INPUT_VERSION_* variables while delegating packaging to the Go implementation.
set -euo pipefail
if [[ -n "${APPIMAGE_BINARY:-}" ]]; then
  exec "$APPIMAGE_BINARY" "$@"
fi
script_dir="$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
if ! command -v go >/dev/null 2>&1; then
  echo 'Install Go 1.25+ or set APPIMAGE_BINARY to the standalone appimage binary.' >&2
  exit 1
fi
binary="$(mktemp "${TMPDIR:-/tmp}/appimage-packager.XXXXXXXX")"
trap 'rm -f -- "$binary"' EXIT
(cd "$script_dir" && go build -trimpath -o "$binary" ./cmd/appimage)
"$binary" "$@"
