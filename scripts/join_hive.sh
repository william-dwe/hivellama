# Getting a worker its hub address, name and key. Sourced by ../hive.
# Written for bash 3.2, the version on macOS.
# shellcheck shell=bash

NAME_RE='^[a-z0-9][a-z0-9-]{0,62}$'
HUB_RE='^https?://[A-Za-z0-9._-]+(:[0-9]+)?$'
KEY_RE='^[A-Za-z0-9_-]+$'

say() { printf '%s\n' "$*" >&2; }

default_name() {
  hostname | cut -d. -f1 | tr '[:upper:]' '[:lower:]' | tr -c 'a-z0-9\n' '-' | sed 's/^-*//; s/-*$//' | cut -c1-63
}

# take_flags <args...>: --hub and --name set HIVE_HUB and HIVE_NAME; the rest go to REST.
take_flags() {
  REST=()
  while [ $# -gt 0 ]; do
    case "$1" in
      --hub | -hub) HIVE_HUB=${2:-}; shift ;;
      --hub=* | -hub=*) HIVE_HUB=${1#*=} ;;
      --name | -name) HIVE_NAME=${2:-}; shift ;;
      --name=* | -name=*) HIVE_NAME=${1#*=} ;;
      *) REST+=("$1") ;;
    esac
    [ $# -gt 0 ] && shift
  done
}

# Asks for whatever of HIVE_HUB and HIVE_NAME is missing or not usable.
resolve_worker() {
  local def
  HIVE_HUB=${HIVE_HUB%/}
  while ! [[ $HIVE_HUB =~ $HUB_RE ]]; do
    [ -z "$HIVE_HUB" ] || say "Not a hub address: $HIVE_HUB"
    read -rp "Hub URL (http://<hub>:11600): " HIVE_HUB || die "need --hub http://<hub>:11600"
    HIVE_HUB=${HIVE_HUB%/}
  done
  while ! [[ $HIVE_NAME =~ $NAME_RE ]]; do
    [ -z "$HIVE_NAME" ] || say "A worker name has only lowercase letters, digits and dashes: $HIVE_NAME"
    def=$(default_name)
    read -rp "Worker name${def:+ [$def]}: " HIVE_NAME || die "need --name"
    HIVE_NAME=${HIVE_NAME:-$def}
  done
}

save_worker() { printf 'HIVE_HUB=%q\nHIVE_NAME=%q\n' "$HIVE_HUB" "$HIVE_NAME" > worker.env; }

# The status of a request that only checks the key: 401 means it is refused.
# The key goes to curl on stdin so it does not show in the process list.
key_status() {
  printf 'user = "%s:%s"\n' "$HIVE_NAME" "$1" |
    curl -s -m 5 -I -K - -o /dev/null -w '%{http_code}' "$HIVE_HUB/hive/download/darwin-arm64" || true
}

json_field() { sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p"; }

# post <path> <json>: prints the reply, then its status on a last line.
post() {
  printf '%s' "$2" |
    curl -s -m 10 -H 'Content-Type: application/json' -d @- -w '\n%{http_code}' "$HIVE_HUB$1"
}

# Opens the page where there is a desktop to open it on. Nothing may stay
# attached to our output, which the caller is reading.
open_browser() {
  local opener=
  [ -t 2 ] || return 1
  if [ "$(uname)" = Darwin ]; then opener=open
  elif [ -n "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ]; then opener=xdg-open
  fi
  [ -n "$opener" ] && command -v "$opener" >/dev/null 2>&1 || return 1
  "$opener" "$1" </dev/null >/dev/null 2>&1 &
}

# Asks the hub to add this device, waits for the admin, and prints the key.
join_hub() {
  local reply code token url key deadline
  reply=$(post /hive/join "{\"name\":\"$HIVE_NAME\"}") || { say "Cannot reach the hub at $HIVE_HUB."; return 1; }
  case ${reply##*$'\n'} in
    201) ;;
    429) say "Too many requests to join. Wait a minute and try again."; return 1 ;;
    *) say "The hub did not take the request (HTTP ${reply##*$'\n'}). It may need an update."; return 1 ;;
  esac
  code=$(printf '%s' "$reply" | json_field code)
  token=$(printf '%s' "$reply" | json_field token)
  [[ $code =~ ^[A-Z0-9]{4}-[A-Z0-9]{4}$ && $token =~ $KEY_RE ]] || { say "The hub's reply was not understood."; return 1; }
  url="$HIVE_HUB/dashboard#/approve/$code"
  say ""
  say "Approve this worker ($HIVE_NAME) on the hub within 10 minutes."
  say ""
  say "  Open this link:"
  say "    $url"
  say ""
  say "  Or go to $HIVE_HUB/dashboard#/approve"
  say "  and enter the code: $code"
  say ""
  if open_browser "$url"; then say "Trying to open the link in your browser."; fi
  say "Waiting for approval... (Ctrl+C cancels)"
  deadline=$((SECONDS + 600))
  while [ "$SECONDS" -lt "$deadline" ]; do
    sleep "${HIVE_JOIN_INTERVAL:-3}"
    reply=$(post /hive/join/poll "{\"token\":\"$token\"}") || continue
    case ${reply##*$'\n'} in
      200) key=$(printf '%s' "$reply" | json_field key)
        [[ $key =~ $KEY_RE ]] || { say "The hub's reply was not understood."; return 1; }
        say "Approved."
        printf '%s' "$key"
        return 0 ;;
      404) say "The request was rejected or has expired."; return 1 ;;
    esac
  done
  say "Nobody approved it in time."
  return 1
}

# ensure_key <file>: leaves in the file a key the hub accepts for HIVE_NAME.
ensure_key() {
  local file=$1 key
  if [ -s "$file" ]; then
    [ "$(key_status "$(cat "$file")")" = 401 ] || return 0
    say "The saved key is not accepted for $HIVE_NAME."
    rm -f "$file"
  fi
  while :; do
    key=
    read -rsp "Key for $HIVE_NAME (or press Enter to approve this device on the dashboard): " key || true
    say ""
    if [ -z "$key" ]; then
      key=$(join_hub) || die "no key"
      break
    fi
    [[ $key =~ $KEY_RE ]] && [ "$(key_status "$key")" != 401 ] && break
    say "The hub does not accept that key for $HIVE_NAME."
    [ -t 0 ] || die "no key"
  done
  (umask 077; mkdir -p "$(dirname "$file")" && printf '%s\n' "$key" > "$file")
}
