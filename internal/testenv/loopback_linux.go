package testenv

import (
	"syscall"
	"testing"
)

// RequireProbedLoopback is RequireLoopback for what the product's own probe
// says. A probe that says no is checked against the system with plain test
// code: where the system's ip command brings up the loopback of a new network
// namespace, the test fails, so a probe that stops working is never a skip.
func RequireProbedLoopback(t *testing.T, probe error) {
	t.Helper()
	if probe != nil && inNewNamespaces(syscall.CLONE_NEWNET, "/bin/sh", "-c", "ip link set lo up").Run() == nil {
		t.Fatalf("the system brings up the loopback of a new network namespace, and the probe says no: %v", probe)
	}
	RequireLoopback(t, probe)
}
