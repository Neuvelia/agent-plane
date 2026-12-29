#!/usr/bin/env sh
set -eu

unformatted=$(gofmt -l ./cmd ./internal ./scripts/verifychanges ./scripts/roadmapcheck ./scripts/versionstamp \
  ./scripts/releasearchive ./scripts/licensecheck)
if [ -n "$unformatted" ]; then
  echo "gofmt required for:"
  echo "$unformatted"
  exit 1
fi

go vet ./...
go test ./...
# Roadmap registry, evidence and STATUS.md (ADR-0038); warnings do not fail.
go run ./scripts/roadmapcheck
# Licenses of shipped dependencies, from the module cache and the lock file
# (REL1); no network.
go run ./scripts/licensecheck

echo "check: OK"
