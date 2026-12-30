package yamlgraph_test

import (
	"strings"
	"testing"
)

func secretAgent(id, config string) string {
	return "  " + id + ":\n    type: agent\n    config:\n      adapter: claude\n      workspace: /w\n      task: t\n" + config
}

// roadmap: F3.8-AC3
func TestValidateAgentSecretEnvIsAccepted(t *testing.T) {
	nodes := secretAgent("a", "      secret_env: {ANTHROPIC_API_KEY: gh_token}\n") + secretAgent("b", "      secret_env: {}\n")
	if result := validateText(t, secretsGraph(oneSecret, nodes)); !result.Valid() {
		t.Fatalf("diagnostics = %+v", result.Diagnostics)
	}
}

// roadmap: F3.8-AC3
func TestValidateAgentSecretEnvKeepsTheNameRules(t *testing.T) {
	for _, c := range []struct{ name, config, code string }{
		{"undeclared secret", "      secret_env: {LOGIN_KEY: nope}\n", "E_SECRET_ENV_UNDECLARED"},
		{"non-string secret", "      secret_env: {LOGIN_KEY: 7}\n", "E_SECRET_ENV_INVALID"},
		{"not a mapping", "      secret_env: [gh_token]\n", "E_SECRET_ENV_INVALID"},
		{"invalid env name", "      secret_env: {\"A=B\": gh_token}\n", "E_SECRET_ENV_NAME_INVALID"},
		{"reserved env name", "      secret_env: {TARMIND_ATTEMPT: gh_token}\n", "E_SECRET_ENV_NAME_INVALID"},
		{"duplicate env name", "      secret_env: {LOGIN_KEY: gh_token, login_key: gh_token}\n", "E_SECRET_ENV_DUPLICATE"},
		{"both fields", "      environment_refs: [LOGIN_KEY]\n      secret_env: {LOGIN_KEY: gh_token}\n", "E_SECRET_ENV_COLLISION"},
	} {
		result := validateText(t, secretsGraph(oneSecret, secretAgent("a", c.config)))
		d := diagnosticFor(t, result, c.code)
		if result.Valid() || !strings.Contains(d.Message, `"a"`) {
			t.Errorf("%s: %+v", c.name, d)
		}
	}
}

// Until an Agent's output is checked, an agent that holds a secret feeds no
// other agent (ADR-0099 owner decision 3).
//
// roadmap: F3.8-AC3
func TestValidateAgentWithASecretFeedsNoAgent(t *testing.T) {
	text := "schema_version: 0\nid: flow\ninputs: {}\n" + oneSecret + "nodes:\n" +
		secretAgent("a", "      secret_env: {LOGIN_KEY: gh_token}\n    outputs:\n      summary: {type: string}\n") +
		secretAgent("b", "    inputs:\n      i: {type: string}\n") +
		"edges:\n  - {from: a.outputs.summary, to: b.inputs.i}\noutputs: {}\n"
	d := diagnosticFor(t, validateText(t, text), "E_SECRET_FLOWS_TO_AGENT")
	if !strings.Contains(d.Message, `"a"`) || !strings.Contains(d.Message, `"b"`) {
		t.Errorf("diagnostic = %+v", d)
	}
}
