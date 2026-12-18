# shellcheck shell=bash
# Source this file to get the sandbox QA environment in your shell:
#   . scripts/qa/env.sh
# It exports the shared-library / font / browser paths needed by Playwright Chromium
# and adds the local toolchains (Go, Playwright CLI) to PATH. It does not start or
# stop any service; see scripts/dev-db.sh for PostgreSQL.

if [ -n "${BASH_SOURCE[0]:-}" ]; then
  _qa_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
else
  _qa_root="$(pwd)"
fi

export DEEPWRITE_ROOT="$_qa_root"
export DEEPWRITE_TOOLS_DIR="$_qa_root/.tools"

# Shared libraries extracted for Chromium (and PostgreSQL) under .tools/sysroot.
_qa_sysroot="$_qa_root/.tools/sysroot"
export LD_LIBRARY_PATH="$_qa_sysroot/usr/lib/x86_64-linux-gnu:$_qa_sysroot/lib/x86_64-linux-gnu:$_qa_root/.tools/pgroot/usr/lib/x86_64-linux-gnu${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"

# Fonts (DejaVu, Liberation, Unifont, Noto Color Emoji, Noto CJK) extracted into sysroot.
export FONTCONFIG_FILE="$_qa_sysroot/etc/fonts/fonts.conf"

# Keep all scratch/browser state inside the workspace (the sandbox /tmp is a small,
# shared tmpfs that can be full; Chromium/Playwright need writable temp + profile dirs).
export TMPDIR="$_qa_root/.cache/tmp/playwright"
export XDG_CONFIG_HOME="$_qa_root/.cache/chromium/config"
export XDG_CACHE_HOME="$_qa_root/.cache/chromium/cache"
export PLAYWRIGHT_BROWSERS_PATH="$_qa_root/.cache/ms-playwright"
mkdir -p "$TMPDIR" "$XDG_CONFIG_HOME" "$XDG_CACHE_HOME" "$_qa_root/.cache/qa" 2>/dev/null || true

# Local toolchains and helpers.
export PATH="$_qa_root/.tools/go/bin:$_qa_root/.tools/qa/node_modules/.bin:$_qa_root/scripts/qa:$PATH"

# Default application database URL (matches scripts/dev-db.sh).
export DATABASE_URL="${DATABASE_URL:-postgres://deepwrite:deepwrite@127.0.0.1:5432/deepwrite?sslmode=disable}"

unset _qa_root _qa_sysroot
