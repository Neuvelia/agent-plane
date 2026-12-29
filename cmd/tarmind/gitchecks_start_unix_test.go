//go:build darwin || linux

package main

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The checks of a run start and of a resume. With a client that is gone and a
// short --cancel-grace the runs are given up before a hung Git ends by itself,
// so that Git needs the bound of requests (F3.4, #555).

// newHungGitAt is the real Git until arm is called; from then on a command
// whose arguments match pattern (of a shell `case`) hangs.
func newHungGitAt(t *testing.T, pattern string) (git *hungGit, arm func()) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	armed := filepath.Join(dir, "armed")
	git = newHungCLIAt(t, dir, "[ -e "+armed+" ] || exec "+real+" \"$@\"\ncase \"$*\" in\n"+pattern+") ;;\n*) exec "+real+" \"$@\" ;;\nesac\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return git, func() { writeText(t, armed, "") }
}

// postThenLeave sends a request and returns how its client gives it up.
func (s *servedAPI) postThenLeave(t *testing.T, path, body string) (leave func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	left := make(chan struct{})
	go func() {
		defer close(left)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	return func() {
		cancel()
		<-left
	}
}

const (
	anyGit = `*`
	// gitVersion is asked only by the isolation preflight, not by the checks
	// before it.
	gitVersion = `*"--version"`
	// guardHead is the first command of the source guard that preflight has not
	// run before.
	guardHead = `*"rev-parse --verify HEAD"`
)

// roadmap: F3.4-AC1
func TestStoppingServeLeavesNoGitProcessOfARunPreflight(t *testing.T) {
	for name, c := range map[string]struct {
		pattern string
		graph   func(*testing.T) string
	}{
		"policy folders":      {anyGit, func(t *testing.T) string { return foldersGraph(t, 1) }},
		"isolation":           {gitVersion, func(t *testing.T) string { return newIsolatedRun(t).graph }},
		"isolation, guarding": {guardHead, func(t *testing.T) string { return newIsolatedRun(t).graph }},
	} {
		t.Run(name, func(t *testing.T) {
			graph := c.graph(t)
			git, arm := newHungGitAt(t, c.pattern)
			arm()
			s := startServe(t, "--cancel-grace", "500ms", "--worktree-root", filepath.Join(canonicalDir(t), "worktrees"))
			leave := s.postThenLeave(t, "/runs", `{"graph_path":`+quote(graph)+`}`)
			git.awaitStarts(1)
			leave()
			git.stopAndCheck(s)
		})
	}
}

// roadmap: F3.4-AC1
func TestStoppingServeLeavesNoGitProcessOfTheAgentChecksOfARunStart(t *testing.T) {
	repo := wsRepo(t, "hung-start")
	git, arm := newHungGitAt(t, anyGit)
	s := startServe(t, "--codex-bin", "/usr/bin/true", "--cancel-grace", "1ms")
	s.register(t, repo)
	arm()
	leave := s.postThenLeave(t, "/runs", `{"graph_path":`+quote(agentGraph(t, false, "a", repo))+`}`)
	git.awaitStarts(1)
	leave()
	git.stopAndCheck(s)
}

// roadmap: F3.4-AC1
func TestStoppingServeLeavesNoGitProcessOfAResume(t *testing.T) {
	for name, pattern := range map[string]string{"checks": anyGit, "isolation preflight": gitVersion} {
		t.Run(name, func(t *testing.T) {
			f := newIsolatedRun(t)
			id := crashedIsolatedServe(t, f)
			git, arm := newHungGitAt(t, pattern)
			arm()
			s := serveStore(t, f.store(), "--cancel-grace", "1ms")
			leave := s.postThenLeave(t, "/runs/"+id+"/resume", `{"retry":["a"]}`)
			git.awaitStarts(1)
			leave()
			git.stopAndCheck(s)
		})
	}
}
