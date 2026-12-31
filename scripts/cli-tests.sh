#!/usr/bin/env sh
# Runs the tests of cmd/tarmind in shards. They mostly wait for child processes
# and use t.Setenv and t.Chdir, so they cannot use t.Parallel; separate
# processes can overlap. Every top-level test is in exactly one shard.
#
#   scripts/cli-tests.sh 2/3 [go test flags]    one shard (CI: one runner each)
#   scripts/cli-tests.sh all/3 [go test flags]  all shards at once on this machine
set -eu

usage() {
  echo "usage: $0 INDEX/TOTAL|all/TOTAL [go test flags]" >&2
  exit 2
}

[ "$#" -ge 1 ] || usage
case "$1" in */*) ;; *) usage ;; esac
index=${1%/*}
total=${1#*/}
shift
case "$total" in '' | *[!0-9]* | 0*) usage ;; esac
case "$index" in
  all) ;;
  '' | *[!0-9]* | 0*) usage ;;
  *) [ "$index" -le "$total" ] || usage ;;
esac

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
# In a file, not a pipe, so that a build failure stops the script.
go test "$@" -list . ./cmd/tarmind > "$work/list"
grep -E '^(Test|Example|Fuzz)' "$work/list" > "$work/names" || {
  echo "cli-tests: no tests found in ./cmd/tarmind" >&2
  exit 1
}

# Neighbours in a file cost about the same, so deal the names out in turn.
run_shard() {
  shard=$1
  shift
  names=$(awk -v shard="$shard" -v total="$total" 'NR % total == shard % total' "$work/names" | paste -s -d '|' -)
  if [ -z "$names" ]; then
    echo "cli-tests: shard $shard/$total is empty" >&2
    return 1
  fi
  go test "$@" -count=1 -run "^($names)\$" ./cmd/tarmind
}

if [ "$index" != all ]; then
  run_shard "$index" "$@"
  exit
fi

shard=1
while [ "$shard" -le "$total" ]; do
  (
    status=0
    run_shard "$shard" "$@" > "$work/output.$shard" 2>&1 || status=$?
    echo "$status" > "$work/status.$shard"
  ) &
  shard=$((shard + 1))
done
wait

failed=0
shard=1
while [ "$shard" -le "$total" ]; do
  echo "cli-tests: shard $shard/$total"
  cat "$work/output.$shard"
  [ "$(cat "$work/status.$shard")" = 0 ] || failed=1
  shard=$((shard + 1))
done
exit "$failed"
