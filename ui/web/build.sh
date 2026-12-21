#!/bin/sh
set -eu

output=../dist/ui
mkdir -p "$output"
GOOS=js GOARCH=wasm go build -o "$output/main.wasm" .
go_gui_dir=$(go list -m -f '{{.Dir}}' github.com/go-gui-org/go-gui)
for src in "$(go env GOROOT)/lib/wasm/wasm_exec.js" "$go_gui_dir/gui/backend/web/gogui.js" web/index.html; do
    dest="$output/${src##*/}"
    if ! cmp -s "$src" "$dest"; then
        install -m 644 "$src" "$dest"
    fi
done
