package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentplane/internal/adapter/yamlgraph"
	"agentplane/internal/agent"
)

const agentEnvSecret = "agentenv-private-value"

// graphWithEnvironmentRefs rewrites the Claude fixture graph so its Agent node
// uses adapter and names refs in environment_refs.
func graphWithEnvironmentRefs(t *testing.T, path, adapter, refs string) string {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	line := "      task: edit\n      environment_refs: [" + refs + "]\n"
	text = bytes.Replace(text, []byte("      task: edit\n"), []byte(line), 1)
	text = bytes.Replace(text, []byte("adapter: claude"), []byte("adapter: "+adapter), 1)
	out := filepath.Join(t.TempDir(), "graph.yaml")
	if err := os.WriteFile(out, text, 0o600); err != nil {
		t.Fatal(err)
	}
	return out
}

// roadmap: F1.2b-AC8
// A set variable an Agent node's environment_refs delivers must be named by
// --redact-env, for every adapter: the run stops with a usage error that
// names the variable and never its value. An unset name delivers nothing.
func TestCLIAgentEnvironmentRefsRequireRedaction(t *testing.T) {
	path, binary := claudeFixture(t)
	t.Setenv("AP_AGENTENV_SET", agentEnvSecret)
	absentCodex := filepath.Join(t.TempDir(), "codex")
	cases := map[string][]string{
		"claude": {"--adapter", "claude", "--claude-bin", binary},
		"codex":  {"--adapter", "codex", "--codex-bin", absentCodex},
	}
	for adapter, flags := range cases {
		t.Run(adapter, func(t *testing.T) {
			args := append([]string{"run", graphWithEnvironmentRefs(t, path, adapter, "AP_AGENTENV_SET, AP_AGENTENV_UNSET")}, flags...)
			var stdout, stderr bytes.Buffer
			code := runCommand(context.Background(), args, &stdout, &stderr)
			output := stdout.String() + stderr.String()
			if code != exitUsage || !strings.Contains(output, "AP_AGENTENV_SET") || !strings.Contains(output, "--redact-env") {
				t.Fatalf("code=%d output=%s", code, output)
			}
			if strings.Contains(output, "AP_AGENTENV_UNSET") || strings.Contains(output, agentEnvSecret) {
				t.Fatalf("error names an unset variable or a value: %s", output)
			}
		})
	}
}

// roadmap: F1.2b-AC8
func TestCLIRedactedAgentEnvironmentRefsRun(t *testing.T) {
	path, binary := claudeFixture(t)
	t.Setenv("AP_AGENTENV_SET", agentEnvSecret)
	args := []string{"run", graphWithEnvironmentRefs(t, path, "claude", "AP_AGENTENV_SET"), "--adapter", "claude", "--claude-bin", binary, "--redact-env", "AP_AGENTENV_SET", "--json"}
	var stdout, stderr bytes.Buffer
	code := runCommand(context.Background(), args, &stdout, &stderr)
	assertClaudeRunSucceeded(t, code, &stdout, &stderr)
}

// Without --adapter no Agent adapter receives the environment, so the rule
// does not apply and the existing unregistered-adapter remedy is reported.
func TestCLIAgentEnvironmentRuleNeedsAnAdapter(t *testing.T) {
	path, _ := claudeFixture(t)
	t.Setenv("AP_AGENTENV_SET", agentEnvSecret)
	var stdout, stderr bytes.Buffer
	code := runCommand(context.Background(), []string{"run", graphWithEnvironmentRefs(t, path, "claude", "AP_AGENTENV_SET"), "--json"}, &stdout, &stderr)
	if code == exitUsage || !strings.Contains(stdout.String(), "--adapter claude --claude-bin") {
		t.Fatalf("code=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
}

// roadmap: F1.2b-AC8
// The shipped Claude graphs show a run command that passes --redact-env for
// every environment_refs name, so following their header does not stop at the
// ADR-0058 usage error.
func TestShippedClaudeGraphsRedactEveryEnvironmentRef(t *testing.T) {
	for _, file := range []string{"../../docs/examples/claude-agent.yaml", "../../.agents/templates/fix-issue-claude.yaml"} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		def, err := yamlgraph.Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		for id, node := range def.Nodes {
			refs, err := agent.EnvironmentRefs(node)
			if err != nil {
				t.Fatalf("%s %s: %v", file, id, err)
			}
			for _, name := range refs {
				if !strings.Contains(string(data), "--redact-env "+name) {
					t.Errorf("%s: header command does not pass --redact-env %s", file, name)
				}
			}
		}
	}
}
