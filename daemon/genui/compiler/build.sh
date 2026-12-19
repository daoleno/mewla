#!/usr/bin/env bash
# Builds NSH's TSX compiler (nsh-bundler's compile_module, without its bundler) to WebAssembly for the daemon:
# daemon/genui/compiler.wasm.gz, which genui/compile.go runs in process with wazero on every OS the daemon ships for.
# Rerun after an NSH upgrade (the nsh-bundler pin here follows client/scripts/fetch-nsh.sh) and commit the result.
#
#   daemon/genui/compiler/build.sh      needs rustup's wasm32-unknown-unknown target
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
target="${CARGO_TARGET_DIR:-${MEWLA_CACHE_DIR:-$HOME/.cache/mewla}/genui-wasm-target}"
(cd "$here" && CARGO_TARGET_DIR="$target" cargo build --release --locked --target wasm32-unknown-unknown)
gzip -9 -n -c "$target/wasm32-unknown-unknown/release/mewla_genui_compiler.wasm" > "$here/../compiler.wasm.gz"
ls -l "$here/../compiler.wasm.gz"
