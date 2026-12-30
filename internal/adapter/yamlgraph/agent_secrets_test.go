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

// The output of an Agent that holds a secret is checked before it is accepted,
// so such an Agent may feed another one, directly or through other nodes
// (ADR-0101 owner decision 3).
//
// roadmap: F3.8-AC9
func TestValidateAgentWithASecretMayFeedAnAgent(t *testing.T) {
	holder := secretAgent("a", "      secret_env: {LOGIN_KEY: gh_token}\n    outputs:\n      summary: {type: string}\n")
	next := secretAgent("c", "    inputs:\n      i: {type: string}\n")
	shell := "  b:\n    type: shell\n    config: {command: echo}\n    inputs:\n      i: {type: string}\n    outputs:\n      stdout: {type: string}\n"
	for name, text := range map[string]string{
		"direct":          flowGraph(holder+next, flowEdges("a.outputs.summary>c")),
		"through a shell": flowGraph(holder+shell+next, flowEdges("a.outputs.summary>b", "b.outputs.stdout>c")),
	} {
		if result := validateText(t, text); !result.Valid() {
			t.Errorf("%s: %+v", name, result.Diagnostics)
		}
	}
}

// A Shell output is not checked: a Shell node that holds a secret feeds no
// Agent, also when the path runs through an Agent that holds one.
//
// roadmap: F3.8-AC9
func TestValidateShellWithASecretFeedsNoAgentThroughAnAgent(t *testing.T) {
	shell := "  a:\n    type: shell\n    config:\n      command: echo\n      secret_env: {TOKEN: gh_token}\n    outputs:\n      stdout: {type: string}\n"
	middle := secretAgent("b", "      secret_env: {LOGIN_KEY: gh_token}\n    inputs:\n      i: {type: string}\n    outputs:\n      summary: {type: string}\n")
	last := secretAgent("c", "    inputs:\n      i: {type: string}\n")
	result := validateText(t, flowGraph(shell+middle+last, flowEdges("a.outputs.stdout>b", "b.outputs.summary>c")))
	var found []string
	for _, d := range result.Diagnostics {
		if d.Code == "E_SECRET_FLOWS_TO_AGENT" {
			found = append(found, d.Message)
		}
	}
	if len(found) != 2 || strings.Contains(strings.Join(found, ""), `output of node "b"`) {
		t.Fatalf("want one error for each Agent reached from the Shell node, got %q", found)
	}
}

// flowEdges writes one edge per "node.outputs.port>consumer", each into the
// consumer's input i.
func flowEdges(edges ...string) string {
	var text strings.Builder
	for _, edge := range edges {
		from, to, _ := strings.Cut(edge, ">")
		text.WriteString("  - {from: " + from + ", to: " + to + ".inputs.i}\n")
	}
	return text.String()
}
