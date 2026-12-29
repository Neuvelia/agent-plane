package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
)

const okResult = `printf '{"summary":"ok","artifacts":[]}' >"$result"` + "\n"

// roadmap: F1.2-AC1
// A change to a Git control file fails the run, whatever the run's own outcome.
func TestGitControlFileChangeFailsTheRun(t *testing.T) {
	for name, tail := range map[string]string{"success": okResult, "nonzero exit": "exit 1\n", "missing result": ""} {
		t.Run(name, func(t *testing.T) {
			a := Adapter{Workspaces: testWorkspaces{}, Binary: fake(t, "printf x >.git/hooks/pre-commit\n"+tail)}
			out, err := a.Execute(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "t"})
			requireKind(t, err, "codex_git")
			if out.Summary != "" || out.ChangedFiles != nil {
				t.Fatalf("output accepted: %+v", out)
			}
		})
	}
}

// Without a guard the adapter does not start the CLI.
func TestMissingGitGuardFailsClosed(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "started")
	t.Setenv("CHILD_MARKER", marker)
	a := Adapter{Binary: fake(t, `: >"$CHILD_MARKER"`+"\n"+okResult)}
	_, err := a.Execute(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "t", EnvironmentRefs: []string{"CHILD_MARKER"}})
	requireKind(t, err, "codex_workspace")
	if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("the child started: %v", statErr)
	}
}

// recordedArguments runs a fake whose `exec --help` prints help and returns the
// argv of the invocation.
func recordedArguments(t *testing.T, help string) []string {
	t.Helper()
	records := t.TempDir()
	t.Setenv("RECORD_DIR", records)
	binary := fake(t, okResult)
	script, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(script), "echo '"+helpFlags+"'", "echo '"+help+"'", 1)
	changed = strings.Replace(changed, "while [ $#", "printf '%s\\000' \"$@\" >\"$RECORD_DIR/argv\"\nwhile [ $#", 1)
	if err := os.WriteFile(binary, []byte(changed), 0o700); err != nil {
		t.Fatal(err)
	}
	a := Adapter{Workspaces: testWorkspaces{}, Binary: binary}
	if _, err := a.Execute(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "t", EnvironmentRefs: []string{"RECORD_DIR"}}); err != nil {
		t.Fatal(err)
	}
	argv, err := os.ReadFile(filepath.Join(records, "argv"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(argv), "\x00"), "\x00")
}

// roadmap: F1.2-AC1
// Execpolicy rule files are not loaded when the CLI lists the flag for it; a
// CLI that does not list it still runs, without the flag.
func TestIgnoreRulesIsPassedWhenListed(t *testing.T) {
	for name, tc := range map[string]struct {
		help string
		want bool
	}{"listed": {helpFlags + " --ignore-rules", true}, "not listed": {helpFlags, false}} {
		t.Run(name, func(t *testing.T) {
			argv := recordedArguments(t, tc.help)
			if got := slices.Contains(argv, "--ignore-rules"); got != tc.want {
				t.Fatalf("argv=%q, want --ignore-rules %v", argv, tc.want)
			}
		})
	}
}

func requireKind(t *testing.T, err error, kind string) {
	t.Helper()
	var typed *agent.ExecutionError
	if !errors.As(err, &typed) || typed.DiagnosticCode() != kind {
		t.Fatalf("error=%v, want kind %s", err, kind)
	}
}
