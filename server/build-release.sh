#!/usr/bin/env bash
set -euo pipefail

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
expected_bun=$(<"$root/.bun-version")
if [[ $(bun --version) != "$expected_bun" ]]; then
  echo "Building pwkd requires Bun $expected_bun (see .bun-version)." >&2
  exit 1
fi

worker_bin="$root/server/cmd/server/worker-bin"
mkdir -p "$worker_bin" "$root/dist"
(
  cd "$root/worker"
  bun install --frozen-lockfile
  bun build --compile --target=bun-linux-x64-baseline \
    --no-compile-autoload-dotenv --no-compile-autoload-bunfig \
    --outfile "$worker_bin/pwk-worker" index.ts
)
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1 go -C "$root/server" build \
  -trimpath -tags embedded_worker -o "$root/dist/pwkd-linux-amd64" ./cmd/server
