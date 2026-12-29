package hostprobe

import (
	"os"
	"strings"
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
	return permissions.Facts{Landlock: landlockAvailable(), UserNamespaces: userNamespacesAvailable()}
}

func landlockAvailable() bool {
	abi, _, errno := syscall.Syscall(sysLandlockCreateRuleset, 0, 0, landlockCreateRulesetVersion)
	return errno == 0 && int(abi) >= landlockMinimumABI
}

// userNamespacesAvailable is conservative: any setting that disables or
// restricts unprivileged user namespaces, or one that cannot be read where it
// must exist, counts as unavailable.
func userNamespacesAvailable() bool {
	if value, ok := readSetting("/proc/sys/user/max_user_namespaces"); !ok || value == "0" {
		return false
	}
	if value, ok := readSetting("/proc/sys/kernel/unprivileged_userns_clone"); ok && value == "0" {
		return false
	}
	if value, ok := readSetting("/proc/sys/kernel/apparmor_restrict_unprivileged_userns"); ok && value != "0" {
		return false
	}
	return true
}

func readSetting(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(data)), true
}
