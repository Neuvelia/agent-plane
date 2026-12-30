package opencode

import "testing"

// The provider of a key depends on the model, so the rule is the shape of the
// name: an upper-case provider and _API_KEY, not owned by the adapter.
//
// roadmap: F3.8-AC5
func TestAdapterAcceptsOnlyProviderAPIKeyNames(t *testing.T) {
	for _, variable := range []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "XAI_API_KEY", "OPENROUTER_API_KEY", "GOOGLE_GENERATIVE_AI_API_KEY"} {
		if !(Adapter{}).AcceptsSecret(variable) {
			t.Errorf("%s refused", variable)
		}
	}
	for _, variable := range []string{
		"", "API_KEY", "_API_KEY", "1_API_KEY", "anthropic_api_key", "Openai_API_KEY", "openai_API_KEY", "A B_API_KEY", "A=B_API_KEY",
		"OPENAI_API_KEY ", "OPENAI_API_KEY_FILE", "OPENAI_BASE_URL", "ANTHROPIC_AUTH_TOKEN", "AWS_SECRET_ACCESS_KEY", "GH_TOKEN",
		"OPENCODE_API_KEY", "XDG_API_KEY", "HOME", "PATH", "LD_PRELOAD", "NODE_OPTIONS", "HTTPS_PROXY",
	} {
		if (Adapter{}).AcceptsSecret(variable) {
			t.Errorf("%q accepted", variable)
		}
	}
}
