#!/usr/bin/env bash
# F3.9f T6. Record the host policy and named outcomes without changing either
# the kernel policy or the credentials of the runner.
set -euo pipefail

prove() {
  local package=$1
  shift
  local IFS='|'
  go test -count=1 -timeout=8m -json -run "^($*)$" "$package" |
    jq -ser --args '
      (.[] | select(.Action == "output") | .Output),
      (all(.Action != "skip" and .Action != "fail")) and
      (($ARGS.positional - [.[] | select(.Action == "pass") | .Test]) == [])
    ' "$@"
}

[[ $(uname -s) == Linux && $EUID != 0 ]] || {
  echo "Run on Linux as an ordinary user" >&2
  exit 1
}
uname -sr
git rev-parse HEAD
case "${1:-}" in
  restricted)
    grep -Fx 'ID=ubuntu' /etc/os-release
    grep -Fx 'VERSION_ID="24.04"' /etc/os-release
    key=kernel.apparmor_restrict_unprivileged_userns
    sysctl "$key"
    [[ $(sysctl -n "$key") == 1 ]] || { echo "Expected restricted user namespaces" >&2; exit 1; }
    # The rule that restricts them, to read a refusal of this run against.
    cat /etc/apparmor.d/unprivileged_userns || true
    prove ./cmd/tarmind TestRequiredCheckOnThisLinuxHost
    ;;
  private)
    export TARMIND_REQUIRE_LANDLOCK=1 TARMIND_REQUIRE_NETNS=1 TARMIND_REQUIRE_LOOPBACK=1
    prove ./internal/adapter/confine TestCheckProfileWithLocalhost TestLocalhostOfACommandIsItsOwn
    prove ./cmd/tarmind TestConfinedCheckReachesAServerItStarted TestShellLoopWithAGoTestThatStartsAServer
    ;;
  *) echo "usage: scripts/check-confinement.sh restricted|private" >&2; exit 2 ;;
esac
