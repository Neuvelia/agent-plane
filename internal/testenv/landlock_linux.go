package testenv

import (
	"testing"

	"golang.org/x/sys/unix"
)

// landlockNeeded is the Landlock version the spec asks for. It is written here
// again so that the test gate does not rest on the product's own constant.
const landlockNeeded = 3

// RequireProbedLandlock is RequireLandlock for what the product's own probe
// says. A probe that says no is checked against the kernel: where it offers the
// needed version, the test fails, so a probe that stops working is never a skip.
func RequireProbedLandlock(t *testing.T, probe error) {
	t.Helper()
	abi, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if probe != nil && errno == 0 && abi >= landlockNeeded {
		t.Fatalf("the kernel offers Landlock version %d, and the probe says no: %v", abi, probe)
	}
	RequireLandlock(t, probe)
}
