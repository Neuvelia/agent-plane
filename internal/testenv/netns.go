package testenv

import (
	"os"
	"testing"
)

// RequireNetworkNamespacesVariable makes a machine that cannot start a command
// without a network fail the tests that need it. The CI job that proves F3.9b
// sets it, so a skip there is a failure.
const RequireNetworkNamespacesVariable = "TARMIND_REQUIRE_NETNS"

// RequireNetworkNamespaces skips the test when missing says why this machine
// cannot start a command without a network, and fails it where
// RequireNetworkNamespacesVariable is set.
func RequireNetworkNamespaces(t *testing.T, missing error) {
	t.Helper()
	switch {
	case missing == nil:
	case os.Getenv(RequireNetworkNamespacesVariable) != "": //nolint:forbidigo // a switch of the test run, not configuration of the product
		t.Fatalf("%s is set: %v", RequireNetworkNamespacesVariable, missing)
	default:
		t.Skipf("NOT PROVEN on this machine: %v", missing)
	}
}
