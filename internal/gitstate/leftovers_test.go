package gitstate_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/gitstate"
)

func leftoverGitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	all := append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.invalid"}, args...)
	result, err := gitstate.Run(context.Background(), dir, gitstate.RunOptions{}, all...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(result.Stdout))
}

func writeFile(t *testing.T, root, name, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// leftoverRepo commits src/a.go, out.go, dir/kept and .gitignore.
func leftoverRepo(t *testing.T) (dir, head string) {
	t.Helper()
	dir = t.TempDir()
	leftoverGitRun(t, dir, "init", "-q")
	for name, content := range map[string]string{"src/a.go": "a", "out.go": "out", "dir/kept": "kept", ".gitignore": "*.log\n"} {
		writeFile(t, dir, name, content)
	}
	leftoverGitRun(t, dir, "add", ".")
	leftoverGitRun(t, dir, "commit", "-qm", "base")
	return dir, leftoverGitRun(t, dir, "rev-parse", "HEAD")
}

func differing(t *testing.T, dir string, request gitstate.LeftoverRequest) []string {
	t.Helper()
	paths, err := gitstate.Leftovers(context.Background(), dir, request)
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestLeftoversCompareWithTheBaselineCommit(t *testing.T) {
	dir, head := leftoverRepo(t)
	request := gitstate.LeftoverRequest{BaselineHead: head, Complete: true, Paths: []string{"out.go", "src/a.go", "new.go", "build.log", "dir", "dir/kept", "gone.go"}}
	if got := differing(t, dir, request); len(got) != 0 {
		t.Fatalf("clean workspace differs: %v", got)
	}
	writeFile(t, dir, "out.go", "changed")
	writeFile(t, dir, "new.go", "untracked")
	writeFile(t, dir, "build.log", "ignored")
	if err := os.Remove(filepath.Join(dir, "src", "a.go")); err != nil {
		t.Fatal(err)
	}
	want := []string{"build.log", "new.go", "out.go", "src/a.go"}
	if got := differing(t, dir, request); !reflect.DeepEqual(got, want) {
		t.Fatalf("differing = %v, want %v", got, want)
	}
	// A commit does not make a change disappear: HEAD is not the baseline.
	leftoverGitRun(t, dir, "add", "-A", "-f")
	leftoverGitRun(t, dir, "commit", "-qm", "agent")
	if got := differing(t, dir, request); !reflect.DeepEqual(got, want) {
		t.Fatalf("after a commit = %v, want %v", got, want)
	}
}

func TestLeftoversWidenAnIncompleteRecord(t *testing.T) {
	dir, head := leftoverRepo(t)
	writeFile(t, dir, "out.go", "changed")
	writeFile(t, dir, "src/a.go", "allowed change")
	writeFile(t, dir, "src/new.go", "allowed")
	writeFile(t, dir, "added.go", "untracked")
	writeFile(t, dir, "build.log", "ignored and not recorded")
	request := gitstate.LeftoverRequest{BaselineHead: head, AllowedPaths: []string{"src/", "***"}}
	want := []string{"added.go", "out.go"}
	if got := differing(t, dir, request); !reflect.DeepEqual(got, want) {
		t.Fatalf("differing = %v, want %v", got, want)
	}
	request.Complete = true
	if got := differing(t, dir, request); len(got) != 0 {
		t.Fatalf("a complete record was widened: %v", got)
	}
}

func TestLeftoversSeeTypeAndModeChanges(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no executable bit and needs a privilege for symlinks")
	}
	dir, head := leftoverRepo(t)
	if err := os.Chmod(filepath.Join(dir, "out.go"), 0o700); err != nil {
		t.Fatal(err)
	}
	elsewhere := t.TempDir()
	writeFile(t, elsewhere, "a.go", "a")
	if err := os.RemoveAll(filepath.Join(dir, "src")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(dir, "src")); err != nil {
		t.Fatal(err)
	}
	request := gitstate.LeftoverRequest{BaselineHead: head, Complete: true, Paths: []string{"out.go", "src/a.go"}}
	want := []string{"out.go", "src/a.go"}
	if got := differing(t, dir, request); !reflect.DeepEqual(got, want) {
		t.Fatalf("differing = %v, want %v", got, want)
	}
}

func TestLeftoversTakeALineEndingConversionForNoChange(t *testing.T) {
	dir, _ := leftoverRepo(t)
	leftoverGitRun(t, dir, "config", "core.autocrlf", "true")
	writeFile(t, dir, "lines.txt", "one\n")
	leftoverGitRun(t, dir, "add", "lines.txt")
	leftoverGitRun(t, dir, "commit", "-qm", "lines")
	request := gitstate.LeftoverRequest{BaselineHead: leftoverGitRun(t, dir, "rev-parse", "HEAD"), Complete: true, Paths: []string{"lines.txt"}}
	writeFile(t, dir, "lines.txt", "one\r\n")
	if got := differing(t, dir, request); len(got) != 0 {
		t.Fatalf("a converted line end differs: %v", got)
	}
	writeFile(t, dir, "lines.txt", "two\r\n")
	if got := differing(t, dir, request); !reflect.DeepEqual(got, []string{"lines.txt"}) {
		t.Fatalf("changed content = %v", got)
	}
}

func TestLeftoversRefuseWhatCannotBeCompared(t *testing.T) {
	dir, head := leftoverRepo(t)
	for name, request := range map[string]gitstate.LeftoverRequest{
		"no baseline":          {},
		"unavailable baseline": {BaselineHead: "unavailable"},
		"an option":            {BaselineHead: "--all"},
		"a missing commit":     {BaselineHead: strings.Repeat("0", 40)},
		"a parent path":        {BaselineHead: head, Complete: true, Paths: []string{"../x"}},
		"an absolute path":     {BaselineHead: head, Complete: true, Paths: []string{"/etc/hosts"}},
		"the Git directory":    {BaselineHead: head, Complete: true, Paths: []string{".git/config"}},
	} {
		if paths, err := gitstate.Leftovers(context.Background(), dir, request); err == nil {
			t.Errorf("%s: paths = %v, want an error", name, paths)
		}
	}
}

func TestObserveRetryLeftoversLeavesOutWhatItCouldNotSee(t *testing.T) {
	dir, head := leftoverRepo(t)
	writeFile(t, dir, "out.go", "changed")
	node := graph.NodeDefinition{Config: graph.NodeConfig{"workspace": dir}}
	definition := &graph.Definition{Nodes: map[string]graph.NodeDefinition{"a": node, "b": node}}
	states, err := gitstate.ObserveRetryLeftovers(context.Background(), definition, []resume.RetryLeftover{
		{NodeID: "a", BaselineHead: head, Paths: []string{"out.go"}, Complete: true},
		{NodeID: "a", BaselineHead: head, Paths: []string{"src/a.go"}, Complete: true},
		{NodeID: "b", BaselineHead: head, Paths: []string{"out.go"}, Complete: true},
		{NodeID: "b", BaselineHead: "unavailable", Complete: true},
	})
	want := map[string]resume.LeftoverState{"a": {Observed: true, Paths: []string{"out.go"}}}
	if !reflect.DeepEqual(states, want) || err == nil || !strings.Contains(err.Error(), `node "b"`) {
		t.Fatalf("states = %+v, err = %v", states, err)
	}
}

// An entry that looks outside the scope does not compare a path that another
// entry names with its own baseline.
func TestObserveRetryLeftoversKeepOneBaselinePerPath(t *testing.T) {
	dir, first := leftoverRepo(t)
	writeFile(t, dir, "out.go", "agent")
	leftoverGitRun(t, dir, "commit", "-qam", "agent")
	second := leftoverGitRun(t, dir, "rev-parse", "HEAD")
	leftoverGitRun(t, dir, "restore", "--source="+first, "--staged", "--worktree", "--", "out.go")
	definition := &graph.Definition{Nodes: map[string]graph.NodeDefinition{"a": {Config: graph.NodeConfig{"workspace": dir}}}}
	states, err := gitstate.ObserveRetryLeftovers(context.Background(), definition, []resume.RetryLeftover{
		{NodeID: "a", BaselineHead: first, Paths: []string{"out.go"}, Complete: true},
		{NodeID: "a", BaselineHead: second, Paths: []string{}, AllowedPaths: []string{"src/"}},
	})
	if err != nil || len(states["a"].Paths) != 0 {
		t.Fatalf("states = %+v, err = %v", states, err)
	}
	// HEAD still holds the change that the first baseline does not.
	if !reflect.DeepEqual(states["a"].Committed, []string{"out.go"}) {
		t.Fatalf("committed = %v", states["a"].Committed)
	}
}
