# The version of the source in this folder, for the Docker build. Sourced by ../hive.
# shellcheck shell=bash

# source_version prints v1.3.0 for the commit with that tag, v1.3.0-5-gabc1234 five
# commits later, and dev-abc1234 without any tag. Changed or new files add -modified,
# as they go into the build; ignored ones don't count. A copy without git is dev: the
# git of a folder around it says nothing about it.
source_version() {
  local version changes
  [ -e .git ] || { echo dev; return; }
  version=$(git describe --tags --match 'v[0-9]*.[0-9]*.[0-9]*' 2>/dev/null) ||
    { version=$(git describe --always --exclude '*' 2>/dev/null) && version=dev-$version; } ||
    { echo dev; return; }
  changes=$(git status --porcelain --untracked-files=normal 2>/dev/null) || changes=unknown
  echo "$version${changes:+-modified}"
}
