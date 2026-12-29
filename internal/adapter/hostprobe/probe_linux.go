package hostprobe

import (
	"syscall"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
)

// sysLandlockCreateRuleset is the same number on every architecture (kernel 5.13).
const sysLandlockCreateRuleset = 444

// landlockCreateRulesetVersion asks for the ABI version instead of a ruleset.
const landlockCreateRulesetVersion = 1

// landlockMinimumABI is confine.MinimumABI: an older version cannot refuse to
// truncate a file. Adapters do not import each other; a composition-root test
// keeps the two equal in effect.
const landlockMinimumABI = 3

func kernelFacts() permissions.Facts {
	return permissions.Facts{Landlock: landlockAvailable()}
}

func landlockAvailable() bool {
	abi, _, errno := syscall.Syscall(sysLandlockCreateRuleset, 0, 0, landlockCreateRulesetVersion)
	return errno == 0 && int(abi) >= landlockMinimumABI
}
