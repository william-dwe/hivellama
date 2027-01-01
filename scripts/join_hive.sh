# Getting a worker its hub address, name and key. Sourced by ../hive.
# Written for bash 3.2, the version on macOS.
# shellcheck shell=bash

NAME_RE='^[a-z0-9][a-z0-9-]{0,62}$'
HUB_RE='^https?://[A-Za-z0-9._-]+(:[0-9]+)?$'
KEY_RE='^[A-Za-z0-9_-]+$'

TAILNET_RE='^100\.(6[4-9]|[7-9][0-9]|1[01][0-9]|12[0-7])\.[0-9]+\.[0-9]+$' # 100.64.0.0/10

# The options of every request to the hub: no ~/.curlrc (only works as the first
# option), IPv4, no proxy. No -L, so no redirect is followed, and never -k.
CURL_BASE=(-q -4 --noproxy '*')
# With the address that check_hub found. Until then curl refuses to run.
HUB_CURL=(--hub-not-checked)
HUB_IP= HUB_HEAD=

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
    read -rp "Hub URL (http://<hub>:11600 or https://<hub>): " HIVE_HUB || die "need --hub <URL of the hub>"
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

# check_hub [<worker program>...]: a request without any secret. If a hub answers
# at a Tailscale address, with a valid certificate for https, later requests go to
# that same address, whatever its name says by then. The worker program, if given,
# must be able to use the hub too. Returns 2 if that program is too old, 3 if the hub
# is certainly outside the tailnet, and 1 for anything that may be different later.
check_hub() {
  local out reply code ip host status=0 used=0
  HUB_IP='' HUB_CURL=(--hub-not-checked)
  out=$(curl "${CURL_BASE[@]}" -sS -m 5 -D - -o /dev/null -w '\nhive-reply %{http_code} %{remote_ip}\n' \
    "$HIVE_HUB/hive/download/darwin-arm64" 2>&1) || status=$?
  reply=$(printf '%s\n' "$out" | sed -n 's/^hive-reply //p' | tail -n 1)
  code=${reply%% *} ip=${reply#* }
  host=${HIVE_HUB#*://} host=${host%%:*}
  # Without a connection curl names no address, but the URL may.
  if [ -z "$ip" ] && [[ $host =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then ip=$host; fi
  if [ -n "$ip" ] && ! [[ $ip =~ $TAILNET_RE ]]; then
    say "The hub must have a Tailscale address, and $HIVE_HUB is at $ip."
    return 3
  fi
  if [ "$status" != 0 ]; then
    say "Cannot reach the hub at $HIVE_HUB: $(printf '%s\n' "$out" | sed -n 's/^curl: //p')"
    status=1
  # Every hub names itself like this. Another server, such as a proxy with a login of
  # its own, must not be sent a key, nor be believed when it refuses one.
  elif [ "$code" != 401 ] || ! printf '%s\n' "$out" | grep -qi '^www-authenticate:.*realm="hivellama"'; then
    say "No hub answers at $HIVE_HUB (HTTP $code)."
    status=1
  fi
  HUB_HEAD=$out
  if [ $# -gt 0 ]; then
    out=$("$@" worker check --hub "$HIVE_HUB" 2>&1 </dev/null) || used=$?
    case $used:$out in
      0:*) ;;
      *usage:*) say "$1 is too old for the hub URL $HIVE_HUB."; return 2 ;;
      *"hive: hub "*" is not a Tailscale address"*) say "$out"; return 3 ;;
      *)
        [ "$status" != 0 ] || say "The worker program cannot use the hub at $HIVE_HUB:"$'\n'"$out"
        status=1 ;;
    esac
  fi
  [ "$status" = 0 ] && [ -n "$ip" ] || return 1
  HUB_IP=$ip HUB_CURL=("${CURL_BASE[@]}" --connect-to "::$ip:")
}

# check_mac_hub <program>: check_hub for the program that a Mac has, or will get
# from the hub. One from before https hub URLs is fine for http.
check_mac_hub() {
  local status=0
  case $HIVE_HUB in https:*) ;; *) check_hub; return ;; esac
  if [ -x "$1" ]; then
    check_hub "$1" || status=$?
    [ "$status" != 2 ] || say "Update the hub, then remove the program (rm $1) and start again. ./hive gets the hub's."
    return "$status"
  fi
  check_hub || return
  printf '%s\n' "$HUB_HEAD" | grep -qi '^x-hive-worker-https:' && return
  HUB_IP='' HUB_CURL=(--hub-not-checked)
  say "This hub's worker program is too old for an https hub URL. Update the hub, or use its http:// address."
  return 2
}

# The status of a request that only checks the key: 401 means it is refused.
# The key goes to curl on stdin so it does not show in the process list.
key_status() {
  printf 'user = "%s:%s"\n' "$HIVE_NAME" "$1" |
    curl "${HUB_CURL[@]}" -s -m 5 -I -K - -o /dev/null -w '%{http_code}' "$HIVE_HUB/hive/download/darwin-arm64" || true
}

json_field() { sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p"; }

# post <path> <json>: prints the reply, then its status on a last line.
post() {
  printf '%s' "$2" |
    curl "${HUB_CURL[@]}" -s -m 10 -H 'Content-Type: application/json' -d @- -w '\n%{http_code}' "$HIVE_HUB$1"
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

# ensure_key <file>: leaves in the file a key the hub accepts for HIVE_NAME. A hub
# that did not pass check_hub is never asked for a key, as that replaces the one in
# use: then a saved key stays as it is, and the worker itself keeps trying. The file
# changes only once there is a new key. HIVE_NEW_KEY=1 asks for one in any case.
ensure_key() {
  local file=$1 key
  if [ -s "$file" ] && [ "${HIVE_NEW_KEY:-}" != 1 ]; then
    [ -n "$HUB_IP" ] && [ "$(key_status "$(cat "$file")")" = 401 ] || return 0
    say "The saved key is not accepted for $HIVE_NAME."
  fi
  [ -n "$HUB_IP" ] || die "no key, and the hub cannot be asked for one"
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
  (umask 077; mkdir -p "$(dirname "$file")" && printf '%s\n' "$key" > "$file.new" && mv -f "$file.new" "$file") ||
    die "cannot save the key in $file"
}
