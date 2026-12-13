#!/usr/bin/env bash
set -euo pipefail

if [[ $# -gt 1 || ($# -eq 1 && $1 != --moejs && $1 != --bun) ]]; then
  echo "Usage: bash server/build-release.sh [--moejs|--bun]" >&2
  exit 2
fi

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
expected_bun=$(<"$root/.bun-version")
if [[ $(bun --version) != "$expected_bun" ]]; then
  echo "Building pwkd requires Bun $expected_bun (see .bun-version)." >&2
  exit 1
fi

mkdir -p "$root/dist"
if [[ ${1:-} != --bun ]]; then
  bash "$root/server/bundle-moejs.sh" "$root/server/cmd/server/moejs-bin/guest.js"
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1 go -C "$root/server" build \
    -trimpath -tags 'embedded_moejs purego' -o "$root/dist/pwkd-linux-amd64" ./cmd/server
  exit 0
fi

worker_bin="$root/server/cmd/server/worker-bin"
mkdir -p "$worker_bin"
(
  cd "$root/worker"
  bun --no-env-file install --frozen-lockfile
  bun --no-env-file build --compile --target=bun-linux-x64-baseline \
    --no-compile-autoload-dotenv --no-compile-autoload-bunfig \
    --outfile "$worker_bin/pwk-worker" index.ts
)
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1 go -C "$root/server" build \
  -trimpath -tags embedded_worker -ldflags '-X main.defaultServerEngine=bun' \
  -o "$root/dist/pwkd-bun-linux-amd64" ./cmd/server
