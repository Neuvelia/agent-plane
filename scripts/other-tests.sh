#!/usr/bin/env sh
# Runs the tests of every package except cmd/tarmind, whose tests
# scripts/cli-tests.sh runs in shards: scripts/other-tests.sh [go test flags]
set -eu

packages=$(go list ./...)
# Import paths have no spaces, so the unquoted list splits as intended.
# shellcheck disable=SC2046
go test "$@" $(echo "$packages" | grep -v '/cmd/tarmind$')
