#!/usr/bin/env bash
# Backs up every a4s service on this host and writes the backups to standard
# output as one tar archive, for a machine that pulls backups over SSH
# (README.md, "Backups"):
#
#   ssh <user>@<host> sudo -n /usr/local/sbin/a4-backup-stream > backup.tar
#
# Installed as /usr/local/sbin/a4-backup-stream, root:root 0755, and run as
# root through a sudoers rule that allows this one command. It takes no
# arguments, so the rule allows nothing else.
#
# Each database is copied with SQLite's backup API while its service keeps
# serving, and the copy must pass an integrity check. Notes is backed up with
# its own `notes backup`, which adds a Markdown export of every user's notes
# (notes-backups.md). The archive holds one folder per service:
#
#   bookmarks/  openidprovider/  rssgrid/  tasklists/  mini-portals-ando/
#   notes/ (notes.db, export/)
#
# Nothing is written to standard output until every backup has succeeded; a
# failure exits non-zero with the reason on standard error.
set -euo pipefail

SERVICES_ROOT=/opt/a4services

# Where each service keeps its database. Keep in sync with
# deploy/scripts/deploy-service.sh.
SERVICES=(bookmarks openidprovider rssgrid tasklists mini-portals-ando)
declare -A DATA_DIR=([bookmarks]=db [openidprovider]=data [rssgrid]=data [tasklists]=data [mini-portals-ando]=data)
declare -A DB_GLOB=([bookmarks]='*.sqlite' [openidprovider]='*.sqlite' [rssgrid]='*.db' [tasklists]='*.db'
  [mini-portals-ando]='*.db')

log() { printf '[a4-backup-stream] %s\n' "$*" >&2; }
die() { printf '[a4-backup-stream] ERROR: %s\n' "$*" >&2; exit 1; }

[ "$(id -u)" -eq 0 ] || die "run as root"
[ $# -eq 0 ] || die "takes no arguments"
for tool in sqlite3 tar runuser; do
  command -v "$tool" >/dev/null || die "required tool '${tool}' is not installed"
done

work=$(mktemp -d /root/a4-backup-stream.XXXXXX)
trap 'rm -rf "$work"' EXIT

# Leaves a copy in a plain rollback journal, so it is one file with no -wal
# or -shm beside it, and checks it.
check_copy() { # copy what
  local result
  sqlite3 "$1" 'PRAGMA journal_mode=DELETE;' >/dev/null || die "could not finish the copy of $2"
  result=$(sqlite3 "$1" 'PRAGMA integrity_check;')
  [ "$result" = ok ] || die "integrity check of the copy of $2 reported: ${result}"
}

# Copies a live database with the backup API, waiting out a momentary lock,
# and checks the copy.
copy_db() { # source destination
  local attempt=0 err
  while :; do
    attempt=$((attempt + 1))
    if err=$(sqlite3 "$1" ".timeout 5000" ".backup '$2'" 2>&1); then
      break
    fi
    [ "$attempt" -lt 3 ] || die "SQLite backup of $1 failed after ${attempt} attempts: ${err}"
    sleep "$attempt"
  done
  check_copy "$2" "$1"
}

shopt -s nullglob
for service in "${SERVICES[@]}"; do
  dbs=("${SERVICES_ROOT}/${service}/${DATA_DIR[$service]}/"${DB_GLOB[$service]})
  [ ${#dbs[@]} -gt 0 ] || die "no database for ${service} in ${SERVICES_ROOT}/${service}/${DATA_DIR[$service]}"
  mkdir "${work}/${service}"
  for db in "${dbs[@]}"; do
    copy_db "$db" "${work}/${service}/$(basename "$db")"
  done
  log "backed up ${service}"
done
shopt -u nullglob

# Notes writes its backup as its service account, which owns the database.
notes=${SERVICES_ROOT}/notes
install -d -o a4-notes -g a4-notes -m 0700 "${notes}/backup"
runuser -u a4-notes -- env NOTES_DB_PATH="${notes}/data/notes.db" "${notes}/current/notes" backup "${notes}/backup" >&2 \
  || die "notes backup failed"
mkdir "${work}/notes"
cp -a "${notes}/backup/notes.db" "${notes}/backup/export" "${work}/notes/"
check_copy "${work}/notes/notes.db" "the Notes backup"
log "backed up notes"

tar -C "$work" -cf - "${SERVICES[@]}" notes
