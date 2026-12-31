#!/usr/bin/env sh
set -eu

unformatted=$(gofmt -l ./cmd ./internal ./scripts/verifychanges ./scripts/roadmapcheck ./scripts/versionstamp ./scripts/release)
if [ -n "$unformatted" ]; then
  echo "gofmt required for:"
  echo "$unformatted"
  exit 1
fi

go vet ./...
# cmd/tarmind is most of the test time. TARMIND_CLI_SHARDS is for CI only: a
# number runs that package in as many processes at once after the other
# packages, 0 leaves it to other jobs. Unset, one `go test` runs everything.
case "${TARMIND_CLI_SHARDS:-}" in
  '') go test ./... ;;
  *)
    # Like one `go test ./...`, a failure in one part does not hide the other.
    failed=0
    ./scripts/other-tests.sh || failed=1
    if [ "$TARMIND_CLI_SHARDS" != 0 ]; then
      ./scripts/cli-tests.sh "all/$TARMIND_CLI_SHARDS" || failed=1
    fi
    [ "$failed" = 0 ] || exit 1
    ;;
esac
# Roadmap registry, evidence and STATUS.md (ADR-0038); warnings do not fail.
go run ./scripts/roadmapcheck

echo "check: OK"
