#!/usr/bin/env bash
# DeepWrite local dev PostgreSQL (no Docker / no root).
#
# Runs a self-contained PostgreSQL 15.18 (Debian bookworm binaries, extracted
# under .tools/pgroot) with pgvector 1.0.0 on 127.0.0.1:5432 using shared
# libraries extracted into .tools/sysroot. The data directory lives in
# .tools/pgdata and the server log in .tools/pg.log.
#
# Usage:
#   scripts/dev-db.sh start    # init on first run, start, ensure role/db/extension
#   scripts/dev-db.sh stop     # fast shutdown
#   scripts/dev-db.sh status   # exit 0 if accepting connections, 1 otherwise
#   scripts/dev-db.sh reset    # stop, wipe .tools/pgdata, recreate + start
#   scripts/dev-db.sh psql [psql args...]   # psql as deepwrite/deepwrite
#   scripts/dev-db.sh logs     # tail the server log
#
# Environment overrides:
#   PGPORT (5432), PGDATA, DATABASE_URL
# Default connection string:
#   postgres://deepwrite:deepwrite@127.0.0.1:5432/deepwrite?sslmode=disable
#
# Notes: auth is "trust" on the loopback interface only (role deepwrite still
# has the password "deepwrite", so the URL above works unchanged). JIT is
# disabled because libLLVM-14 is not installed in the sandbox; all queries
# work, they just run interpreted.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

TOOLS="${DEEPWRITE_TOOLS_DIR:-$ROOT/.tools}"
PGROOT="$TOOLS/pgroot"
SYSROOT="$TOOLS/sysroot"
PGBIN="$PGROOT/usr/lib/postgresql/15/bin"
PGSHARE="$PGROOT/usr/share/postgresql/15"
PGDATA="${PGDATA:-$TOOLS/pgdata}"
PGLOG="${PGLOG:-$TOOLS/pg.log}"
SOCKDIR="$TOOLS/run"
PGPORT="${PGPORT:-5432}"
PGHOST="127.0.0.1"
APP_USER="deepwrite"
APP_PASS="deepwrite"
APP_DB="deepwrite"
DATABASE_URL="${DATABASE_URL:-postgres://$APP_USER:$APP_PASS@$PGHOST:$PGPORT/$APP_DB?sslmode=disable}"

# The Debian PostgreSQL binaries were compiled for /usr/lib/postgresql/15 and
# /usr/share/postgresql/15; PostgreSQL's relocation logic resolves those
# relative to the executable, so running them from .tools/pgroot just works as
# long as the tree keeps its layout and the shared libraries are on the loader
# path (libicu72, libxml2, libreadline, libpq are not installed system-wide).
export LD_LIBRARY_PATH="$SYSROOT/usr/lib/x86_64-linux-gnu:$SYSROOT/lib/x86_64-linux-gnu:$PGROOT/usr/lib/x86_64-linux-gnu${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
export PATH="$PGBIN:$PATH"

log() { printf '[dev-db] %s\n' "$*" >&2; }
die() { printf '[dev-db] ERROR: %s\n' "$*" >&2; exit 1; }

preflight() {
  [ -x "$PGBIN/postgres" ] || die "PostgreSQL binaries not found at $PGBIN (expected PostgreSQL 15 extracted under .tools/pgroot)."
  [ -x "$PGBIN/initdb" ] || die "initdb not found at $PGBIN."
  [ -f "$PGSHARE/extension/vector.control" ] || die "pgvector is not installed under $PGSHARE/extension (missing vector.control)."
  [ -f "$SYSROOT/usr/lib/x86_64-linux-gnu/libicuuc.so.72" ] || die "sysroot libraries missing under $SYSROOT (libicu72/libxml2)."
}

is_up() {
  "$PGBIN/pg_ctl" -D "$PGDATA" status >/dev/null 2>&1
}

ensure_initialized() {
  if [ -f "$PGDATA/PG_VERSION" ]; then
    return 0
  fi
  log "initializing data directory $PGDATA"
  rm -rf "$PGDATA"
  mkdir -p "$PGDATA"
  "$PGBIN/initdb" -D "$PGDATA" -U postgres --auth=trust --no-locale --encoding=UTF8 >/dev/null
  # Local-only, no JIT (libLLVM-14 is not available in the sandbox).
  cat >> "$PGDATA/postgresql.conf" <<'EOF'

# --- added by scripts/dev-db.sh ---
listen_addresses = '127.0.0.1'
jit = off
EOF
}

psql_super() {
  # Superuser access to the dev cluster over loopback TCP (trust auth).
  "$PGBIN/psql" -h "$PGHOST" -p "$PGPORT" -U postgres -d postgres \
    -v ON_ERROR_STOP=1 -X -q "$@"
}

ensure_app_objects() {
  local have_role have_db
  have_role="$("$PGBIN/psql" -h "$PGHOST" -p "$PGPORT" -U postgres -d postgres -X -Atc \
    "SELECT 1 FROM pg_roles WHERE rolname = '$APP_USER'" 2>/dev/null || true)"
  if [ "$have_role" != "1" ]; then
    psql_super -c "CREATE ROLE $APP_USER LOGIN PASSWORD '$APP_PASS'"
    log "created role $APP_USER"
  fi
  have_db="$("$PGBIN/psql" -h "$PGHOST" -p "$PGPORT" -U postgres -d postgres -X -Atc \
    "SELECT 1 FROM pg_database WHERE datname = '$APP_DB'" 2>/dev/null || true)"
  if [ "$have_db" != "1" ]; then
    "$PGBIN/createdb" -h "$PGHOST" -p "$PGPORT" -U postgres -O "$APP_USER" "$APP_DB"
    log "created database $APP_DB (owner $APP_USER)"
  fi
  "$PGBIN/psql" -h "$PGHOST" -p "$PGPORT" -U postgres -d "$APP_DB" -X -q \
    -v ON_ERROR_STOP=1 -c "SET client_min_messages = warning" \
    -c "CREATE EXTENSION IF NOT EXISTS vector" >/dev/null
}

wait_ready() {
  local i
  for i in $(seq 1 30); do
    if "$PGBIN/pg_isready" -h "$PGHOST" -p "$PGPORT" -q; then
      return 0
    fi
    sleep 0.3
  done
  return 1
}

cmd_start() {
  preflight
  mkdir -p "$TOOLS" "$SOCKDIR"
  ensure_initialized
  if is_up; then
    log "PostgreSQL already running on $PGHOST:$PGPORT"
  else
    log "starting PostgreSQL 15.18 on $PGHOST:$PGPORT (log: $PGLOG)"
    "$PGBIN/pg_ctl" -D "$PGDATA" -l "$PGLOG" -o "-p $PGPORT -h $PGHOST -k $SOCKDIR" -w start >/dev/null
  fi
  wait_ready || { tail -n 30 "$PGLOG" >&2 || true; die "PostgreSQL did not become ready; see $PGLOG"; }
  ensure_app_objects
  log "ready: $DATABASE_URL"
}

cmd_stop() {
  preflight
  if is_up; then
    log "stopping PostgreSQL"
    "$PGBIN/pg_ctl" -D "$PGDATA" -m fast -w stop >/dev/null
    log "stopped"
  else
    log "PostgreSQL is not running"
  fi
}

cmd_status() {
  preflight
  local rc=0
  if is_up; then
    echo "postgres:  running (pid $(head -1 "$PGDATA/postmaster.pid" 2>/dev/null || echo '?'))"
  else
    echo "postgres:  stopped"
    rc=1
  fi
  if "$PGBIN/pg_isready" -h "$PGHOST" -p "$PGPORT" -q; then
    echo "accepting: yes ($PGHOST:$PGPORT)"
  else
    echo "accepting: no ($PGHOST:$PGPORT)"
    rc=1
  fi
  echo "data dir:  $PGDATA"
  echo "log file:  $PGLOG"
  echo "url:       $DATABASE_URL"
  if [ "$rc" -eq 0 ]; then
    # Best-effort extension check.
    local ver
    ver="$(PGPASSWORD="$APP_PASS" "$PGBIN/psql" "$DATABASE_URL" -X -Atc \
      "SELECT extversion FROM pg_extension WHERE extname = 'vector'" 2>/dev/null || true)"
    echo "pgvector:  ${ver:-unknown}"
  fi
  return "$rc"
}

cmd_reset() {
  preflight
  local was_up=0
  if is_up; then
    was_up=1
    log "stopping PostgreSQL for reset"
    "$PGBIN/pg_ctl" -D "$PGDATA" -m fast -w stop >/dev/null || true
  fi
  log "removing data directory $PGDATA"
  rm -rf "$PGDATA"
  : > "$PGLOG" 2>/dev/null || true
  cmd_start
  if [ "$was_up" -eq 1 ]; then
    log "reset complete (cluster is running and empty apart from role/db/vector extension)"
  fi
}

cmd_psql() {
  preflight
  # Explicit connection args supplied by the caller take precedence over the URL.
  PGPASSWORD="$APP_PASS" exec "$PGBIN/psql" "$DATABASE_URL" "$@"
}

cmd_logs() {
  preflight
  [ -f "$PGLOG" ] || die "no log file at $PGLOG yet"
  tail -n "${1:-60}" "$PGLOG"
}

usage() {
  sed -n '2,25p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

case "${1:-}" in
  start)  shift; cmd_start "$@" ;;
  stop)   shift; cmd_stop "$@" ;;
  status) shift; cmd_status "$@" ;;
  reset)  shift; cmd_reset "$@" ;;
  psql)   shift; cmd_psql "$@" ;;
  logs)   shift; cmd_logs "$@" ;;
  help|-h|--help|"") usage ;;
  *) usage >&2; die "unknown command: $1" ;;
esac
