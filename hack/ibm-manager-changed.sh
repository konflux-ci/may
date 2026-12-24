#!/usr/bin/env bash
# Print true when the IBM driver's coverage manager binary at HEAD differs from
# BASE, and false when the two binaries are the same.
#
# The e2e image runs this binary (Dockerfile, ENABLE_COVERAGE=true). -trimpath
# and -buildvcs=false drop the checkout path and the git commit so those do not
# count as a binary change. A test-only edit does not change this binary.
set -euo pipefail

if [[ $# -ne 2 ]]; then
  echo "usage: $0 <base-sha> <head-sha>" >&2
  exit 2
fi

base=$1
head=$2

cd "$(git rev-parse --show-toplevel)"

if ! git cat-file -e "${head}^{commit}" 2>/dev/null; then
  echo "head commit not found: $head" >&2
  exit 1
fi
if ! git cat-file -e "${base}^{commit}" 2>/dev/null; then
  git fetch --no-tags origin "$base"
fi

if [[ "$base" == "$head" ]]; then
  echo "manager binary unchanged: base and head are the same commit" >&2
  echo false
  exit 0
fi

# The manager links drivers/ibm and the replaced may module. Nothing else in
# this repo is an input, so other diffs can skip the build.
if [[ -z "$(git diff --name-only --no-renames "$base" "$head" -- drivers/ibm may)" ]]; then
  echo "manager binary unchanged: drivers/ibm and may are untouched" >&2
  echo false
  exit 0
fi

tmp=$(mktemp -d)
cleanup() {
  local wt
  for wt in "$tmp/base" "$tmp/head"; do
    if [[ -d "$wt" ]]; then
      git worktree remove --force "$wt" >/dev/null 2>&1 || true
    fi
  done
  rm -rf "$tmp"
}
trap cleanup EXIT

git worktree add --detach "$tmp/base" "$base" >&2
git worktree add --detach "$tmp/head" "$head" >&2

# Same flags as drivers/ibm/Dockerfile with ENABLE_COVERAGE=true, plus
# -trimpath and -buildvcs=false so the bytes stay stable across checkouts.
build_manager() {
  local src=$1 dest=$2
  if [[ ! -f "$src/drivers/ibm/go.mod" ]]; then
    echo "no drivers/ibm module in $src" >&2
    return 1
  fi
  (
    cd "$src/drivers/ibm"
    GOWORK=off GOTOOLCHAIN=local CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
      go build -trimpath -buildvcs=false \
      -cover -covermode=atomic -tags=coverage \
      -o "$dest" ./cmd
  )
}

if ! build_manager "$tmp/base" "$tmp/manager-base"; then
  echo "base manager build failed; treating the binary as changed" >&2
  echo true
  exit 0
fi
build_manager "$tmp/head" "$tmp/manager-head"

echo "base $(sha256sum "$tmp/manager-base")" >&2
echo "head $(sha256sum "$tmp/manager-head")" >&2

if cmp -s "$tmp/manager-base" "$tmp/manager-head"; then
  echo "manager binary unchanged" >&2
  echo false
else
  echo "manager binary changed" >&2
  echo true
fi
