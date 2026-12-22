package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
)

const adaptersGolden = `{"version":1,"adapters":[` +
	`{"id":"codex","display":"Codex","bin_flag":"codex-bin","option":null,"provider_env":[]},` +
	`{"id":"claude","display":"Claude Code","bin_flag":"claude-bin","option":null,"provider_env":["ANTHROPIC_API_KEY","CLAUDE_CODE_OAUTH_TOKEN"]},` +
	`{"id":"cursor-agent","display":"Cursor CLI","bin_flag":"cursor-agent-bin","option":null,"provider_env":["CURSOR_API_KEY"]},` +
	`{"id":"gemini","display":"Gemini CLI","bin_flag":"gemini-bin","option":null,"provider_env":["GEMINI_API_KEY"]},` +
	`{"id":"grok","display":"Grok Build","bin_flag":"grok-bin","option":null,"provider_env":["XAI_API_KEY"]},` +
	`{"id":"copilot","display":"GitHub Copilot","bin_flag":"copilot-bin","option":null,"provider_env":["COPILOT_GITHUB_TOKEN","GH_TOKEN"]},` +
	`{"id":"opencode","display":"OpenCode","bin_flag":"opencode-bin","option":{"flag":"opencode-model","placeholder":"PROVIDER/MODEL"},"provider_env":[]}` +
	"]}\n"

func TestAdaptersJSONIsTheTableAsNamesOnly(t *testing.T) {
	const marker = "marker-value-never-printed"
	for _, row := range installedAdapters() {
		for _, name := range row.providerEnv {
			t.Setenv(name, marker)
		}
	}
	t.Setenv("AGENTPLANE_CODEX_BIN", marker)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	empty := t.TempDir()
	if err := os.Chdir(empty); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(cwd) })
	var out, errOut bytes.Buffer
	if code := runCommand(context.Background(), []string{"adapters", "--json"}, &out, &errOut); code != exitOK || errOut.Len() != 0 {
		t.Fatalf("exit %d stderr %q", code, &errOut)
	}
	if out.String() != adaptersGolden {
		t.Fatalf("output:\n%s\nwant:\n%s", &out, adaptersGolden)
	}
	if strings.Contains(out.String(), marker) {
		t.Fatal("an environment value reached the output")
	}
	if entries, _ := os.ReadDir(empty); len(entries) != 0 {
		t.Fatalf("the command wrote %v", entries)
	}
}

// roadmap: F1.2b-AC14
// The provider names are the ones ADR-0062 decision 2 documents, per adapter
// (the claude row as amended by ADR-0081).
func TestProviderEnvFollowsADR0062(t *testing.T) {
	want := map[string]string{
		"codex": "", "claude": "ANTHROPIC_API_KEY,CLAUDE_CODE_OAUTH_TOKEN", "cursor-agent": "CURSOR_API_KEY", "gemini": "GEMINI_API_KEY",
		"grok": "XAI_API_KEY", "copilot": "COPILOT_GITHUB_TOKEN,GH_TOKEN", "opencode": "",
	}
	table := installedAdapters()
	if len(table) != len(want) {
		t.Fatalf("table has %d rows, ADR-0062 lists %d", len(table), len(want))
	}
	for _, row := range table {
		if got := strings.Join(row.providerEnv, ","); got != want[string(row.id)] {
			t.Errorf("%s providerEnv = %q, want %q", row.id, got, want[string(row.id)])
		}
	}
}

func TestAdaptersPlainTextIsNamesOnly(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := runCommand(context.Background(), []string{"adapters"}, &out, &errOut); code != exitOK || errOut.Len() != 0 {
		t.Fatalf("exit %d stderr %q", code, &errOut)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != len(installedAdapters()) || !strings.HasPrefix(lines[1], "claude") || !strings.HasSuffix(lines[1], "Claude Code") || strings.Contains(out.String(), "API_KEY") {
		t.Fatalf("output %q", &out)
	}
}

func TestAdaptersRejectsArguments(t *testing.T) {
	for _, args := range [][]string{{"adapters", "extra"}, {"adapters", "--bogus"}} {
		var out, errOut bytes.Buffer
		if code := runCommand(context.Background(), args, &out, &errOut); code != exitUsage {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}
