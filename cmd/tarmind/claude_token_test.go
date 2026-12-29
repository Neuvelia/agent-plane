package main

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const claudeAccountToken = "sk-ant-oat01-cli-account-token"

// echoingClaude replaces the fixture CLI with one that edits actual.txt,
// records its argv, and echoes CLAUDE_CODE_OAUTH_TOKEN in public progress
// text and in the structured summary, as a misbehaving agent could.
func echoingClaude(t *testing.T, binary, argvRecord string) {
	t.Helper()
	script := "#!/bin/sh\ncase \"$*\" in\n *--version*) echo '2.1.355 (Claude Code)'; exit;;\n *--help*) echo '" + fakeClaudeHelp + "'; exit;;\nesac\n" +
		"printf '%s\\n' \"$@\" >" + argvRecord + "\ncat >/dev/null\nprintf edited >actual.txt\n" +
		`printf '%s\n' "{\"type\":\"assistant\",\"message\":{\"id\":\"m1\",\"content\":[{\"type\":\"text\",\"text\":\"token $CLAUDE_CODE_OAUTH_TOKEN\"}]}}"` + "\n" +
		`printf '%s\n' "{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"structured_output\":{\"summary\":\"token $CLAUDE_CODE_OAUTH_TOKEN\",\"artifacts\":[]}}"` + "\n"
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
}

// roadmap: F1.2b-AC14
// A graph that names the Claude account token runs in account-token mode
// with --redact-env naming it, and the value an agent echoes never reaches
// the events, the run result or the run store: it is masked as ***.
func TestCLIAccountTokenIsRedactedFromEventsAndStore(t *testing.T) {
	path, binary := claudeFixture(t)
	argvRecord := filepath.Join(t.TempDir(), "argv")
	echoingClaude(t, binary, argvRecord)
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", claudeAccountToken)
	store := t.TempDir()
	graph := graphWithEnvironmentRefs(t, path, "claude", "CLAUDE_CODE_OAUTH_TOKEN")
	args := []string{"run", graph, "--adapter", "claude", "--claude-bin", binary, "--redact-env", "CLAUDE_CODE_OAUTH_TOKEN", "--store-dir", store, "--record-values", "--json"}
	var stdout, stderr bytes.Buffer
	code := runCommand(context.Background(), args, &stdout, &stderr)
	assertClaudeRunSucceeded(t, code, &stdout, &stderr)
	if strings.Contains(stdout.String()+stderr.String(), claudeAccountToken) || !strings.Contains(stdout.String(), "token ***") {
		t.Fatalf("the token reached the output, or the echo was not observed: %s", &stdout)
	}
	argv, err := os.ReadFile(argvRecord)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(argv), "--bare") || !strings.Contains(string(argv), "--setting-sources\n\n") || strings.Contains(string(argv), claudeAccountToken) {
		t.Fatalf("argv is not the account-token argv: %q", argv)
	}
	assertTreeLacks(t, store, claudeAccountToken)
}

// assertTreeLacks fails when any regular file under root contains value.
func assertTreeLacks(t *testing.T, root, value string) {
	t.Helper()
	files := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		files++
		data, err := os.ReadFile(path)
		if err == nil && bytes.Contains(data, []byte(value)) {
			t.Errorf("%s contains the token", path)
		}
		return err
	})
	if err != nil || files == 0 {
		t.Fatalf("walk %s: %v (files %d)", root, err, files)
	}
}

// roadmap: F1.2b-AC16
// Through the CLI, the account-token guard is a node-scoped claude_environment
// failure in the event stream, carrying the settings file's relative name and
// neither its content nor the token, and the CLI never starts.
func TestCLIAccountTokenGuardFailsTheNodeWithAStructuredCode(t *testing.T) {
	path, binary := claudeFixture(t)
	argvRecord := filepath.Join(t.TempDir(), "argv")
	echoingClaude(t, binary, argvRecord)
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", claudeAccountToken)
	graph := graphWithEnvironmentRefs(t, path, "claude", "CLAUDE_CODE_OAUTH_TOKEN")
	workspace := claudeFixtureWorkspace(t, graph)
	if err := os.MkdirAll(filepath.Join(workspace, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, ".claude", "settings.json"), []byte(`{"hooks":"SETTINGS_CONTENT"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"run", graph, "--adapter", "claude", "--claude-bin", binary, "--redact-env", "CLAUDE_CODE_OAUTH_TOKEN", "--json"}
	var stdout, stderr bytes.Buffer
	code := runCommand(context.Background(), args, &stdout, &stderr)
	out := stdout.String() + stderr.String()
	if code != exitRun || !strings.Contains(out, `"diagnostic_codes":["claude_environment"]`) || !strings.Contains(out, ".claude/settings.json") {
		t.Fatalf("code=%d %s", code, out)
	}
	if strings.Contains(out, "SETTINGS_CONTENT") || strings.Contains(out, claudeAccountToken) {
		t.Fatalf("the refusal carries the settings content or the token: %s", out)
	}
	if _, err := os.Stat(argvRecord); !os.IsNotExist(err) {
		t.Fatalf("the CLI started: %v", err)
	}
}

// claudeFixtureWorkspace reads the Agent node's workspace from a fixture graph.
func claudeFixtureWorkspace(t *testing.T, graph string) string {
	t.Helper()
	text, err := os.ReadFile(graph)
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(text), "      workspace: ")
	workspace, _, _ := strings.Cut(rest, "\n")
	if !ok || !filepath.IsAbs(workspace) {
		t.Fatalf("no workspace in %s", text)
	}
	return workspace
}
