#!/usr/bin/env bash
# scripts/backup.sh
# Back up a NetWatcher docker deployment into one .tar.gz for migration.
#
# The archive holds:
#   config/      .env, Caddyfile(s), clickhouse-config.xml, docker-compose*.yml,
#                and the geoip/ and oui/ folders if present
#   postgres/    pg_dump in custom format (restorable with any newer Postgres)
#   clickhouse/  per table: SHOW CREATE TABLE + all rows in Native format
#   MANIFEST     timestamp, image versions, row counts (checked on restore)
#
# Dumps are logical (not raw volume copies), so they survive a Postgres or
# ClickHouse version bump and do not depend on the compose project name.
#
# Usage (run on the old server):
#   scripts/backup.sh [-o OUTPUT_DIR] [-f COMPOSE_FILE] [--stop-app] [--no-geo]
#
#   -o DIR        where to write the archive (default: ./backups)
#   -f FILE       compose file (default: docker-compose.yml); repeatable
#   --stop-app    stop the controller during the dump so no rows arrive mid-backup,
#                 then start it again. Use this for the final migration backup.
#   --no-geo      leave out geoip/ and oui/ (re-download them with the update scripts)
#   --work-dir DIR  scratch space for the unpacked dumps (default: ./backups).
#                   Not /tmp: on many servers it is a small RAM disk.
#
# The archive contains secrets (.env): it is written with mode 600.

set -Eeuo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

OUT_DIR="./backups"
COMPOSE_FILES=()
WORK_BASE="${WORK_DIR:-./backups}"
STOP_APP=0
INCLUDE_GEO=1

while [[ $# -gt 0 ]]; do
    case "$1" in
        -o) OUT_DIR="$2"; shift 2 ;;
        -f) COMPOSE_FILES+=("$2"); shift 2 ;;
        --stop-app) STOP_APP=1; shift ;;
        --no-geo) INCLUDE_GEO=0; shift ;;
        --work-dir) WORK_BASE="$2"; shift 2 ;;
        -h|--help) sed -n '2,27p' "$0"; exit 0 ;;
        *) echo "Unknown option: $1" >&2; exit 2 ;;
    esac
done
[[ ${#COMPOSE_FILES[@]} -eq 0 ]] && COMPOSE_FILES=(docker-compose.yml)

log()  { echo -e "\033[0;32m[backup]\033[0m $*"; }
warn() { echo -e "\033[1;33m[backup]\033[0m $*" >&2; }
die()  { echo -e "\033[0;31m[backup]\033[0m $*" >&2; exit 1; }

# docker compose v2, falling back to docker-compose v1
if docker compose version >/dev/null 2>&1; then DC=(docker compose); else DC=(docker-compose); fi
for f in "${COMPOSE_FILES[@]}"; do DC+=(-f "$f"); done

# Read one KEY from .env without sourcing it (values may hold $, spaces or
# trailing "# comments").
env_get() {
    local key="$1" def="${2:-}" line
    line="$(grep -E "^[[:space:]]*${key}=" .env 2>/dev/null | tail -n1 || true)"
    [[ -z "$line" ]] && { echo "$def"; return; }
    line="${line#*=}"
    line="$(sed -E 's/[[:space:]]+#.*$//; s/^[[:space:]]+//; s/[[:space:]]+$//' <<<"$line")"
    line="${line%\"}"; line="${line#\"}"; line="${line%\'}"; line="${line#\'}"
    echo "${line:-$def}"
}

# Credentials are read from the containers' own environment, so passwords
# never appear on the host command line.
pg()  { "${DC[@]}" exec -T postgres sh -c "$1"; }
ch()  { "${DC[@]}" exec -T clickhouse sh -c "clickhouse-client --user \"\${CLICKHOUSE_USER:-default}\" --password \"\${CLICKHOUSE_PASSWORD:-}\" $1"; }

"${DC[@]}" ps --status running --services 2>/dev/null | grep -qx postgres   || die "postgres service is not running"
"${DC[@]}" ps --status running --services 2>/dev/null | grep -qx clickhouse || die "clickhouse service is not running"

CH_DB="$(env_get CLICKHOUSE_DB default)"
STAMP="$(date -u +%Y%m%d-%H%M%S)"
NAME="netwatcher-backup-${STAMP}"
# Scratch space on real disk, not /tmp (often a small tmpfs).
mkdir -p "$WORK_BASE"
WORK="$(mktemp -d "$(cd "$WORK_BASE" && pwd)/.work.XXXXXX")"
STAGE="$WORK/$NAME"
mkdir -p "$STAGE"/{config,postgres,clickhouse/schema,clickhouse/data}

APP_STOPPED=0
cleanup() {
    rm -rf "$WORK"
    if [[ $APP_STOPPED -eq 1 ]]; then
        log "Starting controller again"
        "${DC[@]}" start controller >/dev/null || warn "could not restart controller"
    fi
}
trap cleanup EXIT

if [[ $STOP_APP -eq 1 ]]; then
    if "${DC[@]}" ps --status running --services 2>/dev/null | grep -qx controller; then
        log "Stopping controller for a consistent snapshot"
        "${DC[@]}" stop controller >/dev/null
        APP_STOPPED=1
    fi
fi

# ---- Config files ----
log "Copying config"
for f in .env Caddyfile Caddyfile.single-domain clickhouse-config.xml docker-compose.yml docker-compose.dev.yml "${COMPOSE_FILES[@]}"; do
    [[ -f "$f" ]] && cp -p "$f" "$STAGE/config/" 2>/dev/null || true
done
[[ -f .env ]] || warn ".env not found; the archive has no app config"
if [[ $INCLUDE_GEO -eq 1 ]]; then
    for d in geoip oui; do [[ -d "$d" ]] && cp -Rp "$d" "$STAGE/config/"; done
fi

# ---- Postgres ----
log "Dumping Postgres"
pg 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc --no-owner --no-acl' > "$STAGE/postgres/netwatcher.dump"
[[ -s "$STAGE/postgres/netwatcher.dump" ]] || die "pg_dump produced an empty file"
PG_VERSION="$(pg 'postgres --version' | tr -d '\r')"
PG_TABLES="$(pg 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "select count(*) from information_schema.tables where table_schema = '"'"'public'"'"'"' | tr -d '\r')"

# ---- ClickHouse ----
log "Dumping ClickHouse database '$CH_DB'"
CH_VERSION="$(ch "-q 'SELECT version()'" | tr -d '\r')"
# Plain tables only; views/MVs and their inner tables are not used by NetWatcher.
TABLES="$(ch "-q \"SELECT name FROM system.tables WHERE database = '$CH_DB' AND engine LIKE '%MergeTree' AND NOT startsWith(name, '.inner') ORDER BY name\"" | tr -d '\r')"
[[ -n "$TABLES" ]] || warn "no ClickHouse tables found in '$CH_DB'"

: > "$STAGE/clickhouse/tables.txt"
for t in $TABLES; do
    ch "-q 'SHOW CREATE TABLE \`$CH_DB\`.\`$t\`' --format TSVRaw" > "$STAGE/clickhouse/schema/$t.sql"
    # Count first: if the controller is still writing, the dump holds at least
    # this many rows, which is what restore checks against.
    rows="$(ch "-q 'SELECT count() FROM \`$CH_DB\`.\`$t\`'" | tr -d '\r')"
    ch "-q 'SELECT * FROM \`$CH_DB\`.\`$t\` FORMAT Native'" > "$STAGE/clickhouse/data/$t.native"
    echo "$t $rows" >> "$STAGE/clickhouse/tables.txt"
    log "  $t: $rows rows"
done

# ---- Manifest ----
{
    echo "created_utc=$STAMP"
    echo "source_host=$(hostname)"
    echo "postgres_version=$PG_VERSION"
    echo "postgres_public_tables=$PG_TABLES"
    echo "clickhouse_version=$CH_VERSION"
    echo "clickhouse_db=$CH_DB"
    echo "compose_files=${COMPOSE_FILES[*]}"
} > "$STAGE/MANIFEST"

# ---- Pack ----
mkdir -p "$OUT_DIR"
ARCHIVE="$(cd "$OUT_DIR" && pwd)/$NAME.tar.gz"
umask 077
tar -C "$WORK" -czf "$ARCHIVE" "$NAME"
chmod 600 "$ARCHIVE"
( cd "$(dirname "$ARCHIVE")" && { sha256sum "$NAME.tar.gz" 2>/dev/null || shasum -a 256 "$NAME.tar.gz"; } > "$NAME.tar.gz.sha256" )

log "Done: $ARCHIVE ($(du -h "$ARCHIVE" | cut -f1))"
log "Copy it to the new server, e.g.:"
echo "    scp $ARCHIVE $ARCHIVE.sha256 user@new-server:/opt/oss/backups/"
