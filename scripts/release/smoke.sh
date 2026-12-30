#!/usr/bin/env bash
# Checks the release archive of this machine's platform as a user would: the
# checksums, the contents, the version, and three commands (REL1, "Fifth step").
#
#   scripts/release/smoke.sh DIRECTORY TAG COMMIT [UTC_DATE]
#
# DIRECTORY holds the archives and SHA256SUMS. It needs no Go.
set -euo pipefail

if [[ $# -lt 3 || $# -gt 4 ]]; then
  echo "usage: smoke.sh DIRECTORY TAG COMMIT [UTC_DATE]" >&2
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
name="tarmind-$version-$os-$arch"

# Check only canonical release basenames before opening any listed file.
# Recreate the manifest byte for byte: both checksum tools tolerate junk in -c mode.
rebuild_manifest() {
  local line file seen=" " count=0
  [[ "$version" =~ ^[0-9A-Za-z.-]+$ ]] || return 1
  while IFS= read -r line; do
    file="${line:66}"
    case "$file" in
      "tarmind-$version-linux-amd64.tar.gz" | "tarmind-$version-linux-arm64.tar.gz" | \
      "tarmind-$version-darwin-amd64.tar.gz" | "tarmind-$version-darwin-arm64.tar.gz") ;;
      *) return 1 ;;
    esac
    [[ "$seen" != *" $file "* && -f "$file" && ! -L "$file" ]] || return 1
    seen+="$file "
    count=$((count + 1))
    "${verify[@]}" "$file" || return 1
  done < SHA256SUMS
  # The allowlist has four names and duplicates have already been refused.
  [[ "$count" == 4 ]]
}
if ! (cd "$directory" && [[ -f SHA256SUMS && ! -L SHA256SUMS ]] && rebuild_manifest | cmp -s - SHA256SUMS); then
  echo "smoke: invalid SHA256SUMS or checksum mismatch (expected all four CLI archives)" >&2
  exit 1
fi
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

# CI checks out the tag. A correct filename and checksum alone cannot show
# whether the build included that tag's legal text.
source_root="$(cd "$graphs/../../.." && pwd)"
for file in LICENSE NOTICE THIRD_PARTY_NOTICES; do
  if ! cmp -s "$source_root/$file" "$work/$name/$file"; then
    echo "smoke: $file differs from the release checkout" >&2
    exit 1
  fi
done

expect() {
  if [[ "$2" != "$3" ]]; then
    printf 'smoke: %s:\n%s\nwant:\n%s\n' "$1" "$2" "$3" >&2
    exit 1
  fi
}
expect "files in the archive" "$(cd "$work" && find . -type f | LC_ALL=C sort)" \
  "$(printf './%s\n' "$name/LICENSE" "$name/NOTICE" "$name/README" "$name/THIRD_PARTY_NOTICES" "$name/tarmind")"

# Use the commit timestamp in UTC even for a tag pointing at a commit made
# in another zone. Local verification of an exported build may supply the date.
expected_date="${4-}"
if [[ -z "$expected_date" ]]; then
  [[ "$commit" =~ ^[0-9a-f]{40}$ ]] || { echo "smoke: expected a full commit ID" >&2; exit 1; }
  expected_date="$(TZ=UTC git --no-replace-objects -C "$graphs" show -s --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ "$commit")"
fi
tarmind="$work/$name/tarmind"
cd "$work" # nothing below may depend on the repository
reported="$("$tarmind" version)"
printf '%s\n' "$reported"
expect "version, commit and date" "$reported" "$version"$'\n'"commit: $commit"$'\n'"date: $expected_date"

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
