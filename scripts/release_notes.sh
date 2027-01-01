#!/usr/bin/env bash
# release_notes.sh v1.3.0: prints that version's text from CHANGELOG.md, for the
# GitHub release. Fails while the text is not final. See docs/RELEASING.md.
set -euo pipefail
file=${2:-$(dirname "$0")/../CHANGELOG.md}
[[ ${1:-} =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "usage: release_notes.sh v1.3.0" >&2; exit 1; }

notes=$(TAG=$1 awk '/^## /{ on = $2 == ENVIRON["TAG"] } on' "$file")
heading=${notes%%$'\n'*}
[ -n "$notes" ] || { echo "CHANGELOG.md has no $1" >&2; exit 1; }
if [[ ! $heading =~ ^"## $1 - "[0-9]{4}-[0-9]{2}-[0-9]{2}$ ]]; then
  echo "not final: the heading must be \"## $1 - <year-month-day>\", and is \"$heading\"" >&2
  exit 1
fi
# GitHub shows each line of a release on its own, so wrapped ones are joined again.
printf '%s\n' "${notes#*$'\n\n'}" | awk '
  function flush() { if (text != "") print text; text = "" }
  /^```/ { flush(); code = !code; print; next }
  code || $0 == "" { flush(); print; next }
  /^(- |#)/ { flush() }
  { sub(/^ +/, ""); text = text (text == "" ? "" : " ") $0 }
  END { flush() }'
