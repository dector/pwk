#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 1 ]]; then
  echo "Usage: bash server/bundle-moejs.sh OUTPUT|--embed|--check-embed" >&2
  exit 2
fi

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
embedded="$root/server/internal/durableruntime/guest.js.gz"
case $1 in
  --embed|--check-embed)
    expected_bun=$(<"$root/.bun-version")
    if [[ $(bun --version) != "$expected_bun" ]]; then
      echo "Bundling the embedded engine requires Bun $expected_bun (see .bun-version)." >&2
      exit 1
    fi
    temp=$(mktemp -d)
    trap 'rm -rf -- "$temp"' EXIT
    guest="$temp/guest.js"
    ;;
  /*) guest=$1 ;;
  *) guest="$PWD/$1" ;;
esac
mkdir -p "$(dirname -- "$guest")"
cd "$root/worker"
bun --no-env-file install --frozen-lockfile
bun --no-env-file build moejs/index.js --target=browser --format=esm \
  --minify-syntax --minify-whitespace --external 'node:*' --outfile "$guest"

case $1 in
  --embed) gzip -n -9 -c "$guest" > "$temp/guest.js.gz"; mv -- "$temp/guest.js.gz" "$embedded" ;;
  --check-embed)
    if ! gzip -dc "$embedded" | cmp -s - "$guest"; then
      echo "Embedded engine is out of date. Run: bash server/bundle-moejs.sh --embed" >&2
      exit 1
    fi
    ;;
esac
