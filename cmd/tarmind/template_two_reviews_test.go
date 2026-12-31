package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph/edit"
)

// meetingAgent writes a fake installed Codex that finishes only once the other
// reviewer has started too: each call leaves a mark named after its task and
// waits, for a bounded time, for the other mark.
func meetingAgent(t *testing.T) string {
	t.Helper()
	marks := t.TempDir()
	script := fmt.Sprintf(`#!/bin/sh
case "$*" in
 *--version*) echo 'codex-cli 0.163.0-alpha.10.2';exit;;
 *--help*) echo '--no-daemon --ask-for-approval --sandbox --ignore-user-config --ephemeral --json --color --cd --output-schema --output-last-message';exit;;
esac
while [ $# -gt 0 ];do case "$1" in --output-last-message) shift;result=$1;; esac;shift;done
prompt=$(cat)
case "$prompt" in *"likely bugs"*) me=bugs;other=clarity;; *) me=clarity;other=bugs;; esac
: >%[1]q/$me
tries=0
while [ ! -e %[1]q/$other ];do
 tries=$((tries+1)); [ $tries -gt 200 ] && exit 7
 /bin/sleep 0.05
done
printf '{"summary":"%%s","artifacts":[]}' "$me" >"$result"
`, marks)
	binary := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return binary
}

// The template "Two AI reviews at once" keeps its word: filled as "New graph"
// fills it, with one repository for both, its two agents overlap.
// roadmap: F2.12-AC8
func TestTwoReviewsTemplateRunsBothAgentsAtTheSameTime(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("worktree isolation supports Linux and macOS only")
	}
	source, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolationGit(t, source, "init", "-q")
	isolationGit(t, source, "commit", "-q", "--allow-empty", "-m", "base")
	file := filepath.Join(t.TempDir(), "graph.yaml")
	for _, tpl := range loadTemplates(t) {
		if tpl.entry.ID != "two-reviews" {
			continue
		}
		ops := append(fillOps(tpl.entry, "workspace", jsonValue(t, source)), fillOps(tpl.entry, "adapter", jsonValue(t, "codex"))...)
		res, err := edit.Apply(draftOf(tpl), ops)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, res.Text, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	code, stdout, stderr := invoke(t, context.Background(), "run", file, "--adapter", "codex", "--codex-bin", meetingAgent(t),
		"--worktree-root", filepath.Join(t.TempDir(), "worktrees"), "--approve", "confirm_start", "--approve", "read_reports", "--json")
	var out struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil || code != 0 || out.Status != "succeeded" {
		t.Fatalf("exit %d, status %q (%v): %s\n%s", code, out.Status, err, stderr, stdout)
	}
}
