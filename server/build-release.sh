#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 0 ]]; then
  echo "Usage: bash server/build-release.sh" >&2
  exit 2
fi

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
expected_bun=$(<"$root/.bun-version")
if [[ $(bun --version) != "$expected_bun" ]]; then
  echo "Building pwkd requires Bun $expected_bun (see .bun-version)." >&2
  exit 1
fi

mkdir -p "$root/dist"
bash "$root/server/bundle-moejs.sh" --check-embed
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1 go -C "$root/server" build \
  -trimpath -tags 'embedded_moejs purego' -o "$root/dist/pwkd-linux-amd64" ./cmd/server
cat "$root/server/licenses/go-python.txt" "$root/server/licenses/CPython.txt" > "$root/dist/pwkd-third-party-notices.txt"
