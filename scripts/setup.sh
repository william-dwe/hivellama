# The guided setup menu. Sourced by ../hive, whose functions it uses.
# Written for bash 3.2, the version on macOS.
# shellcheck shell=bash
set +e # a failed step returns to the menu instead of closing it

B=$'\033[1m' D=$'\033[2m' G=$'\033[32m' R=$'\033[31m' C=$'\033[36m' N=$'\033[0m'

title() { printf '\n%s== %s ==%s\n' "$B" "$1" "$N"; }
ok()    { printf '  %s✓%s %s\n' "$G" "$N" "$1"; }
bad()   { printf '  %s✗%s %s\n' "$R" "$N" "$1"; }
note()  { printf '  %s%s%s\n' "$D" "$1" "$N"; }
pause() { local _k; read -rp "Press Enter to continue " _k || exit 0; }

# menu <question> <option>...: arrows or j/k to move, Enter or a number to pick.
# The answer is the option's index, from 0, in $CHOICE.
menu() {
  local q=$1 i key rest cur=0 n
  shift
  local opts=("$@")
  n=${#opts[@]}
  printf '\n%s%s%s %s(↑/↓, Enter)%s\n' "$B" "$q" "$N" "$D" "$N"
  while :; do
    for ((i = 0; i < n; i++)); do
      if [ "$i" = "$cur" ]; then printf '\033[2K  %s> %d. %s%s\n' "$C" $((i + 1)) "${opts[i]}" "$N"
      else printf '\033[2K    %d. %s\n' $((i + 1)) "${opts[i]}"; fi
    done
    IFS= read -rsn1 key || exit 0
    case "$key" in
      $'\033') IFS= read -rsn2 -t 1 rest
        case "$rest" in '[A') cur=$(((cur + n - 1) % n)) ;; '[B') cur=$(((cur + 1) % n)) ;; esac ;;
      k) cur=$(((cur + n - 1) % n)) ;;
      j) cur=$(((cur + 1) % n)) ;;
      [1-9]) [ "$key" -le "$n" ] && { CHOICE=$((key - 1)); return; } ;;
      '') CHOICE=$cur; return ;;
    esac
    printf '\033[%dA' "$n"
  done
}

yes_no() { menu "$1" Yes No; [ "$CHOICE" = 0 ]; }

# ask <question> <regex> [default]: repeats until the answer matches. Sets $ANSWER.
ask() {
  local q=$1 re=$2 def=${3:-}
  while :; do
    read -rp "$q${def:+ [$def]}: " ANSWER || exit 0
    ANSWER=${ANSWER:-$def}
    [[ $ANSWER =~ $re ]] && return
    bad "not a valid value"
  done
}

check_tailscale() {
  TSIP=$(ts ip -4 2>/dev/null | head -n1)
  [ -n "$TSIP" ] && { ok "Tailscale is up ($TSIP)"; return 0; }
  bad "Tailscale is not up. Install it from https://tailscale.com/download and sign in."
  return 1
}

check_docker() {
  docker info >/dev/null 2>&1 || { bad "Docker is missing, stopped, or your user may not use it"; return 1; }
  docker compose version >/dev/null 2>&1 || { bad "the Docker Compose plugin is missing"; return 1; }
  ok "Docker and Compose work"
}

# http_code <hub url>: an unauthenticated request; a hub answers 401.
http_code() { curl -s -m 5 -o /dev/null -w '%{http_code}' "${1%/}/v1/models"; }

# ---------------------------------------------------------------- hub

EXTERNAL= # name of a hub container that this folder did not start

hub_cmd() {
  if [ -n "$EXTERNAL" ]; then docker exec "$EXTERNAL" /hive hub "$@"
  else compose exec -T hub /hive hub "$@"; fi
}

hub_state() {
  EXTERNAL=
  [ -n "$(compose ps -q --status running hub 2>/dev/null)" ] && { HUB_STATE=ours; return; }
  if [ "$(http_code "http://$TSIP:11600")" = 401 ]; then
    EXTERNAL=$(docker ps --filter publish=11600 --format '{{.Names}}' | head -n1)
    HUB_STATE=external
    return
  fi
  HUB_STATE=down
}

hub_start() {
  title "Start the hub"
  hub_state
  case $HUB_STATE in
    ours) ok "already running at http://$TSIP:11600"; return 0 ;;
    external)
      ok "a hub already runs at http://$TSIP:11600${EXTERNAL:+ (container $EXTERNAL)}"
      note "Something else manages it, so this menu will not start a second one."
      [ -n "$EXTERNAL" ] && return 0
      bad "it is not a container here: manage it on the machine or tool that runs it"
      return 1 ;;
  esac
  yes_no "Build and start the hub in Docker now?" || return 1
  [ -f config/hive.yaml ] || cp config/hive.example.yaml config/hive.yaml
  mkdir -p data/hub && chmod 700 data/hub
  compose up -d --build || { bad "the hub did not start"; return 1; }
  local i
  for i in 1 2 3 4 5 6 7 8 9 10; do
    [ "$(http_code "http://$TSIP:11600")" = 401 ] && { ok "hub is up at http://$TSIP:11600"; return 0; }
    sleep 1
  done
  bad "the hub does not answer; see: ./hive hub logs"
  return 1
}

hub_add_worker() {
  title "Add a worker device"
  note "One name per device. It gets its own key, shown once."
  ask "Worker name (lowercase letters, digits, dashes)" "$NAME_RE"
  WORKER=$ANSWER
  hub_cmd add-worker "$WORKER" || { bad "could not add $WORKER"; return 1; }
  cat <<TXT

  Copy the key now, or skip it and approve the device when it asks. On that device:
    git clone https://github.com/william-dwe/hivellama && cd hivellama
    ./hive                 # choose "Worker"
    Hub URL:     http://$TSIP:11600
    Worker name: $WORKER
TXT
  pause
}

# set_model <name> <type> <workers, comma separated> <size or empty>
set_model() {
  local file=config/hive.yaml line tmp
  [ -f "$file" ] || cp config/hive.example.yaml "$file"
  line="  $1: { type: $2, workers: [$3]${4:+, size_gb: $4} }"
  tmp=$(mktemp "$file.XXXXXX") && cp -p "$file" "$tmp" || return 1
  MODEL="$1" LINE="$line" awk '
    index($0, "  " ENVIRON["MODEL"] ":") == 1 {
      rest = substr($0, length(ENVIRON["MODEL"]) + 4)
      if (rest !~ /^[ \t]*\{.*\}[ \t]*(#.*)?$/) exit 3
      next
    }
    /^models:[ \t]*(\{\})?[ \t]*$/ { print "models:"; print ENVIRON["LINE"]; done = 1; next }
    { print }
    END { if (!done) { print "models:"; print ENVIRON["LINE"] } }
  ' "$file" > "$tmp"
  case $? in
    0) mv "$tmp" "$file" ;;
    3) rm -f "$tmp"; bad "$1 is written over several lines in $file: edit it by hand"; return 1 ;;
    *) rm -f "$tmp"; return 1 ;;
  esac
}

hub_assign_model() {
  title "Choose a model for your workers"
  note "You can also do this in the dashboard: http://$TSIP:11600/dashboard"
  if [ -n "$EXTERNAL" ]; then
    note "This hub reads a config file kept elsewhere. Add a line like this to it."
    note "That change replaces the hub's model list, including changes made in the dashboard."
    echo '    qwen3:0.6b: { type: chat, workers: [my-macbook], size_gb: 0.6 }'
    pause
    return 0
  fi
  bad "Changing config/hive.yaml replaces the hub's model list: changes made in the dashboard are lost."
  yes_no "Edit config/hive.yaml anyway?" || return 0
  note "Model names are Ollama's, for example qwen3:0.6b or nomic-embed-text."
  ask "Model" '^[A-Za-z0-9][A-Za-z0-9._/:-]*$' qwen3:0.6b
  local model=$ANSWER types=(chat embedding systemone) type
  menu "What kind of model is it?" "chat" "embedding" "systemone (decision model)"
  type=${types[CHOICE]}
  ask "Workers that serve it, comma separated" '^[a-z0-9][a-z0-9-]*( *, *[a-z0-9][a-z0-9-]*)*$' "${WORKER:-}"
  local workers=$ANSWER
  ask "Size in GB, to skip devices that are too small (Enter to skip)" '^([0-9]+(\.[0-9]+)?)?$'
  set_model "$model" "$type" "$workers" "$ANSWER" || return 1
  ok "saved in config/hive.yaml; the hub picks it up without a restart"
}

hub_connect() {
  title "Connect 9router (or any OpenAI-compatible client)"
  echo "  Base URL: http://$TSIP:11600/v1"
  note "A client on the hub's own Docker network uses the container's name instead of the IP."
  yes_no "Show the client API key on this screen?" && hub_cmd client-key
  pause
}

hub_dashboard() {
  title "Dashboard"
  echo "  Open http://$TSIP:11600/dashboard and enter the admin key."
  yes_no "Show the admin key on this screen?" && hub_cmd admin-key
  pause
}

hub_menu() {
  title "Hub"
  note "The hub runs on one always-on Linux machine and sends requests to workers."
  [ "$(uname)" = Linux ] || { bad "set the hub up on a Linux machine"; pause; return; }
  check_tailscale && check_docker || { pause; return; }
  hub_state
  if [ "$HUB_STATE" = down ]; then
    note "First time: start the hub, add a worker, choose a model, connect a client."
    hub_start && hub_add_worker && hub_assign_model && hub_connect || { pause; return; }
  fi
  while :; do
    hub_state
    case $HUB_STATE in
      down) menu "Hub is stopped" "Start it" "Back"
        [ "$CHOICE" = 0 ] || return
        hub_start || pause
        continue ;;
      external) [ -n "$EXTERNAL" ] || { hub_start; pause; return; }
        note "Using the running hub in container $EXTERNAL, which something else manages." ;;
    esac
    menu "Hub: what next?" "Add a worker" "Choose a model" "Connect 9router / a client" "Dashboard" "Back"
    case $CHOICE in
      0) hub_add_worker || pause ;;
      1) hub_assign_model || pause ;;
      2) hub_connect ;;
      3) hub_dashboard ;;
      *) return ;;
    esac
  done
}

# ---------------------------------------------------------------- worker

worker_setup() {
  title "Worker"
  note "A worker lends this device to the hub. You need the hub's address."
  note "Paste the key of a worker added on the dashboard, or approve this device there."
  local os
  os=$(uname)
  check_tailscale || { pause; return; }
  if [ "$os" = Darwin ]; then
    [ "$(uname -m)" = arm64 ] || { bad "the Mac worker needs Apple Silicon"; pause; return; }
    ok "Apple Silicon Mac"
  else
    check_docker || { pause; return; }
  fi

  local HIVE_HUB= HIVE_NAME= saved
  # shellcheck disable=SC1091
  [ -f worker.env ] && . ./worker.env
  saved=$HIVE_NAME

  while :; do
    ask "Hub URL" "${HUB_RE%?}/?$" "$HIVE_HUB"
    HIVE_HUB=${ANSWER%/}
    if [ "$os" = Darwin ]; then check_mac_hub bin/hive-worker; else check_hub; fi && { ok "the hub answers"; break; }
    bad "this hub can't be used. Is it running, and is this device on the same tailnet?"
    yes_no "Try another address?" || return
  done
  [ "$HUB_IP" != "$TSIP" ] || bad "Known limit: a worker on the hub's own machine may not be reachable by the hub."
  ask "Worker name (lowercase letters, digits, dashes)" "$NAME_RE" "${HIVE_NAME:-$(default_name)}"
  HIVE_NAME=$ANSWER

  local keyfile flags=() HIVE_NEW_KEY=0
  if [ "$os" = Darwin ]; then keyfile="${HIVE_HOME:-$HOME/.config/hivellama}/worker.key"
  else keyfile=data/worker/worker.key; fi
  if [ -s "$keyfile" ]; then
    [ -n "$saved" ] && [ "$saved" != "$HIVE_NAME" ] && note "The saved key was for $saved."
    yes_no "Use the key already saved on this device?" || HIVE_NEW_KEY=1
  fi

  title "How much to share"
  note "Press Enter to keep the current setting (at first: 70% of RAM, 50 GB disk, 2 at once)."
  ask "Largest model, GB of memory" '^([0-9]+(\.[0-9]+)?)?$'
  [ -n "$ANSWER" ] && flags+=(--max-memory "$ANSWER")
  ask "Disk for models, GB" '^([1-9][0-9]*)?$'
  [ -n "$ANSWER" ] && flags+=(--max-disk "$ANSWER")
  ask "Requests at once" '^([1-9][0-9]?)?$'
  [ -n "$ANSWER" ] && flags+=(--max-parallel "$ANSWER")

  local gpu=0
  if [ "$os" != Darwin ] && command -v nvidia-smi >/dev/null; then
    yes_no "Use the NVIDIA GPU?" && gpu=1
  fi

  yes_no "Start the worker $HIVE_NAME for $HIVE_HUB?" || return
  printf 'HIVE_HUB=%q\nHIVE_NAME=%q\n' "$HIVE_HUB" "$HIVE_NAME" > worker.env
  if [ "$os" = Darwin ]; then
    note "It runs in this window; Ctrl+C stops it. Next time: ./hive worker up"
    # The "+" form keeps bash 3.2 from failing on an empty list.
    mac_worker_up ${flags[@]+"${flags[@]}"}
  else
    HIVE_NEW_KEY=$HIVE_NEW_KEY HIVE_GPU=$gpu ./hive worker up --hub "$HIVE_HUB" --name "$HIVE_NAME" ${flags[@]+"${flags[@]}"} ||
      { bad "the worker did not start"; pause; return; }
    ok "started. Logs: ./hive worker logs   Stop: ./hive worker down"
    pause
  fi
}

wizard() {
  printf '%s\nHivellama%s: run models on your own devices, over Tailscale.\n' "$B" "$N"
  while :; do
    menu "Set up this machine as" \
      "Worker: lend this device to run models" \
      "Hub: the one endpoint that routes to workers (Linux)" \
      "Quit"
    case $CHOICE in
      0) worker_setup ;;
      1) hub_menu ;;
      *) return 0 ;;
    esac
  done
}
