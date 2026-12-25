#!/usr/bin/env bash
#
# rssgrid-env.sh - move RSSGrid's settings from rssgrid.json to rssgrid.env,
# under the names that every application uses.
#
# Usage: sudo rssgrid-env.sh prepare   before deploying a version after v1.8.0
#        sudo rssgrid-env.sh finish    once that version runs well
#
# "prepare" only adds settings, so v1.8.0 keeps working and can be restored.
# "finish" removes the old ones; v1.8.0 does not start any more after it.

set -euo pipefail

ENV_FILE=${ENV_FILE:-/etc/a4s/rssgrid.env}
OLD_DIR=${OLD_DIR:-/etc/a4s/rssgrid}
UNIT=${UNIT:-/etc/systemd/system/rssgrid.service}
BACKUP_DIR=${BACKUP_DIR:-/opt/a4services/backups}

log() { printf '[rssgrid-env] %s\n' "$*"; }
die() { printf '[rssgrid-env] ERROR: %s\n' "$*" >&2; exit 1; }

# replace_env writes stdin over the env file and keeps its owner and mode.
replace_env() {
  local next
  next=$(mktemp "${ENV_FILE}.XXXXXX")
  cat > "$next"
  chown --reference="$ENV_FILE" "$next"
  chmod --reference="$ENV_FILE" "$next"
  mv "$next" "$ENV_FILE"
}

backup() {
  cp -a "$1" "${BACKUP_DIR}/$(basename "$1").$(date +%Y%m%dT%H%M%S)"
}

prepare() {
  [[ -f ${OLD_DIR}/rssgrid.json ]] || die "missing ${OLD_DIR}/rssgrid.json"
  local added
  added=$(python3 - "$ENV_FILE" "${OLD_DIR}/rssgrid.json" <<'PY'
import json, sys

with open(sys.argv[1]) as f:
    env = dict(line.strip().split("=", 1) for line in f if "=" in line and not line.startswith("#"))
with open(sys.argv[2]) as f:
    old = json.load(f)
oidc = old.get("oidc", {})

def setting(name, *path):
    """The environment wins over the file, as it did in v1.8.0."""
    if name in env:
        return env[name]
    value = (oidc if path[0] == "oidc" else old).get(path[-1])
    return None if value is None else str(value)

new = {
    "PORT": setting("RSSGRID_ADDR", "addr").rsplit(":", 1)[-1],
    "RSSGRID_DB_PATH": setting("RSSGRID_DB_PATH", "db_path"),
    "RSSGRID_UPDATE_INTERVAL": setting("RSSGRID_UPDATE_INTERVAL", "update_interval"),
    "RSSGRID_MAX_POSTS_PER_FEED": setting("RSSGRID_MAX_POSTS_PER_FEED", "max_posts_per_feed"),
    "OIDC_ISSUER_URL": setting("RSSGRID_OIDC_ISSUER_URL", "oidc", "issuer_url"),
    "OIDC_CLIENT_ID": setting("RSSGRID_OIDC_CLIENT_ID", "oidc", "client_id"),
    "OIDC_CLIENT_SECRET": setting("RSSGRID_OIDC_CLIENT_SECRET", "oidc", "client_secret"),
    "OIDC_REDIRECT_URL": setting("RSSGRID_OIDC_REDIRECT_URL", "oidc", "redirect_url"),
    "RSSGRID_SESSION_KEY": setting("RSSGRID_SESSION_KEY", "session_key"),
}
required = ["PORT", "RSSGRID_DB_PATH", "RSSGRID_SESSION_KEY"] + [n for n in new if n.startswith("OIDC_")]
missing = [name for name in required if not new[name]]
if missing:
    sys.exit("no value for " + ", ".join(missing))
for name, value in new.items():
    if value and name not in env:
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
  grep -q '^OIDC_ISSUER_URL=' "$ENV_FILE" || die "run prepare first"
  backup "$UNIT"
  sed -i -E 's|^(ExecStart=[^ ]+) -config .*$|\1|' "$UNIT"
  systemctl daemon-reload
  systemctl restart rssgrid.service
  sleep 3
  systemctl is-active --quiet rssgrid.service || die "rssgrid.service does not run; see journalctl -u rssgrid.service"
  backup "$ENV_FILE"
  { grep -v '^RSSGRID_OIDC_' "$ENV_FILE" || true; } | replace_env
  if [[ -f ${OLD_DIR}/rssgrid.json ]]; then
    backup "${OLD_DIR}/rssgrid.json"
    rm "${OLD_DIR}/rssgrid.json"
    rmdir "$OLD_DIR" || log "${OLD_DIR} has other files; left in place"
  fi
  log "done; the old files are in ${BACKUP_DIR}"
}

case ${1:-} in
  prepare) prepare ;;
  finish) finish ;;
  *) sed -n '3,12p' "$0" | sed 's/^# \{0,1\}//'; exit 1 ;;
esac
