#!/usr/bin/env bash
#
# standard-env.sh - give an installed service the settings' names that every
# application uses, in /etc/a4s/<app>.env.
#
# Usage: sudo standard-env.sh <app> prepare   before deploying the new version
#        sudo standard-env.sh <app> finish    once that version runs well
#
#   app   bookmarks (versions after v1.5.0) | rssgrid (versions after v1.8.0) |
#         tasklists (versions after v1.12.0)
#
# "prepare" only adds settings, so the old version keeps working and can be
# restored. "finish" removes the old ones, after which the old version does not
# start any more. Both copy what they change to /opt/a4services/backups.

set -euo pipefail

# Tests set ROOT to a folder with copies of the files.
ROOT=${ROOT:-}
BACKUP_DIR=${ROOT}/opt/a4services/backups

app=${1:-}
case $app in
  bookmarks)
    # Bookmarks also read this file, for settings missing from the other one.
    OLD_FILE=${ROOT}/opt/a4services/bookmarks/.env
    NAMES="
      DELBM_SERVER_PORT=PORT
      DELBM_DB_FILENAME=BOOKMARKS_DB_PATH
      DELBM_BASE_URL=BOOKMARKS_BASE_URL
      DELBM_OIDC_IDP_SERVER=OIDC_ISSUER_URL
      DELBM_OIDC_CLIENT_ID=OIDC_CLIENT_ID
      DELBM_OIDC_CLIENT_SECRET=OIDC_CLIENT_SECRET
      DELBM_OIDC_REDIRECT_URI=OIDC_REDIRECT_URL
      DELBM_SESSION_COOKIE_SECRET_KEY=BOOKMARKS_SESSION_KEY
      DELBM_PAGE_SIZE=BOOKMARKS_PAGE_SIZE
      DELBM_MONTHS_TO_ADD_TO_FEED=BOOKMARKS_FEED_MONTHS
      DELBM_FEED_CRAWLING_INTERVAL_SECONDS=BOOKMARKS_CRAWL_INTERVAL_SECONDS
      DELBM_MAX_BOOKMARKS_TO_DOWNLOAD=BOOKMARKS_CRAWL_BATCH
      DELBM_MAX_CONTENT_DOWNLOAD_ATTEMPTS=BOOKMARKS_DOWNLOAD_ATTEMPTS
      DELBM_MAX_CONTENT_DOWNLOAD_TIMEOUT_SECONDS=BOOKMARKS_DOWNLOAD_TIMEOUT_SECONDS
      DELBM_MAX_CONTENT_DOWNLOAD_SIZE_BYTES=BOOKMARKS_DOWNLOAD_MAX_BYTES
      DELBM_SERVER_READ_TIMEOUT_SECONDS=
      DELBM_SERVER_WRITE_TIMEOUT_SECONDS="
    ;;
  rssgrid)
    OLD_FILE=${ROOT}/etc/a4s/rssgrid/rssgrid.json
    NAMES="
      RSSGRID_ADDR=PORT
      RSSGRID_OIDC_ISSUER_URL=OIDC_ISSUER_URL
      RSSGRID_OIDC_CLIENT_ID=OIDC_CLIENT_ID
      RSSGRID_OIDC_CLIENT_SECRET=OIDC_CLIENT_SECRET
      RSSGRID_OIDC_REDIRECT_URL=OIDC_REDIRECT_URL
      RSSGRID_SECURE_COOKIES="
    ;;
  tasklists)
    OLD_FILE=
    NAMES="
      SERVER_DB_PATH=TASKLISTS_DB_PATH
      SERVER_SESSION_KEY=TASKLISTS_SESSION_KEY
      SERVER_COOKIE_SECURE=TASKLISTS_COOKIE_SECURE
      SERVER_COOKIE_DOMAIN=TASKLISTS_COOKIE_DOMAIN
      SERVER_AUTH_MODE=TASKLISTS_AUTH_MODE
      SERVER_DEV_USER_ID=TASKLISTS_DEV_USER
      SERVER_STATIC_DIR=TASKLISTS_STATIC_DIR"
    ;;
  *) sed -n '3,15p' "$0" | sed 's/^# \{0,1\}//'; exit 1 ;;
esac

ENV_FILE=${ROOT}/etc/a4s/${app}.env
UNIT=${ROOT}/etc/systemd/system/${app}.service

log() { printf '[standard-env] %s\n' "$*"; }
die() { printf '[standard-env] ERROR: %s\n' "$*" >&2; exit 1; }

# replace_env writes stdin over the env file and keeps its owner and mode.
replace_env() {
  local next
  next=$(mktemp "${ENV_FILE}.XXXXXX")
  cat > "$next"
  chown --reference="$ENV_FILE" "$next"
  chmod --reference="$ENV_FILE" "$next"
  mv "$next" "$ENV_FILE"
}

# backup copies a file and names the copy after the service.
backup() {
  cp -a "$1" "${BACKUP_DIR}/${app}-settings-$(basename "$1").$(date +%Y%m%dT%H%M%S)"
}

prepare() {
  local added
  added=$(python3 - "$ENV_FILE" "$OLD_FILE" "$NAMES" <<'PY'
import base64, json, os, secrets, sys

env_file, old_file, names = sys.argv[1:]

def read_env(path):
    with open(path) as f:
        lines = [line.strip() for line in f]
    return dict(line.split("=", 1) for line in lines if "=" in line and not line.startswith("#"))

def read_json(path):
    """RSSGrid's file, under the names that its environment variables had."""
    with open(path) as f:
        old = json.load(f)
    flat = {f"RSSGRID_OIDC_{k.upper()}": v for k, v in old.pop("oidc", {}).items()}
    flat |= {f"RSSGRID_{k.upper()}": v for k, v in old.items()}
    return {k: str(v) for k, v in flat.items()}

env = read_env(env_file)
settings = {}
if os.path.exists(old_file):
    settings = read_json(old_file) if old_file.endswith(".json") else read_env(old_file)
settings |= env

renamed = dict(pair.split("=") for pair in names.split())
new = {renamed.get(name, name): value for name, value in settings.items()}
new.pop("", None)
if ":" in new.get("PORT", ""):
    new["PORT"] = new["PORT"].rsplit(":", 1)[1]
prefix = os.path.basename(env_file).removesuffix(".env").upper()
session_key = f"{prefix}_SESSION_KEY"
required = ["PORT", f"{prefix}_DB_PATH",
            "OIDC_ISSUER_URL", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_REDIRECT_URL"]
missing = [name for name in required if not new.get(name)]
if missing:
    sys.exit("no value for " + ", ".join(missing))
if not new.get(session_key):
    # Without one, a server makes up a key at every start, which ends all sessions.
    new[session_key] = base64.b64encode(secrets.token_bytes(32)).decode()
    env.pop(session_key, None)
    print(f"there was no session key; made a new {session_key}", file=sys.stderr)
for name, value in new.items():
    if name not in env:
        print(f"{name}={value}")
PY
) || die "nothing was changed"
  if [[ -z $added ]]; then
    log "${ENV_FILE} already has every setting"
    return
  fi
  backup "$ENV_FILE"
  { sed -e '$a\' "$ENV_FILE"; printf '%s\n' "$added"; } | replace_env
  log "added to ${ENV_FILE}: $(cut -d= -f1 <<< "$added" | paste -sd ' ')"
}

finish() {
  grep -q "^${app^^}_DB_PATH=" "$ENV_FILE" && grep -q '^OIDC_ISSUER_URL=' "$ENV_FILE" || die "run prepare first"
  local old_names
  old_names=$(grep -oE '[A-Z_]+=' <<< "$(sed -E 's/=.*/=/' <<< "$NAMES")" | paste -sd '|')
  backup "$ENV_FILE"
  { grep -vE "^(${old_names})" "$ENV_FILE" || true; } | replace_env
  if [[ -f $OLD_FILE ]]; then
    backup "$OLD_FILE"
    rm "$OLD_FILE"
  fi
  if grep -qE '^ExecStart=[^ ]+ -config ' "$UNIT"; then
    backup "$UNIT"
    sed -i -E 's|^(ExecStart=[^ ]+) -config .*$|\1|' "$UNIT"
    systemctl daemon-reload
  fi
  systemctl restart "${app}.service"
  sleep 3
  systemctl is-active --quiet "${app}.service" ||
    die "${app}.service does not run; see journalctl -u ${app}.service. The old files are in ${BACKUP_DIR}"
  log "done; the old files are in ${BACKUP_DIR}"
}

[[ -n $ROOT || $EUID -eq 0 ]] || die "run as root (sudo)"
[[ -f $ENV_FILE ]] || die "missing ${ENV_FILE}"
mkdir -p -m 0700 "$BACKUP_DIR"
case ${2:-} in
  prepare) prepare ;;
  finish) finish ;;
  *) die "say prepare or finish" ;;
esac
