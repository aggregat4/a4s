#!/usr/bin/env bash
# First installation of one Mini Portal, following deploy/README.md. Later
# releases go through deploy-service.sh, which needs the `current` link this
# script makes.
#
# Usage: sudo bash setup-mini-portal.sh <portal> <version> [curator]
#   e.g. sudo bash ~/a4s-deploy/deploy/scripts/setup-mini-portal.sh ando 0.1.0
#
# Run it from the host copy of this directory (~/a4s-deploy/deploy). It needs:
# - a DNS record for the portal's name (MINIPORTALS_BASE_URL in
#   env/mini-portals-<portal>.env.example) pointing at this host;
# - the release archive and its .sha256 in ~/a4s-deploy/releases;
# - for a portal whose portal.json names a model, search or Openverse
#   settings, their API keys in ~/a4s-deploy/secrets/mini-portals-<portal>/
#   model.key, search.key, openverse-id.key and openverse-secret.key. They
#   are written into the env file and the key files are removed.
# The curator is the email an OpenID Provider user signs in with; without
# one, the provider's only verified user is taken. Every step is skipped when
# it is already done, so a failed run can be run again.
set -euo pipefail

log() { printf '[setup-mini-portal] %s\n' "$*"; }
die() { printf '[setup-mini-portal] ERROR: %s\n' "$*" >&2; exit 1; }

[ "$(id -u)" -eq 0 ] || die "run with sudo"
[ $# -ge 2 ] && [ $# -le 3 ] || die "usage: ${0##*/} <portal> <version> [curator]"
PORTAL=$1
VERSION=${2#mini-portals/}
VERSION=${VERSION#v}
CURATOR=${3:-}
[[ $PORTAL =~ ^[a-z0-9-]+$ ]] || die "the portal name '${PORTAL}' is not lowercase letters, digits and dashes"

DEPLOY=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
BASE=$(dirname "$DEPLOY")
RELEASES=${BASE}/releases
SECRETS=${BASE}/secrets/mini-portals-${PORTAL}
SERVICE=mini-portals-${PORTAL}
ACCOUNT=a4-${SERVICE}
ROOT=/opt/a4services/${SERVICE}
CONFIG_DIR=/etc/a4s/${SERVICE}
ENV_FILE=/etc/a4s/${SERVICE}.env
EXAMPLE=${DEPLOY}/env/${SERVICE}.env.example
IDP_CONFIG=/etc/a4s/openidprovider/openidprovider.json
IDP_DATA=/opt/a4services/openidprovider/data

for f in "$EXAMPLE" "${DEPLOY}/config/${SERVICE}/portal.json" "${DEPLOY}/systemd/${SERVICE}.service" \
  "${DEPLOY}/nginx/sites/${SERVICE}.conf"; do
  [ -f "$f" ] || die "missing ${f}"
done
BASE_URL=$(sed -n 's/^MINIPORTALS_BASE_URL=//p' "$EXAMPLE")
PORT=$(sed -n 's/^PORT=//p' "$EXAMPLE")
HOST=${BASE_URL#https://}
[ -n "$HOST" ] && [ -n "$PORT" ] || die "${EXAMPLE} names no MINIPORTALS_BASE_URL or PORT"

ARCHIVE=${RELEASES}/mini-portals-v${VERSION}-linux-amd64.tar.gz
[ -f "$ARCHIVE" ] && [ -f "${ARCHIVE}.sha256" ] || die "missing ${ARCHIVE} or its .sha256"
(cd "$RELEASES" && sha256sum -c "$(basename "${ARCHIVE}.sha256")" >/dev/null) || die "checksum failed for ${ARCHIVE}"
getent ahosts "$HOST" >/dev/null || die "${HOST} has no DNS record yet"

wait_for() { # url expected-code
  local code=000
  for _ in $(seq 1 30); do
    code=$(curl -s -o /dev/null -m 5 -w '%{http_code}' "$1" || true)
    [ "$code" = "$2" ] && return 0
    sleep 1
  done
  die "$1 answered ${code}, expected $2"
}

# 1. Service account and directories.
if ! id "$ACCOUNT" >/dev/null 2>&1; then
  useradd --system --user-group --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin "$ACCOUNT"
  log "made the ${ACCOUNT} account"
fi
install -d -o root -g root -m 0755 "$ROOT"
install -d -o "$ACCOUNT" -g "$ACCOUNT" -m 0750 "${ROOT}/data"

# 2. The portal's file and theme, which hold no secrets.
install -d -o root -g "$ACCOUNT" -m 0750 "$CONFIG_DIR"
install -o root -g "$ACCOUNT" -m 0644 "${DEPLOY}/config/${SERVICE}/portal.json" "${CONFIG_DIR}/portal.json"
if [ -d "${DEPLOY}/config/${SERVICE}/theme" ]; then
  install -d -o root -g "$ACCOUNT" -m 0755 "${CONFIG_DIR}/theme"
  install -o root -g "$ACCOUNT" -m 0644 "${DEPLOY}/config/${SERVICE}/theme/"* "${CONFIG_DIR}/theme/"
fi

# 3. The env file, with fresh secrets, the API keys and the curator.
if [ ! -f "$ENV_FILE" ]; then
  if [ -z "$CURATOR" ]; then
    dbs=("${IDP_DATA}"/*.sqlite)
    [ ${#dbs[@]} -eq 1 ] && [ -f "${dbs[0]}" ] || die "name the curator: the provider's database was not found"
    users=$(sqlite3 "file:${dbs[0]}?mode=ro" 'SELECT email FROM users WHERE is_verified = 1')
    [ "$(wc -l <<<"$users")" -eq 1 ] && [ -n "$users" ] || die "name the curator: the provider has several users"
    CURATOR=$users
  fi
  model_key=replace-with-mistral-api-key
  search_key=replace-with-brave-search-api-key
  [ ! -f "${SECRETS}/model.key" ] || model_key=$(tr -d '[:space:]' <"${SECRETS}/model.key")
  [ ! -f "${SECRETS}/search.key" ] || search_key=$(tr -d '[:space:]' <"${SECRETS}/search.key")
  openverse_id=replace-with-openverse-client-id
  openverse_secret=replace-with-openverse-client-secret
  [ ! -f "${SECRETS}/openverse-id.key" ] || openverse_id=$(tr -d '[:space:]' <"${SECRETS}/openverse-id.key")
  [ ! -f "${SECRETS}/openverse-secret.key" ] || openverse_secret=$(tr -d '[:space:]' <"${SECRETS}/openverse-secret.key")
  tmp=$(mktemp)
  chmod 0600 "$tmp"
  # The values go through the environment, not sed, so that no character
  # in them is taken as part of an expression.
  CLIENT_SECRET=$(openssl rand -base64 32) SESSION_KEY=$(openssl rand -base64 32) \
    MODEL_KEY=$model_key SEARCH_KEY=$search_key CURATOR=$CURATOR \
    OPENVERSE_ID=$openverse_id OPENVERSE_SECRET=$openverse_secret \
    python3 - "$EXAMPLE" >"$tmp" <<'EOF'
import os, sys
values = {
    "OIDC_CLIENT_SECRET": os.environ["CLIENT_SECRET"],
    "MINIPORTALS_SESSION_KEY": os.environ["SESSION_KEY"],
    "MINIPORTALS_MODEL_API_KEY": os.environ["MODEL_KEY"],
    "MINIPORTALS_SEARCH_API_KEY": os.environ["SEARCH_KEY"],
    "MINIPORTALS_OPENVERSE_CLIENT_ID": os.environ["OPENVERSE_ID"],
    "MINIPORTALS_OPENVERSE_CLIENT_SECRET": os.environ["OPENVERSE_SECRET"],
    "MINIPORTALS_CURATORS": os.environ["CURATOR"],
}
for line in open(sys.argv[1]):
    name = line.split("=", 1)[0]
    if not line.startswith("#") and name in values:
        line = f"{name}={values[name]}\n"
    sys.stdout.write(line)
EOF
  install -o root -g "$ACCOUNT" -m 0640 "$tmp" "$ENV_FILE"
  rm -f "$tmp"
  log "wrote ${ENV_FILE}, with ${CURATOR} as curator"
fi
grep -q 'replace-with' "$ENV_FILE" && die "${ENV_FILE} still has a replace-with value"
rm -rf "$SECRETS"
client_secret=$(sed -n 's/^OIDC_CLIENT_SECRET=//p' "$ENV_FILE")
client_id=$(sed -n 's/^OIDC_CLIENT_ID=//p' "$ENV_FILE")
redirect=$(sed -n 's/^OIDC_REDIRECT_URL=//p' "$ENV_FILE")

# 4. The portal as a client of the OpenID Provider.
changed=$(CLIENT_ID="$client_id" CLIENT_SECRET="$client_secret" REDIRECT="$redirect" python3 - "$IDP_CONFIG" <<'EOF'
# The configuration may have comments and trailing commas, so
# the client is inserted as text after the opening bracket of
# registeredclients, and everything else stays as it is.
import os, re, shutil, sys, time
path = sys.argv[1]
client_id, secret, redirect = os.environ["CLIENT_ID"], os.environ["CLIENT_SECRET"], os.environ["REDIRECT"]
with open(path) as f:
    text = f.read()
if re.search(r"[\"']?id[\"']?\s*:\s*[\"']?" + re.escape(client_id) + r"\b", text):
    if secret not in text:
        sys.exit(f"the provider already has a {client_id} client with another secret")
    print("no")
    sys.exit(0)
opening = list(re.finditer(r"[\"']?registeredclients[\"']?\s*:\s*\[", text))
if len(opening) != 1:
    sys.exit(f"expected one registeredclients array, found {len(opening)}")
client = (
    "\n    {\n"
    f'      "id": "{client_id}",\n'
    f'      "basicauthsecret": "{secret}",\n'
    f'      "redirecturis": ["{redirect}"]\n'
    "    },"
)
at = opening[0].end()
text = text[:at] + client + text[at:]
backup = f"{path}.bak-{time.strftime('%Y%m%dT%H%M%S')}"
shutil.copy2(path, backup)
st = os.stat(path)
tmp = path + ".next"
with open(tmp, "w") as f:
    f.write(text)
os.chown(tmp, st.st_uid, st.st_gid)
os.chmod(tmp, st.st_mode & 0o777)
os.replace(tmp, path)
print(backup)
EOF
)
if [ "$changed" != no ]; then
  log "added the ${client_id} client to ${IDP_CONFIG} (backup ${changed}); restarting the provider"
  systemctl restart openidprovider.service
  if ! (wait_for http://127.0.0.1:1301/status 200); then
    log "the provider did not come back; restoring ${changed}"
    cp -p "$changed" "$IDP_CONFIG"
    systemctl restart openidprovider.service
    die "the provider did not load the edited configuration; see journalctl -u openidprovider.service"
  fi
fi

# 5. The first release, unpacked and linked as `current`.
installed=
if [ ! -L "${ROOT}/current" ]; then
  target=${ROOT}/${VERSION}
  [ ! -e "$target" ] || die "${target} exists but nothing points at it; remove it and run again"
  install -d -o root -g root -m 0755 "$target"
  tar -xzf "$ARCHIVE" -C "$target"
  chown -R root:root "$target"
  chmod 0755 "${target}/mini-portals"
  ln -sfn "$VERSION" "${ROOT}/current.next"
  mv -Tf "${ROOT}/current.next" "${ROOT}/current"
  installed=$target
  log "installed ${target}"
fi

# 6. systemd unit; verify checks that `current` holds the binary.
install -m 0644 "${DEPLOY}/systemd/${SERVICE}.service" "/etc/systemd/system/${SERVICE}.service"
systemd-analyze verify "/etc/systemd/system/${SERVICE}.service"
systemctl daemon-reload

# 7. Start the portal. If it does not answer, a release this run installed
# is taken away again, so a rerun starts from scratch.
if ! systemctl is-active --quiet "${SERVICE}.service"; then
  if ! { systemctl enable --now "${SERVICE}.service" && (wait_for "http://127.0.0.1:${PORT}/healthz" 200); }; then
    systemctl disable --now "${SERVICE}.service" || true
    if [ -n "$installed" ]; then
      rm -f "${ROOT}/current"
      rm -rf "$installed"
    fi
    die "${SERVICE} did not start; see journalctl -u ${SERVICE}.service"
  fi
fi
log "${SERVICE} $(readlink "${ROOT}/current") is running"

# 8. Nginx site, then the certificate. The site already uses the a4services
# certificate files, so Nginx loads it before the certificate covers the name,
# and certbot finds a server block for it.
install -m 0644 "${DEPLOY}/nginx/sites/${SERVICE}.conf" "/etc/nginx/sites-available/${SERVICE}.conf"
ln -sfn "/etc/nginx/sites-available/${SERVICE}.conf" "/etc/nginx/sites-enabled/${SERVICE}.conf"
nginx -t
systemctl reload nginx
domains=$(certbot certificates --cert-name a4services 2>/dev/null | sed -n 's/^ *Domains: //p')
[ -n "$domains" ] || die "no a4services certificate found"
if ! grep -qw "$HOST" <<<"$domains"; then
  args=()
  for d in $domains; do args+=(-d "$d"); done
  certbot certonly --nginx --cert-name a4services --expand "${args[@]}" -d "$HOST"
  systemctl reload nginx
fi
wait_for "https://${HOST}/healthz" 200

# 9. Backups: the streamer lists the portal, whose database exists now.
install -o root -g root -m 0755 "${DEPLOY}/scripts/backup-stream.sh" /usr/local/sbin/a4-backup-stream
/usr/local/sbin/a4-backup-stream >/dev/null || die "the backup streamer failed; see its messages above"
log "backups include ${SERVICE}"

log "done: ${BASE_URL} serves Mini Portals ${VERSION}; sign in at ${BASE_URL}/curate"
