package worktree

import "testing"

func TestMountedInIgnoresHowTheParentsAreSpelled(t *testing.T) {
	const root = "/Users/me/Caf\u00e9/tarmind-1f-2e"
	for point, want := range map[string]bool{
		root:                                     true,
		root + "/sub":                            true,
		"/users/ME/Cafe\u0301/tarmind-1F-2E/sub": true,
		"/System/Volumes/Data/Users/me/Cafe\u0301/tarmind-1f-2e": true,
		root + "0":            false,
		"/Users/me/Caf\u00e9": false,
		"/":                   false,
	} {
		if got := mountedIn(root, point); got != want {
			t.Errorf("mountedIn(%q) = %t", point, got)
		}
	}
}
