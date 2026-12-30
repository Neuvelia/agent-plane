//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// workspaceModes are the two places an Agent can write: the workspace itself
// and, with isolation, its own worktree.
var workspaceModes = map[string]struct {
	config string
	looped bool
}{"shared workspace": {"", false}, "worktree": {"      isolation: worktree\n", true}}

func requireFinding(t *testing.T, shown string) {
	t.Helper()
	for _, want := range []string{`"reason":"secret_found_in_workspace"`, `"path":"out/file"`, `"secret_name":"login"`, `"type":"policy_violation"`, `"reason":"secret_in_workspace"`} {
		if !strings.Contains(shown, want) {
			t.Fatalf("no %s: %s", want, shown)
		}
	}
}

// roadmap: F3.8-AC8
func TestAKeyInAFileOfAnAgentIsRecordedInAudit(t *testing.T) {
	for name, mode := range workspaceModes {
		t.Run(name, func(t *testing.T) {
			exit, shown, records := chainRun(t, "KEEP", mode.config, mode.looped)
			requireFinding(t, shown)
			if _, err := os.Stat(filepath.Join(records, "NEXT")); exit != 0 || err != nil || !strings.Contains(shown, `"outcome":"recorded"`) {
				t.Fatalf("audit changed the outcome: exit=%d (%v): %s", exit, err, shown)
			}
			if got := strings.Contains(shown, `"type":"workspace_integrated"`); got != mode.looped {
				t.Errorf("integrated=%v, want %v", got, mode.looped)
			}
			requireNoLogin(t, "the CLI output or the store", shown)
		})
	}
}

// roadmap: F3.8-AC8
func TestAKeyInAFileOfAnAgentBlocksItInEnforce(t *testing.T) {
	for name, mode := range workspaceModes {
		t.Run(name, func(t *testing.T) {
			exit, shown, records := chainRun(t, "KEEP", mode.config+"      policy: {network: on}\n", mode.looped, "--policy-mode", "enforce")
			requireFinding(t, shown)
			if exit != exitRun || !strings.Contains(shown, `"outcome":"blocked"`) || !strings.Contains(shown, `"failure_kind":"policy_blocked"`) {
				t.Fatalf("exit=%d, output: %s", exit, shown)
			}
			if _, err := os.Stat(filepath.Join(records, "NEXT")); !os.IsNotExist(err) || strings.Contains(shown, `"type":"workspace_integrated"`) {
				t.Errorf("the blocked work went on (%v): %s", err, shown)
			}
			requireNoLogin(t, "the CLI output or the store", shown)
		})
	}
}

// roadmap: F3.8-AC8
func TestEnforceRefusesAnAgentKeyWithoutADeclaredNetwork(t *testing.T) {
	for name, mode := range workspaceModes {
		t.Run(name, func(t *testing.T) {
			exit, shown, records := chainRun(t, "KEEP", mode.config, mode.looped, "--policy-mode", "enforce")
			started, err := os.ReadDir(records)
			if exit != exitGraph || !strings.Contains(shown, "policy_secret_network_undeclared") || err != nil || len(started) != 0 {
				t.Fatalf("exit=%d, started=%d (%v): %s", exit, len(started), err, shown)
			}
		})
	}
}
