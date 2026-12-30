#!/bin/sh
# Shows that a packaged app does not run without its sandbox (REL1-AC19):
#   sh e2e/without-userns.sh APP-EXECUTABLE
# It starts the app, under xvfb-run, where no user namespace can be created, and
# passes when Chromium stops it before it shows anything. Needs no root; it needs
# unprivileged user namespaces on the machine that runs the check.
set -eu
[ $# -eq 1 ] || { echo "usage: sh e2e/without-userns.sh APP-EXECUTABLE" >&2; exit 2; }

# Stage two: root of a fresh user namespace allows one more namespace and moves
# into it as an ordinary user, so the program there can create none.
if [ "${TARMIND_USERNS_STAGE:-}" = 2 ]; then
	echo 1 >/proc/sys/user/max_user_namespaces
	exec unshare --user --map-user=1000 --map-group=1000 -- "$1"
fi

app="$(readlink -f "$1")"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
status=0
HOME="$work" TARMIND_USERNS_STAGE=2 timeout -k 5 60 xvfb-run -a \
	unshare --user --map-root-user -- sh "$(readlink -f "$0")" "$app" >"$work/log" 2>&1 || status=$?
if [ "$status" -ne 0 ] && [ "$status" -ne 124 ] && grep -q 'aborting now\|No usable sandbox' "$work/log"; then
	echo "without user namespaces: OK - the app stopped (exit $status)"
	exit 0
fi
cat "$work/log" >&2
echo "without user namespaces: FAILED - the app did not stop for want of a sandbox (exit $status)" >&2
exit 1
