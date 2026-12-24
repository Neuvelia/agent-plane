package gitstate

import (
	"slices"
	"testing"
)

// A read of untrusted repository state fetches nothing and reads objects as they
// are stored.
func TestOfflineOptionsFetchNothingAndIgnoreReplaceRefs(t *testing.T) {
	got := OfflineOptions().extraEnv
	for _, want := range []string{"GIT_ALLOW_PROTOCOL=none", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1"} {
		if !slices.Contains(got, want) {
			t.Errorf("%s is not set: %q", want, got)
		}
	}
}
