#!/usr/bin/env sh
# Smoke test of an extracted CLI release archive (REL1): the files are there,
# `version` reports the released version, and `graph validate` and `run` succeed
# on a three-node Shell graph. Run it on the archive's own platform.
# usage: scripts/release-smoke.sh EXTRACTED_DIR VERSION
set -eu

if [ "$#" -ne 2 ]; then
	echo "usage: $0 EXTRACTED_DIR VERSION" >&2
	exit 2
fi
dir=$(cd "$1" && pwd)
version=$2
graph=$(cd "$(dirname "$0")/release-smoke" && pwd)/graph.yaml

fail() {
	echo "release smoke: $*" >&2
	exit 1
}

for name in tarmind LICENSE NOTICE THIRD_PARTY_NOTICES README.txt; do
	[ -s "$dir/$name" ] || fail "$name is missing or empty"
done

# The program runs in a new empty directory, where it keeps the run.
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cp "$graph" "$work/graph.yaml"
cd "$work"

reported=$("$dir/tarmind" version | head -n 1)
[ "$reported" = "$version" ] || fail "version reports \"$reported\", expected \"$version\""
"$dir/tarmind" graph validate graph.yaml || fail "graph validate failed"
"$dir/tarmind" run graph.yaml --store-dir "$work/runs" || fail "run failed"
echo "release smoke: OK"
