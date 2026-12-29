package gitstate_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/gitstate"
)

func recorded(head string, paths ...string) gitstate.LeftoverRequest {
	return gitstate.LeftoverRequest{BaselineHead: head, Complete: true, Paths: paths}
}

// The scope Gate compares the index too, so a staged change stays one when the
// working tree is restored or the file is deleted.
func TestLeftoversSeeWhatIsOnlyStaged(t *testing.T) {
	dir, head := leftoverRepo(t)
	writeFile(t, dir, "out.go", "forbidden")
	writeFile(t, dir, "new.go", "forbidden")
	leftoverGitRun(t, dir, "add", "out.go", "new.go")
	writeFile(t, dir, "out.go", "out")
	if err := os.Remove(filepath.Join(dir, "new.go")); err != nil {
		t.Fatal(err)
	}
	leftoverGitRun(t, dir, "rm", "-q", "--cached", "src/a.go")
	request := recorded(head, "new.go", "out.go", "src/a.go")
	if got, want := differing(t, dir, request), []string{"new.go", "out.go", "src/a.go"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("differing = %v, want %v", got, want)
	}
	leftoverGitRun(t, dir, "restore", "--source="+head, "--staged", "--worktree", "--", "out.go", "src/a.go")
	leftoverGitRun(t, dir, "rm", "-q", "--cached", "--ignore-unmatch", "--", "new.go")
	if got := differing(t, dir, request); len(got) != 0 {
		t.Fatalf("after the advised commands = %v", got)
	}
}

func TestLeftoversSeeAnUnmergedPath(t *testing.T) {
	dir, head := leftoverRepo(t)
	leftoverGitRun(t, dir, "checkout", "-q", "-b", "other")
	writeFile(t, dir, "out.go", "theirs")
	leftoverGitRun(t, dir, "commit", "-qam", "theirs")
	leftoverGitRun(t, dir, "checkout", "-q", "-b", "mine", head)
	writeFile(t, dir, "out.go", "mine")
	leftoverGitRun(t, dir, "commit", "-qam", "mine")
	// The merge stops on the conflict and leaves three stages.
	_, _ = gitstate.Run(context.Background(), dir, gitstate.RunOptions{}, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "merge", "other")
	writeFile(t, dir, "out.go", "out")
	if got := differing(t, dir, recorded(head, "out.go")); !reflect.DeepEqual(got, []string{"out.go"}) {
		t.Fatalf("differing = %v", got)
	}
}

// core.fileMode=false says the file system cannot hold the bit; it must never
// hide changed content.
func TestLeftoversHonourAFileSystemWithoutModesAndLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows compares neither the executable bit nor the type of a link")
	}
	dir, _ := leftoverRepo(t)
	if err := os.Symlink("out.go", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	leftoverGitRun(t, dir, "add", "link")
	leftoverGitRun(t, dir, "commit", "-qm", "link")
	request := recorded(leftoverGitRun(t, dir, "rev-parse", "HEAD"), "link", "out.go")
	if got := differing(t, dir, request); len(got) != 0 {
		t.Fatalf("a restored link differs: %v", got)
	}
	if err := os.Remove(filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "link", "out.go")
	if err := os.Chmod(filepath.Join(dir, "out.go"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := differing(t, dir, request); !reflect.DeepEqual(got, []string{"link", "out.go"}) {
		t.Fatalf("with modes and links = %v", got)
	}
	leftoverGitRun(t, dir, "config", "core.fileMode", "false")
	leftoverGitRun(t, dir, "config", "core.symlinks", "false")
	if got := differing(t, dir, request); len(got) != 0 {
		t.Fatalf("without modes and links = %v", got)
	}
	writeFile(t, dir, "link", "elsewhere")
	writeFile(t, dir, "out.go", "forbidden")
	if got := differing(t, dir, request); !reflect.DeepEqual(got, []string{"link", "out.go"}) {
		t.Fatalf("changed content = %v", got)
	}
}

// canaryCommand is a shell command that leaves a file when anything runs it.
func canaryCommand(t *testing.T) (command, canary string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the canary is a POSIX shell command")
	}
	canary = filepath.Join(t.TempDir(), "canary")
	return "touch '" + canary + "'; cat", canary
}

func appendFile(t *testing.T, path, text string) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(content, text...), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLeftoversRunNoFilterDriver(t *testing.T) {
	for name, driver := range map[string]string{"an empty name": "", "a named driver": "lfs"} {
		t.Run(name, func(t *testing.T) {
			dir, head := leftoverRepo(t)
			command, canary := canaryCommand(t)
			appendFile(t, filepath.Join(dir, ".git", "config"), "[filter \""+driver+"\"]\n\tclean = \""+command+"\"\n")
			appendFile(t, filepath.Join(dir, ".git", "info", "attributes"), "* filter="+driver+"\n")
			writeFile(t, dir, "out.go", "changed")
			_, err := gitstate.Leftovers(context.Background(), dir, recorded(head, "out.go"))
			if err == nil || !strings.Contains(err.Error(), `"out.go"`) || !strings.Contains(err.Error(), "git show") {
				t.Errorf("err = %v, want one naming the path and the way out", err)
			}
			if _, err := os.Stat(canary); !os.IsNotExist(err) {
				t.Fatal("the filter driver ran")
			}
		})
	}
}

// A missing baseline commit of a partial clone is not fetched: the fetch would
// use the network and run a program the repository names.
func TestLeftoversFetchNothing(t *testing.T) {
	dir, _ := leftoverRepo(t)
	command, canary := canaryCommand(t)
	leftoverGitRun(t, dir, "config", "core.repositoryformatversion", "1")
	leftoverGitRun(t, dir, "config", "extensions.partialClone", "origin")
	leftoverGitRun(t, dir, "config", "remote.origin.url", t.TempDir())
	leftoverGitRun(t, dir, "config", "remote.origin.promisor", "true")
	leftoverGitRun(t, dir, "config", "remote.origin.uploadpack", command)
	if _, err := gitstate.Leftovers(context.Background(), dir, recorded(strings.Repeat("1", 40), "out.go")); err == nil {
		t.Error("a missing baseline commit is an error")
	}
	if _, err := os.Stat(canary); !os.IsNotExist(err) {
		t.Fatal("the program of the remote ran")
	}
}

func TestLeftoversIgnoreReplacementRefs(t *testing.T) {
	dir, head := leftoverRepo(t)
	writeFile(t, dir, "out.go", "forbidden")
	leftoverGitRun(t, dir, "commit", "-qam", "agent")
	leftoverGitRun(t, dir, "replace", head, leftoverGitRun(t, dir, "rev-parse", "HEAD"))
	if got := differing(t, dir, recorded(head, "out.go")); !reflect.DeepEqual(got, []string{"out.go"}) {
		t.Fatalf("a replacement ref hid the change: %v", got)
	}
}

func TestLeftoversLookAtDeletedFilesOfAnIncompleteRecord(t *testing.T) {
	dir, head := leftoverRepo(t)
	leftoverGitRun(t, dir, "rm", "-q", "out.go")
	got := differing(t, dir, gitstate.LeftoverRequest{BaselineHead: head, AllowedPaths: []string{"src/"}})
	if !reflect.DeepEqual(got, []string{"out.go"}) {
		t.Fatalf("differing = %v", got)
	}
}

func TestLeftoversRefuseSubmodules(t *testing.T) {
	dir, head := leftoverRepo(t)
	leftoverGitRun(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+head+",sub")
	leftoverGitRun(t, dir, "commit", "-qm", "submodule")
	request := recorded(leftoverGitRun(t, dir, "rev-parse", "HEAD"), "sub")
	if paths, err := gitstate.Leftovers(context.Background(), dir, request); err == nil || !strings.Contains(err.Error(), `"sub"`) {
		t.Fatalf("paths = %v, err = %v", paths, err)
	}
}
