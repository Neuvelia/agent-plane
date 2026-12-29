package testenv

import (
	"os"
	"testing"
)

// RequireLandlockVariable makes a missing kernel mechanism fail the tests that
// need it. The CI job that proves F3.9b sets it, so a skip there is a failure.
const RequireLandlockVariable = "TARMIND_REQUIRE_LANDLOCK"

// RequireLandlock skips the test when missing says why this kernel cannot
// confine writes, and fails it where RequireLandlockVariable is set.
func RequireLandlock(t *testing.T, missing error) {
	t.Helper()
	switch {
	case missing == nil:
	case os.Getenv(RequireLandlockVariable) != "": //nolint:forbidigo // a switch of the test run, not configuration of the product
		t.Fatalf("%s is set: %v", RequireLandlockVariable, missing)
	default:
		t.Skipf("NOT PROVEN on this machine: %v", missing)
	}
}
