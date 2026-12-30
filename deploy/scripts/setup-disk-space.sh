#!/usr/bin/env bash
# Limits the size of the journal and installs the disk space alert (README.md,
# "Disk space"). It can be run again, for example after a change.
#
# Usage: sudo bash ~/a4s-deploy/deploy/scripts/setup-disk-space.sh
set -euo pipefail

log() { printf '[setup-disk-space] %s\n' "$*"; }
die() { printf '[setup-disk-space] ERROR: %s\n' "$*" >&2; exit 1; }

[ "$(id -u)" -eq 0 ] || die "run with sudo"
DEPLOY=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
ENV_FILE=/etc/a4s/secnews.env
[ -f "$ENV_FILE" ] || die "missing ${ENV_FILE}, which has the Discord webhook"
command -v curl >/dev/null || die "curl is not installed"

log "limiting the journal"
install -d -m 0755 /etc/systemd/journald.conf.d
install -o root -g root -m 0644 "${DEPLOY}/journald/a4s.conf" /etc/systemd/journald.conf.d/a4s.conf
systemctl restart systemd-journald.service

log "installing the alert"
install -o root -g root -m 0755 "${DEPLOY}/scripts/check-disk-space.sh" /usr/local/sbin/a4-check-disk-space
install -o root -g root -m 0644 "${DEPLOY}"/systemd/a4-disk-space.{service,timer} /etc/systemd/system/
systemctl daemon-reload

log "sending a test message to Discord"
systemd-run --quiet --wait --pipe --collect -p DynamicUser=yes -p EnvironmentFile="$ENV_FILE" \
  /usr/local/sbin/a4-check-disk-space --test || die "the test message failed; the alert is not switched on"

systemctl start a4-disk-space.service || die "the check failed: journalctl -u a4-disk-space.service"
systemctl enable --quiet --now a4-disk-space.timer
log "done: $(journalctl --disk-usage 2>&1)"
systemctl list-timers a4-disk-space.timer --no-pager
