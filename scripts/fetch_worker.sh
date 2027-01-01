# Downloading the Mac worker program, with progress. Sourced by ../hive.
# Written for bash 3.2, the version on macOS. Its lines match the ones the
# worker itself prints: internal/repository/console_repository.go.
# shellcheck shell=bash

QUIET=30     # seconds without data before saying so
LOG_EVERY=30 # seconds between lines in a log file, at most
GIVE_UP=300  # seconds without data before stopping

# The terminal's width, or nothing when there is none. fetch_worker keeps stderr
# as 3.
columns() {
  local size
  [ -t 3 ] && [ "${TERM:-dumb}" != dumb ] || return 0
  size=$(stty size <&3) || size=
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

# reply <folder>: the status and Content-Length of the last reply in curl's dump
# of the headers. Nothing if that reply is not complete.
reply() {
  awk '{ sub(/\r$/, "") }
    /^HTTP\// { code = $2; size = ""; whole = 0 }
    tolower($1) == "content-length:" { size = $2 }
    $0 == "" { whole = 1 }
    END { if (whole) print code, size }' "$1/head"
}

# whole <folder>: true only if the hub answered 200 and all of the body is here.
whole() {
  local have code size
  read -r code size < <(reply "$1") || return 1
  have=$(wc -c < "$1/body") || return 1
  [ "$code" = 200 ] && [ "$have" -gt 0 ] && [ "$have" -eq "${size:-$have}" ]
}

# fetch_worker <hub> <name> <key file> <program>
#
# The program appears only after curl succeeded and the body is whole. Anything
# else is a failure. The body is a subshell, so that every way out of it goes
# through its exit trap.
fetch_worker() (
  program=$4 tmp='' curl='' progress='' why='it ended unexpectedly'
  set +eu # a cleanup or a drawing that fails must not end it early
  say "Downloading the worker program from the hub."
  exec 3>&2 2>/dev/null # only our own messages, on 3; not bash's about ended jobs
  trap end_fetch EXIT
  trap 'why=; exit 130' INT TERM HUP
  mkdir -p "$(dirname "$program")" && tmp=$(mktemp -d "$program.XXXXXX") ||
    { why="cannot write next to $program"; exit 1; }

  # In the background, because bash runs a trap only between commands and during
  # wait. The key goes to curl on stdin so it does not show in the process list.
  printf 'user = "%s:%s"\n' "$2" "$(cat "$3")" |
    curl "${HUB_CURL[@]}" -s -S -N -K - --connect-timeout "$GIVE_UP" --speed-limit 1 --speed-time "$GIVE_UP" \
      -D "$tmp/head" -o "$tmp/body" "$1/hive/download/darwin-arm64" 2>"$tmp/error" &
  curl=$!
  # Only draws: nothing here looks at how it ends.
  show_progress "$curl" "$tmp" &
  progress=$!

  status=0
  wait "$curl" || status=$?
  curl=
  if [ "$status" = 0 ] && whole "$tmp"; then
    chmod +x "$tmp/body" && mv "$tmp/body" "$program" && why= && exit 0
    why="cannot write $program"
  elif [ "$status" = 28 ]; then why="no data for $(span "$GIVE_UP")"
  elif [ "$status" != 0 ]; then
    why=$(tail -n 1 "$tmp/error")
    why=${why:-curl stopped with status $status}
  else
    read -r code size < <(reply "$tmp")
    if [ "${code:-200}" = 200 ]; then why="the reply was not complete"; else why="the hub answered HTTP $code"; fi
  fi
  exit 1
)

# The only cleanup of fetch_worker, whatever ended it. KILL also ends a process
# that is paused.
end_fetch() {
  trap '' INT TERM HUP
  # shellcheck disable=SC2086
  kill -9 $curl $progress
  wait
  [ -z "$(columns)" ] || printf '\r\033[K' >&3
  [ -z "$tmp" ] || rm -rf "$tmp"
  [ -z "$why" ] || say "hive: the worker program download failed: $why
Check the connection to the hub, then run ./hive worker up again. The download starts from the beginning" 2>&3
}

# show_progress <pid> <folder>: draws until that process ends. It runs apart from
# the download and cannot affect it.
show_progress() {
  local pid=$1 tmp=$2 start=$SECONDS now last=0 done=0 total='' n=0 first speed eta width
  local moved=0 printed=0 tenth=0 step stalled= was text sizes
  local at=(0) got=(0) # seconds and bytes at each turn, for the speed over the last ten
  while sleep 1 && kill -0 "$pid"; do
    now=$((SECONDS - start))
    [ "$now" -gt "$last" ] || continue
    last=$now step=$(($(wc -c < "$tmp/body")))
    if [ "$step" -gt "$done" ]; then done=$step moved=$now; fi
    [ -n "$total" ] || read -r _ total < <(reply "$tmp")

    n=$((n + 1)) at[n]=$now got[n]=$done
    first=$((n > 10 ? n - 10 : 0))
    speed=$(((done - got[first]) / (now - at[first])))
    eta= step=0
    if [ "${total:-0}" -gt 0 ]; then
      if [ "$speed" -gt 0 ]; then eta=$(span $(((total - done) / speed))); fi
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
    elif [ "$done" = 0 ]; then
      set -- "connecting ($(span "$now"))"
    else
      speed="$(bytes "$speed")/s"
      set -- "$sizes, $speed${eta:+, about $eta left}" "$text, $speed${eta:+, about $eta left}" \
        "$text, $speed${eta:+, $eta left}" "$text${eta:+, $eta left}" "$text"
    fi

    width=$(columns)
    if [ -n "$width" ]; then
      printf '\r\033[K%s' "$(first_fit $((width - 1)) "worker program: $1" "$@")" >&3
    elif [ "$step" -gt "$tenth" ] || { [ -n "$stalled" ] && [ -z "$was" ]; } || [ $((now - printed)) -ge "$LOG_EVERY" ]; then
      printf 'worker program: %s\n' "$1" >&3
      printed=$now tenth=$step
    fi
  done
}
