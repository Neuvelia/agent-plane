package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/opencode"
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

// The names an adapter accepts are exactly those of its row of the adapter
// table, the Codex adapter accepts none (ADR-0101 decisions 1 and 7), and
// OpenCode, whose row lists none, follows the provider of its model.
//
// roadmap: F3.8-AC5
func TestAdapterSecretNamesAgreeWithTheTable(t *testing.T) {
	probes := slices.Clone(nonLoginNames)
	for _, row := range installedAdapters() {
		probes = append(probes, row.providerEnv...)
	}
	slices.Sort(probes)
	probes = slices.Compact(probes)
	for _, row := range installedAdapters() {
		receiver, ok := row.adapter(testenv.AbsPath("/bin/agent")).(agent.SecretAdapter)
		if ok == (row.id == codexAdapterID) {
			t.Fatalf("%s: takes secrets = %t", row.id, ok)
		}
		if !ok || row.id == opencodeAdapterID {
			continue
		}
		accepted := slices.DeleteFunc(slices.Clone(probes), func(name string) bool { return !receiver.AcceptsSecret(name) })
		if want := slices.Sorted(slices.Values(row.providerEnv)); !slices.Equal(accepted, want) {
			t.Errorf("%s accepts %v, its row lists %v", row.id, accepted, want)
		}
	}
}

// OpenCode takes another agent program's login name only when that name is the
// documented key of the model's provider.
//
// roadmap: F3.8-AC5
func TestOpenCodeTakesAnotherProgramsLoginOnlyForItsOwnProvider(t *testing.T) {
	var logins []string
	for _, row := range installedAdapters() {
		logins = append(logins, row.providerEnv...)
	}
	for model, want := range map[string][]string{
		"anthropic/m": {"ANTHROPIC_API_KEY"}, "google/m": {"GEMINI_API_KEY"}, "xai/m": {"XAI_API_KEY"},
		"openai/m": nil, "openrouter/v/m": nil, "github-copilot/m": nil, "cursor/m": nil, "gemini/m": nil,
		"copilot/m": nil, "grok/m": nil, "claude/m": nil, "": nil,
	} {
		receiver := opencode.Adapter{Model: model}
		accepted := slices.DeleteFunc(slices.Clone(logins), func(name string) bool { return !receiver.AcceptsSecret(name) })
		if !slices.Equal(accepted, want) {
			t.Errorf("model %q accepts the logins %v, want %v", model, accepted, want)
		}
	}
}

// nonLoginNames are variables no adapter takes from secret_env: they change
// what a program loads, where it connects or where it keeps its state, or are
// a login of a program without one here.
var nonLoginNames = []string{
	"PATH", "HOME", "LOGIN_KEY", "LD_PRELOAD", "DYLD_INSERT_LIBRARIES", "NODE_OPTIONS", "HTTPS_PROXY",
	"SSL_CERT_FILE", "XDG_CONFIG_HOME", "ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CONFIG_DIR",
	"CURSOR_CONFIG_DIR", "GEMINI_CLI_HOME", "GEMINI_CLI_SYSTEM_SETTINGS_PATH", "GOOGLE_API_KEY_FILE",
	"GOOGLE_GEMINI_BASE_URL", "GROK_HOME", "GROK_CLAUDE_HOOKS_ENABLED", "COPILOT_HOME", "COPILOT_ALLOW_ALL",
	"GITHUB_TOKEN", "OPENCODE_CONFIG", "CODEX_HOME", "CODEX_ACCESS_TOKEN", "gemini_api_key", "gh_token",
}

// Each adapter refuses a variable that is not its login before anything is read.
//
// roadmap: F3.8-AC5
func TestRunRefusesAnAgentVariableThatIsNotTheLogin(t *testing.T) {
	for adapter, variables := range map[string][]string{
		"cursor-agent": {"CURSOR_CONFIG_DIR", "OPENAI_API_KEY"},
		"gemini":       {"GOOGLE_GEMINI_BASE_URL", "XAI_API_KEY"},
		"grok":         {"GROK_HOME", "GEMINI_API_KEY"},
		"copilot":      {"COPILOT_ALLOW_ALL", "GITHUB_TOKEN"},
		"opencode":     {"OPENCODE_API_KEY", "ANTHROPIC_BASE_URL", "NODE_OPTIONS", "OPENAI_API_KEY", "GEMINI_API_KEY", "TAVILY_API_KEY"},
	} {
		for _, variable := range variables {
			args := []string{"run", agentSecretGraph(t, adapter, variable), "--json", "--adapter", adapter, "--" + adapter + "-bin", testenv.AbsPath("/bin/agent")}
			if adapter == "opencode" {
				args = append(args, "--opencode-model", "anthropic/model")
			}
			exit, out, errOut := cli(t, args...)
			all := out + errOut
			if exit == 0 || !strings.Contains(all, "secret_delivery_unsupported") || strings.Contains(all, "secret_unresolved") {
				t.Errorf("%s %s: exit=%d out=%s", adapter, variable, exit, all)
			}
		}
	}
}
