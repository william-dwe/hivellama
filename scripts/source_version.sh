# The version of the source in this folder, for the Docker build. Sourced by ../hive.
# shellcheck shell=bash

# source_version prints v1.3.0 for the commit with that tag, v1.3.0-5-gabc1234 five
# commits later, and dev-abc1234 without any tag. Changed files add -modified. A
# copy without git is dev: the git of a folder around it says nothing about it.
source_version() {
  local commit
  [ -e .git ] || { echo dev; return; }
  git describe --tags --match 'v[0-9]*.[0-9]*.[0-9]*' --dirty=-modified 2>/dev/null && return
  commit=$(git describe --always --exclude '*' --dirty=-modified 2>/dev/null) && echo "dev-$commit" && return
  echo dev
}
