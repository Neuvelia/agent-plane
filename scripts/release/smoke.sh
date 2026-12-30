#!/usr/bin/env bash
# Checks the release archive of this machine's platform as a user would: the
# checksums, the contents, the version, and three commands (REL1, "Fifth step").
#
#   scripts/release/smoke.sh DIRECTORY TAG COMMIT
#
# DIRECTORY holds the archives and SHA256SUMS. It needs no Go.
set -euo pipefail

if [[ $# -ne 3 ]]; then
  echo "usage: smoke.sh DIRECTORY TAG COMMIT" >&2
  exit 2
fi
directory="$1"
version="${2#v}"
commit="$3"
graphs="$(cd "$(dirname "${BASH_SOURCE[0]}")/testdata" && pwd)"

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) echo "smoke: no archive for $(uname -s)" >&2; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) echo "smoke: no archive for $(uname -m)" >&2; exit 1 ;;
esac

if command -v sha256sum >/dev/null; then
  verify=(sha256sum)
else
  verify=(shasum -a 256)
fi
(cd "$directory" && "${verify[@]}" -c SHA256SUMS)

name="tarmind-$version-$os-$arch"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
# Match writeArchive's exact order, including the directory and all five
# regular files. Use -P only when listing, so leading slashes stay visible.
# GNU tar and bsdtar agree on the first type character of a verbose listing.
archive="$directory/$name.tar.gz"
printf '%s\n' "$name/" "$name/tarmind" "$name/LICENSE" "$name/NOTICE" \
  "$name/THIRD_PARTY_NOTICES" "$name/README" > "$work/paths"
printf '%s\n' d - - - - - > "$work/types"
if ! LC_ALL=C tar -tzPf "$archive" | cmp -s - "$work/paths" ||
   ! LC_ALL=C tar -tvzPf "$archive" | cut -c1 | cmp -s - "$work/types"; then
  echo "smoke: unexpected archive members in $name.tar.gz" >&2
  exit 1
fi
rm "$work/paths" "$work/types"
tar -xzf "$archive" -C "$work"

expect() {
  if [[ "$2" != "$3" ]]; then
    printf 'smoke: %s:\n%s\nwant:\n%s\n' "$1" "$2" "$3" >&2
    exit 1
  fi
}
expect "files in the archive" "$(cd "$work" && find . -type f | LC_ALL=C sort)" \
  "$(printf './%s\n' "$name/LICENSE" "$name/NOTICE" "$name/README" "$name/THIRD_PARTY_NOTICES" "$name/tarmind")"

tarmind="$work/$name/tarmind"
cd "$work" # nothing below may depend on the repository
reported="$("$tarmind" version)"
printf '%s\n' "$reported"
expect "version and commit" "$(sed -n 1,2p <<<"$reported")" "$version"$'\n'"commit: $commit"

"$tarmind" graph validate "$graphs/smoke.yaml"
output="$("$tarmind" run "$graphs/smoke.yaml")"
printf '%s\n' "$output"
if ! grep -Fq 'joined:left+right' <<<"$output"; then
  echo "smoke: the run did not join both branches" >&2
  exit 1
fi
status=0
"$tarmind" run "$graphs/smoke-failure.yaml" || status=$?
expect "exit code of a failed run" "$status" 4
echo "smoke: $name OK"
