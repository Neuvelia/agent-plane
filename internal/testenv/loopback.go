package testenv

import (
	"os"
	"testing"
)

// RequireLoopbackVariable makes a machine that gives a command without a
// network no localhost of its own fail the tests that need one. A job that
// proves F3.9f-AC9 sets it, so a skip there is a failure.
const RequireLoopbackVariable = "TARMIND_REQUIRE_LOOPBACK"

// RequireLoopback skips the test when missing says why this machine gives no
// such localhost, and fails it where RequireLoopbackVariable is set.
func RequireLoopback(t *testing.T, missing error) {
	t.Helper()
	switch {
	case missing == nil:
	case os.Getenv(RequireLoopbackVariable) != "": //nolint:forbidigo // a switch of the test run, not configuration of the product
		t.Fatalf("%s is set: %v", RequireLoopbackVariable, missing)
	default:
		t.Skipf("NOT PROVEN on this machine: %v", missing)
	}
}
