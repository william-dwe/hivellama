# Downloading the Mac worker program, with progress. Sourced by ../hive.
# Written for bash 3.2, the version on macOS. Its lines match the ones the
# worker itself prints: internal/repository/console_repository.go.
# shellcheck shell=bash

QUIET=30     # seconds without data before saying so
LOG_EVERY=30 # seconds between lines in a log file, at most
GIVE_UP=300  # seconds without data before stopping

# The terminal's width, or nothing when stderr is not a terminal.
columns() {
  local size
  [ -t 2 ] && [ "${TERM:-dumb}" != dumb ] || return 0
  size=$(stty size <&2 2>/dev/null) || size=
  size=${size#* }
  if [ "${size:-0}" -gt 0 ]; then echo "$size"; else echo 80; fi
}

bytes() {
  if [ "$1" -lt 1000 ]; then echo "$1 B"
  elif [ "$1" -lt 1000000 ]; then echo "$(($1 / 1000)).$(($1 % 1000 / 100)) kB"
  else echo "$(($1 / 1000000)).$(($1 % 1000000 / 100000)) MB"; fi
}

span() {
  if [ "$1" -lt 60 ]; then echo "$1s"
  elif [ "$1" -lt 3600 ]; then echo "$(($1 / 60))m$(($1 % 60))s"
  else echo "$(($1 / 3600))h$(($1 % 3600 / 60))m"; fi
}

# first_fit <width> <text>...: the first text that fits, or the start of the last.
first_fit() {
  local width=$1 text
  shift
  for text in "$@"; do
    [ "${#text}" -gt "$width" ] || break
  done
  printf '%s' "${text:0:width}"
}

# The last value of a header, in curl's dump of them.
header() { tr -d '\r' < "$1" 2>/dev/null | sed -n "s/^$2 *//p" | tail -n 1; }

# fetch_worker <hub> <name> <key file> <program>
fetch_worker() {
  local url=$1/hive/download/darwin-arm64 program=$4 tmp= pid= why=
  say "Downloading the worker program from the hub."
  # A process in the background does not get Ctrl+C, so curl is stopped here.
  trap 'kill $pid 2>/dev/null; rm -rf "$tmp"; [ -z "$(columns)" ] || printf "\r\033[K" >&2; exit 130' INT TERM HUP
  mkdir -p "$(dirname "$program")"
  tmp=$(mktemp -d "$program.XXXXXX") || die "cannot write next to $program"
  : > "$tmp/body"
  # The key goes to curl on stdin so it does not show in the process list.
  printf 'user = "%s:%s"\n' "$2" "$(cat "$3")" |
    curl -s -S -N -K - -D "$tmp/head" -o "$tmp/body" "$url" 2>"$tmp/error" &
  pid=$!
  watch_fetch "$pid" "$tmp" || why="no data for $(span "$GIVE_UP")"
  if [ -n "$why" ]; then kill "$pid" 2>/dev/null || true; fi
  if ! wait "$pid" 2>/dev/null && [ -z "$why" ]; then why=$(tail -n 1 "$tmp/error"); fi
  if [ -z "$why" ]; then
    why=$(header "$tmp/head" 'HTTP[^ ]*')
    if [ "${why%% *}" = 200 ]; then why=; else why="the hub answered HTTP ${why%% *}"; fi
  fi
  if [ -z "$why" ]; then chmod +x "$tmp/body" && mv "$tmp/body" "$program" || why="could not save $program"; fi
  rm -rf "$tmp"
  trap - INT TERM HUP
  [ -z "$why" ] || die "the worker program download failed: $why
Check the connection to the hub, then run ./hive worker up again. The download starts from the beginning"
}

# watch_fetch <pid> <folder>: shows progress until curl ends. Fails if no data
# comes for GIVE_UP seconds.
watch_fetch() {
  local pid=$1 tmp=$2 start=$SECONDS now last=0 done=0 total=0 n i speed left width
  local moved=0 printed=0 tenth=0 step stalled= was= text eta sizes seen
  seen=(0) # bytes at each second, for the speed over the last ten
  while kill -0 "$pid" 2>/dev/null; do
    sleep 0.5
    now=$((SECONDS - start))
    [ "$now" -gt "$last" ] || continue
    last=$now
    n=$(($(wc -c < "$tmp/body")))
    if [ "$n" -gt "$done" ]; then done=$n moved=$now; fi
    if [ "$total" = 0 ]; then
      total=$(header "$tmp/head" '[Cc]ontent-[Ll]ength:')
      [[ $total =~ ^[0-9]+$ ]] || total=0
    fi

    seen[now]=$done
    i=$((now > 10 ? now - 10 : 0))
    while [ -z "${seen[i]:-}" ]; do i=$((i + 1)); done
    speed=$(((done - seen[i]) / (now - i)))
    left=$((total - done)) eta= step=0
    if [ "$left" -gt 0 ] && [ "$speed" -gt 0 ]; then eta=$(span $((left / speed))); fi

    if [ "$total" -gt 0 ]; then
      step=$((done * 10 / total)) text="$((done * 100 / total))%"
      sizes="$text, $(bytes "$done") of $(bytes "$total")"
    elif [ "$done" -gt 0 ]; then
      text=$(bytes "$done") sizes=$text
    else
      text=connecting sizes=$text
    fi
    was=$stalled stalled=
    if [ $((now - moved)) -ge "$QUIET" ]; then
      stalled="no data for $(span $((now - moved)))"
      set -- "$stalled, still trying ($sizes)" "$stalled, still trying" "$stalled"
    elif [ "$sizes" = connecting ]; then
      set -- "connecting ($(span "$now"))"
    else
      speed="$(bytes "$speed")/s"
      set -- "$sizes, $speed${eta:+, about $eta left}" "$text, $speed${eta:+, about $eta left}" \
        "$text, $speed${eta:+, $eta left}" "$text${eta:+, $eta left}" "$text"
    fi

    width=$(columns)
    if [ -n "$width" ]; then
      printf '\r\033[K%s' "$(first_fit $((width - 1)) "worker program: $1" "$@")" >&2
    elif [ "$step" -gt "$tenth" ] || { [ -n "$stalled" ] && [ -z "$was" ]; } || [ $((now - printed)) -ge "$LOG_EVERY" ]; then
      say "worker program: $1"
      printed=$now tenth=$step
    fi
    if [ $((now - moved)) -ge "$GIVE_UP" ]; then break; fi
  done
  [ -z "$(columns)" ] || printf '\r\033[K' >&2
  [ $((last - moved)) -lt "$GIVE_UP" ]
}
