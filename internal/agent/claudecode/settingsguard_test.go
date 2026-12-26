package claudecode

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentplane/internal/agent"
)

// settingsMarker is file content that must never reach an error.
const settingsMarker = `{"hooks":"PRIVATE_SETTINGS_CONTENT"}`

// startMarkingFake is a fake CLI that touches RECORD_DIR/started, so a test
// can prove the child never ran, then runs body and reports a result.
func startMarkingFake(t *testing.T, records, body string) string {
	t.Helper()
	t.Setenv("RECORD_DIR", records)
	return fake(t, `: >>"$RECORD_DIR/started"`+"\n"+body+emit(recResult))
}

func requireNotStarted(t *testing.T, records string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(records, "started")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the child started: %v", err)
	}
}

func tokenInput(workspace string) agent.AgentExecutionInput {
	return agent.AgentExecutionInput{Workspace: workspace, Task: "t", EnvironmentRefs: []string{"RECORD_DIR", accountTokenName}}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// requireSettingsRefusal checks the typed claude_environment refusal names
// rel, suggests no other credential mode, and carries no content or token.
func requireSettingsRefusal(t *testing.T, err error, rel string) {
	t.Helper()
	requireKind(t, err, "claude_environment")
	msg := err.Error()
	if !strings.Contains(msg, "contains "+rel+",") || strings.Contains(msg, apiKeyName) || strings.Contains(msg, tokenValue) {
		t.Fatalf("refusal does not name %s, suggests a mode, or carries a value: %v", rel, err)
	}
}

// roadmap: F1.2b-AC16
// In account-token mode a workspace with a project settings source, or any
// entry under its name, is refused before the child starts: Lstat semantics,
// so a symlinked .claude and a non-regular settings entry refuse too.
func TestAccountTokenModeRefusesProjectSettings(t *testing.T) {
	cases := map[string]struct {
		rel   string
		setup func(t *testing.T, workspace string)
	}{
		"settings.json": {".claude/settings.json", func(t *testing.T, w string) {
			writeFile(t, filepath.Join(w, ".claude", "settings.json"), settingsMarker)
		}},
		"settings.local.json": {".claude/settings.local.json", func(t *testing.T, w string) {
			writeFile(t, filepath.Join(w, ".claude", "settings.local.json"), settingsMarker)
		}},
		"settings.json is a directory": {".claude/settings.json", func(t *testing.T, w string) {
			if err := os.MkdirAll(filepath.Join(w, ".claude", "settings.json"), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		"settings.json is a dangling symlink": {".claude/settings.json", func(t *testing.T, w string) {
			writeFile(t, filepath.Join(w, ".claude", "keep"), "")
			if err := os.Symlink(filepath.Join(t.TempDir(), "absent"), filepath.Join(w, ".claude", "settings.json")); err != nil {
				t.Fatal(err)
			}
		}},
		"symlinked .claude": {".claude", func(t *testing.T, w string) {
			if err := os.Symlink(t.TempDir(), filepath.Join(w, ".claude")); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			records := t.TempDir()
			script := startMarkingFake(t, records, "")
			t.Setenv(accountTokenName, tokenValue)
			workspace := repo(t)
			tc.setup(t, workspace)
			_, err := Adapter{Workspaces: testWorkspaces{}, Binary: script}.Execute(context.Background(), tokenInput(workspace))
			requireSettingsRefusal(t, err, tc.rel)
			requireNotStarted(t, records)
		})
	}
}

// roadmap: F1.2b-AC16
// The guard inspects the directory the CLI runs in: with isolation: worktree
// that is the linked worktree, so settings committed to the repository refuse
// there, and settings left only in the source checkout do not.
func TestAccountTokenGuardChecksTheLinkedWorktree(t *testing.T) {
	records := t.TempDir()
	script := startMarkingFake(t, records, "")
	t.Setenv(accountTokenName, tokenValue)
	main := repo(t)
	writeFile(t, filepath.Join(main, ".claude", "settings.json"), settingsMarker)
	gitTest(t, main, "add", ".claude/settings.json")
	gitTest(t, main, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "settings")
	committed := filepath.Join(t.TempDir(), "committed")
	gitTest(t, main, "worktree", "add", "-q", "-b", "committed", committed)
	_, err := Adapter{Workspaces: testWorkspaces{}, Binary: script}.Execute(context.Background(), tokenInput(committed))
	requireSettingsRefusal(t, err, ".claude/settings.json")
	requireNotStarted(t, records)

	clean := filepath.Join(t.TempDir(), "clean")
	gitTest(t, main, "worktree", "add", "-q", "-b", "clean", clean, "HEAD~1")
	if _, err := (Adapter{Workspaces: testWorkspaces{}, Binary: script}).Execute(context.Background(), tokenInput(clean)); err != nil {
		t.Fatalf("a worktree without settings was refused for its source checkout: %v", err)
	}
}

// roadmap: F1.2b-AC16
// Every attempt is a new Execute in the same directory, and the guard runs on
// each: a settings file the agent writes in attempt 1 refuses attempt 2.
func TestAccountTokenGuardRefusesSettingsWrittenByAnEarlierAttempt(t *testing.T) {
	records := t.TempDir()
	script := startMarkingFake(t, records, "mkdir -p .claude && printf x >.claude/settings.local.json\n")
	t.Setenv(accountTokenName, tokenValue)
	workspace := repo(t)
	adapter := Adapter{Workspaces: testWorkspaces{}, Binary: script}
	if _, err := adapter.Execute(context.Background(), tokenInput(workspace)); err != nil {
		t.Fatalf("attempt 1: %v", err)
	}
	if err := os.Remove(filepath.Join(records, "started")); err != nil {
		t.Fatal(err)
	}
	_, err := adapter.Execute(context.Background(), tokenInput(workspace))
	requireSettingsRefusal(t, err, ".claude/settings.local.json")
	requireNotStarted(t, records)
}

// roadmap: F1.2b-AC16
// A named account token that is set but empty or blank is refused before the
// child starts, naming the variable only.
func TestEmptyAccountTokenIsRefused(t *testing.T) {
	for name, value := range map[string]string{"empty": "", "blank": " \t\n"} {
		t.Run(name, func(t *testing.T) {
			records := t.TempDir()
			script := startMarkingFake(t, records, "")
			t.Setenv(accountTokenName, value)
			_, err := Adapter{Workspaces: testWorkspaces{}, Binary: script}.Execute(context.Background(), tokenInput(repo(t)))
			requireKind(t, err, "claude_environment")
			if !strings.Contains(err.Error(), accountTokenName+" is set but empty") {
				t.Fatalf("refusal does not name the variable: %v", err)
			}
			requireNotStarted(t, records)
		})
	}
}

// roadmap: F1.2b-AC16
// Token mode in a workspace without settings runs; a regular file named
// .claude holds no settings and does not refuse.
func TestAccountTokenModeRunsInACleanWorkspace(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T, w string){
		"no .claude":               func(*testing.T, string) {},
		".claude without settings": func(t *testing.T, w string) { writeFile(t, filepath.Join(w, ".claude", "agents.md"), "x") },
		".claude is a file":        func(t *testing.T, w string) { writeFile(t, filepath.Join(w, ".claude"), "x") },
	} {
		t.Run(name, func(t *testing.T) {
			records := t.TempDir()
			script := startMarkingFake(t, records, "")
			t.Setenv(accountTokenName, tokenValue)
			workspace := repo(t)
			setup(t, workspace)
			if _, err := (Adapter{Workspaces: testWorkspaces{}, Binary: script}).Execute(context.Background(), tokenInput(workspace)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// roadmap: F1.2b-AC16
// The project settings rule holds in API-key mode too, whether the key is
// named or no credential is: the child never starts.
func TestAPIKeyModeRefusesProjectSettings(t *testing.T) {
	for name, refs := range map[string][]string{"api key": {"RECORD_DIR", apiKeyName}, "no credential": {"RECORD_DIR"}} {
		for _, file := range []string{"settings.json", "settings.local.json"} {
			t.Run(name+" "+file, func(t *testing.T) {
				records := t.TempDir()
				script := startMarkingFake(t, records, "")
				t.Setenv(apiKeyName, "api-key-value")
				workspace := repo(t)
				writeFile(t, filepath.Join(workspace, ".claude", file), settingsMarker)
				in := agent.AgentExecutionInput{Workspace: workspace, Task: "t", EnvironmentRefs: refs}
				_, err := Adapter{Workspaces: testWorkspaces{}, Binary: script}.Execute(context.Background(), in)
				requireSettingsRefusal(t, err, ".claude/"+file)
				requireNotStarted(t, records)
			})
		}
	}
}
