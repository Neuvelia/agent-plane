package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

func agentSecretGraph(t *testing.T, adapter, variable string) string {
	t.Helper()
	text := "schema_version: 0\nid: agent-secret\ninputs: {}\nsecrets:\n  login: {secret_ref: env/TARMIND_TEST_UNSET_LOGIN}\nnodes:\n" +
		"  work:\n    type: agent\n    config: {adapter: " + adapter + ", workspace: " + testenv.AbsPath("/w") + ", task: t, secret_env: {" + variable + ": login}}\n" +
		"edges: []\noutputs: {}\n"
	path := filepath.Join(t.TempDir(), "graph.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// roadmap: F3.8-AC3
func TestGraphValidateAcceptsAgentSecretEnv(t *testing.T) {
	exit, out, _ := cli(t, "graph", "validate", agentSecretGraph(t, "claude", "ANTHROPIC_API_KEY"), "--json")
	if exit != 0 || strings.Contains(out, "E_SECRET") {
		t.Fatalf("exit=%d out=%s", exit, out)
	}
}

// The backing variable is unset: a refusal for delivery, not for an unresolved
// secret, shows that nothing was read.
//
// roadmap: F3.8-AC5
func TestRunRefusesAnAgentSecretNoAdapterAccepts(t *testing.T) {
	for _, c := range []struct{ adapter, variable string }{
		{"codex", "OPENAI_API_KEY"}, {"codex", "CODEX_API_KEY"}, {"claude", "GH_TOKEN"},
	} {
		exit, out, errOut := cli(t, "run", agentSecretGraph(t, c.adapter, c.variable), "--json")
		all := out + errOut
		if exit == 0 || !strings.Contains(all, "secret_delivery_unsupported") || strings.Contains(all, "secret_unresolved") {
			t.Errorf("%s %s: exit=%d out=%s", c.adapter, c.variable, exit, all)
		}
	}
}

// Without the adapter flags a correct graph is refused; the advice must name
// them, not only the removal of a correct setting.
func TestRunWithoutTheAdapterFlagsNamesThem(t *testing.T) {
	exit, out, errOut := cli(t, "run", agentSecretGraph(t, "claude", "ANTHROPIC_API_KEY"), "--json")
	if exit == 0 || !strings.Contains(out+errOut, "--adapter claude --claude-bin ABSOLUTE_PATH") {
		t.Fatalf("exit=%d out=%s", exit, out+errOut)
	}
}

// The names an adapter accepts are those of its row of the adapter table, and
// the Codex adapter accepts none (ADR-0099 decisions 1 and 7).
//
// roadmap: F3.8-AC5
func TestAdapterSecretNamesAgreeWithTheTable(t *testing.T) {
	probes := []string{"OPENAI_API_KEY", "CODEX_API_KEY", "GH_TOKEN", "PATH", "HOME", "LOGIN_KEY"}
	for _, row := range installedAdapters() {
		probes = append(probes, row.providerEnv...)
	}
	for _, row := range installedAdapters() {
		receiver, ok := row.adapter(testenv.AbsPath("/bin/agent")).(agent.SecretAdapter)
		if row.id == codexAdapterID && ok {
			t.Error("the Codex adapter must not accept a secret")
		}
		for _, variable := range probes {
			if ok && receiver.AcceptsSecret(variable) && !slices.Contains(row.providerEnv, variable) {
				t.Errorf("%s accepts %s, which its row does not list", row.id, variable)
			}
		}
	}
}
