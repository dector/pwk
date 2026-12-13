#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 1 ]]; then
  echo "Usage: bash server/bundle-moejs.sh OUTPUT" >&2
  exit 2
fi

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
guest=$1
if [[ $guest != /* ]]; then
  guest="$PWD/$guest"
fi
mkdir -p "$(dirname -- "$guest")"
cd "$root/worker"
bun --no-env-file install --frozen-lockfile
bun --no-env-file build moejs/index.js --target=browser --format=esm \
  --minify-syntax --minify-whitespace --external 'node:*' --outfile "$guest"
