#!/usr/bin/env bash
# Sends a Discord message when the disk is getting full (README.md, "Disk
# space").
#
# Installed as /usr/local/sbin/a4-check-disk-space and run every hour by
# a4-disk-space.timer. There is one message below each limit, and one when there
# is enough space again. A message that cannot be sent is tried again by the
# next run, because the state is only saved after it.
#
# Usage: check-disk-space.sh [--test]    --test sends a message in any case
#
# Environment:
#   SECNEWS_DISCORD_WEBHOOK   the webhook URL, which is a secret
#   STATE_DIRECTORY           set by systemd; remembers the last message
set -euo pipefail
export LC_ALL=C

readonly LOW_MB=$((3 * 1024))
readonly CRITICAL_MB=$((1 * 1024))
# Above this it is enough again. The distance to LOW_MB keeps a disk that is
# around the limit from sending a message every hour.
readonly ENOUGH_MB=$((LOW_MB + 512))

die() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }

# The text must not need escaping in JSON.
send() { # text
  # The URL goes through standard input, so that it is not in the process list.
  printf 'url = "%s"\n' "$SECNEWS_DISCORD_WEBHOOK" |
    curl --config - --silent --show-error --fail --max-time 20 --retry 2 --output /dev/null \
      --header 'Content-Type: application/json' \
      --data "{\"content\": \"$1\", \"allowed_mentions\": {\"parse\": []}}" ||
    die "the Discord message could not be sent"
}

[[ ${SECNEWS_DISCORD_WEBHOOK:-} == https://* ]] || die "SECNEWS_DISCORD_WEBHOOK is not set"

free_mb=$(df --block-size=1M --output=avail / | tail -n 1 | tr -d ' ')
[[ $free_mb =~ ^[0-9]+$ ]] || die "df gave no number"
free="$(awk -v mb="$free_mb" 'BEGIN { printf "%.1f", mb / 1024 }') GB free on ${HOSTNAME}"

if [[ ${1:-} == --test ]]; then
  send "Test of the disk space alert: ${free}."
  exit
fi

state_file=${STATE_DIRECTORY:?}/state
state=enough
[[ ! -e $state_file ]] || state=$(<"$state_file")

next=$state
if ((free_mb < CRITICAL_MB)); then
  next=critical
elif ((free_mb < LOW_MB)); then
  # Still critical until there is enough again
  [[ $state == critical ]] || next=low
elif ((free_mb >= ENOUGH_MB)); then
  next=enough
fi

printf '%s, state: %s\n' "$free" "$next"
[[ $next != "$state" ]] || exit 0
case $next in
  critical) send "🔴 The disk is almost full: ${free}." ;;
  low) send "🟠 The disk is getting full: ${free}." ;;
  enough) send "🟢 There is enough disk space again: ${free}." ;;
esac
printf '%s\n' "$next" >"$state_file"
