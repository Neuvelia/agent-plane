//go:build windows

package envsecrets

import (
	"context"
	"os"
	"testing"
)

// Windows compares variable names without case, so env/gh_token finds GH_TOKEN
// through the lookup the composition root injects (ADR-0029, amendment "secrets
// on Windows", S3).
func TestWindowsProviderFindsAVariableInAnyCase(t *testing.T) {
	t.Setenv("TARMIND_ANY_CASE_SECRET", canary)
	provider := Provider{Lookup: os.LookupEnv}
	for _, name := range []string{"TARMIND_ANY_CASE_SECRET", "tarmind_any_case_secret", "Tarmind_Any_Case_Secret"} {
		got, err := provider.Resolve(context.Background(), envRef(name))
		if err != nil || got.Reveal() != canary {
			t.Errorf("env/%s: %v; want the value of TARMIND_ANY_CASE_SECRET", name, err)
		}
	}
}
