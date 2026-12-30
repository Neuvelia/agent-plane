package copilot

import (
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

const fakeToken = "fake-token-value"

func grantedTokens(variables ...string) secrets.Env {
	var bindings []secrets.Binding
	for _, variable := range variables {
		bindings = append(bindings, secrets.Binding{Variable: variable, Secret: "login", Value: secrets.NewValue(fakeToken)})
	}
	return secrets.NewEnv(bindings)
}

// A node with a token from secret_env names one of the two token variables,
// whichever field names the other.
//
// roadmap: F3.8-AC5
func TestSecretEnvNamesOneTokenOnly(t *testing.T) {
	t.Setenv(tokenName, fakeToken)
	t.Setenv(fallbackTokenName, fakeToken)
	for name, c := range map[string]struct {
		refs    []string
		granted secrets.Env
	}{
		"both in secret_env":     {nil, grantedTokens(tokenName, fallbackTokenName)},
		"fallback by reference":  {[]string{fallbackTokenName}, grantedTokens(tokenName)},
		"preferred by reference": {[]string{tokenName}, grantedTokens(fallbackTokenName)},
	} {
		env, err := environment(c.refs, c.granted)
		requireKind(t, err, "copilot_environment")
		if env != nil || !strings.Contains(err.Error(), "name exactly one token") || strings.Contains(err.Error(), fakeToken) {
			t.Errorf("%s: env=%d err=%v", name, len(env), err)
		}
	}
	// Without secret_env the references keep their meaning.
	if env, err := environment([]string{tokenName, fallbackTokenName}, secrets.Env{}); err != nil || len(env) != 2 {
		t.Fatalf("env=%d err=%v", len(env), err)
	}
}
