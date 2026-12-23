#!/usr/bin/env bash
# scripts/restore.sh
# Restore a NetWatcher backup made by scripts/backup.sh (run on the new server,
# from a checkout of this repo).
#
# Steps:
#   1. verify the archive (sha256 if the .sha256 file sits next to it)
#   2. put config back: .env, Caddyfile(s), clickhouse-config.xml, geoip/, oui/
#      (existing files are kept as <name>.pre-restore-<timestamp>)
#   3. start only postgres + clickhouse, keep the controller stopped
#   4. pg_restore the Postgres dump (replaces existing objects)
#   5. drop + recreate each ClickHouse table and load its rows
#   6. check row counts against the backup, then start the full stack
#
# Usage:
#   scripts/restore.sh BACKUP.tar.gz [-f COMPOSE_FILE] [--yes] [--skip-config] [--no-start]
#
#   -f FILE         compose file (default: docker-compose.yml); repeatable
#   --yes           do not ask before overwriting the databases
#   --skip-config   restore the databases only, leave config files alone
#   --no-start      do not start the rest of the stack at the end
#   --work-dir DIR    scratch space for the unpacked dumps (default: ./backups).
#                     Not /tmp: on many servers it is a small RAM disk.

set -Eeuo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

ARCHIVE=""
COMPOSE_FILES=()
WORK_BASE="${WORK_DIR:-./backups}"
ASSUME_YES=0
SKIP_CONFIG=0
NO_START=0

while [[ $# -gt 0 ]]; do
    case "$1" in
        -f) COMPOSE_FILES+=("$2"); shift 2 ;;
        --yes|-y) ASSUME_YES=1; shift ;;
        --skip-config) SKIP_CONFIG=1; shift ;;
        --no-start) NO_START=1; shift ;;
        --work-dir) WORK_BASE="$2"; shift 2 ;;
        -h|--help) sed -n '2,24p' "$0"; exit 0 ;;
        -*) echo "Unknown option: $1" >&2; exit 2 ;;
        *) ARCHIVE="$1"; shift ;;
    esac
done
[[ ${#COMPOSE_FILES[@]} -eq 0 ]] && COMPOSE_FILES=(docker-compose.yml)

log()  { echo -e "\033[0;32m[restore]\033[0m $*"; }
warn() { echo -e "\033[1;33m[restore]\033[0m $*" >&2; }
die()  { echo -e "\033[0;31m[restore]\033[0m $*" >&2; exit 1; }

[[ -n "$ARCHIVE" ]] || die "usage: $0 BACKUP.tar.gz [options]   (see --help)"
[[ -f "$ARCHIVE" ]] || die "archive not found: $ARCHIVE"
ARCHIVE="$(cd "$(dirname "$ARCHIVE")" && pwd)/$(basename "$ARCHIVE")"

cd "$ROOT"

if docker compose version >/dev/null 2>&1; then DC=(docker compose); else DC=(docker-compose); fi
for f in "${COMPOSE_FILES[@]}"; do DC+=(-f "$f"); done

pg() { "${DC[@]}" exec -T postgres sh -c "$1"; }
ch() { "${DC[@]}" exec -T clickhouse sh -c "clickhouse-client --user \"\${CLICKHOUSE_USER:-default}\" --password \"\${CLICKHOUSE_PASSWORD:-}\" $1"; }

# ---- 1. Verify + extract ----
if [[ -f "$ARCHIVE.sha256" ]]; then
    log "Checking sha256"
    ( cd "$(dirname "$ARCHIVE")" && { sha256sum -c "$(basename "$ARCHIVE").sha256" 2>/dev/null || shasum -a 256 -c "$(basename "$ARCHIVE").sha256"; } ) >/dev/null \
        || die "checksum mismatch: the archive is damaged or incomplete"
else
    warn "no $ARCHIVE.sha256 next to the archive; skipping checksum"
fi

# Scratch space on real disk, not /tmp (often a small tmpfs).
mkdir -p "$WORK_BASE"
WORK="$(mktemp -d "$(cd "$WORK_BASE" && pwd)/.work.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT
tar -C "$WORK" -xzf "$ARCHIVE"
SRC="$(find "$WORK" -mindepth 1 -maxdepth 1 -type d -name 'netwatcher-backup-*' | head -n1)"
[[ -n "$SRC" && -f "$SRC/MANIFEST" ]] || die "not a backup made by scripts/backup.sh"

log "Backup info:"
sed 's/^/    /' "$SRC/MANIFEST"
sed 's/^/    clickhouse rows: /' "$SRC/clickhouse/tables.txt"
CH_DB="$(grep '^clickhouse_db=' "$SRC/MANIFEST" | cut -d= -f2)"
CH_DB="${CH_DB:-default}"

if [[ $ASSUME_YES -ne 1 ]]; then
    echo
    echo "This REPLACES the Postgres and ClickHouse data of the stack in $ROOT."
    read -r -p "Continue? [y/N] " ans
    [[ "$ans" =~ ^[Yy]$ ]] || die "aborted"
fi

# ---- 2. Config ----
if [[ $SKIP_CONFIG -eq 0 ]]; then
    log "Restoring config"
    TS="$(date +%Y%m%d-%H%M%S)"
    for src in "$SRC"/config/* "$SRC"/config/.env; do
        [[ -e "$src" ]] || continue
        name="$(basename "$src")"
        # Compose files come from the repo checkout; only restore them if missing.
        if [[ "$name" == docker-compose*.yml && -f "$name" ]]; then continue; fi
        if [[ -e "$name" ]]; then
            if [[ -f "$name" ]] && cmp -s "$src" "$name"; then continue; fi
            mv "$name" "$name.pre-restore-$TS"
            warn "  kept old $name as $name.pre-restore-$TS"
        fi
        cp -Rp "$src" "$name"
        log "  $name"
    done
    [[ -f .env ]] && chmod 600 .env
else
    [[ -f .env ]] || die ".env missing and --skip-config given"
fi

# ---- 3. Databases only ----
log "Starting postgres + clickhouse (controller stays stopped)"
"${DC[@]}" stop controller >/dev/null 2>&1 || true
"${DC[@]}" up -d postgres clickhouse

wait_healthy() {
    local svc="$1" id state i
    id="$("${DC[@]}" ps -q "$svc")"
    for i in $(seq 1 90); do
        state="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "$id" 2>/dev/null || echo unknown)"
        [[ "$state" == healthy ]] && return 0
        sleep 2
    done
    die "$svc did not become healthy (last state: $state)"
}
wait_healthy postgres
wait_healthy clickhouse

# ---- 4. Postgres ----
log "Restoring Postgres"
pg 'pg_restore -U "$POSTGRES_USER" -d "$POSTGRES_DB" --clean --if-exists --no-owner --no-acl --exit-on-error --single-transaction' \
    < "$SRC/postgres/netwatcher.dump"
PG_TABLES="$(pg 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "select count(*) from information_schema.tables where table_schema = '"'"'public'"'"'"' | tr -d '\r')"
PG_EXPECTED="$(grep '^postgres_public_tables=' "$SRC/MANIFEST" | cut -d= -f2)"
log "  public tables: $PG_TABLES (backup had $PG_EXPECTED)"

# ---- 5. ClickHouse ----
log "Restoring ClickHouse database '$CH_DB'"
ch "-q 'CREATE DATABASE IF NOT EXISTS \`$CH_DB\`'"
# Small insert blocks so a low-RAM server (ClickHouse caps itself at ~90% of
# RAM) does not run out of memory: by default the server buffers up to 256 MB
# of incoming rows per block before writing a part.
CH_INSERT_SETTINGS="--max_insert_block_size=50000 --min_insert_block_size_rows=50000 --min_insert_block_size_bytes=16777216 --max_threads=1 --max_insert_threads=1"
FAIL=0
# fd 3: docker compose exec reads stdin and would swallow the table list.
while read -r t expected <&3; do
    [[ -n "$t" ]] || continue
    ch "-q 'DROP TABLE IF EXISTS \`$CH_DB\`.\`$t\` SYNC'"
    ch "--multiquery" < "$SRC/clickhouse/schema/$t.sql"
    if [[ -s "$SRC/clickhouse/data/$t.native" ]]; then
        ch "$CH_INSERT_SETTINGS -q 'INSERT INTO \`$CH_DB\`.\`$t\` FORMAT Native'" < "$SRC/clickhouse/data/$t.native"
    fi
    got="$(ch "-q 'SELECT count() FROM \`$CH_DB\`.\`$t\`'" | tr -d '\r')"
    if [[ "$got" -ge "$expected" ]]; then
        log "  $t: $got rows"
    else
        # TTL can drop rows that aged out between backup and restore.
        warn "  $t: $got rows, backup counted $expected (rows past the retention TTL are dropped)"
        [[ "$got" -eq 0 ]] && FAIL=1
    fi
done 3< "$SRC/clickhouse/tables.txt"
[[ $FAIL -eq 0 ]] || die "a ClickHouse table came back empty; not starting the stack"

# ---- 6. Start ----
if [[ $NO_START -eq 1 ]]; then
    log "Done. Start the stack with: ${DC[*]} up -d"
else
    log "Starting full stack"
    "${DC[@]}" up -d --build
    log "Done. Point DNS (API_DOMAIN / APP_DOMAIN) at this server so agents reconnect here."
fi
