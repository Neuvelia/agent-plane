//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/cleanup"
	"github.com/Neuvelia/tarmind/internal/store"
)

// unchanged is a finished run whose one worktree holds only the base commit:
// the script changes nothing, so the unit is not accepted and has no ref.
func (f cleanupFixture) unchanged(t *testing.T) (runID, path string) {
	t.Helper()
	runID = f.run(t, f.source, map[string]string{"a": "true"})
	listed, _ := f.report(t)
	a := worktreeOf(t, listed, "a")
	wantItem(t, a, cleanup.Removable, cleanup.Unchanged)
	return runID, a.Path
}

// finishedA is a finished run with the accepted unit a.
func (f cleanupFixture) finishedA(t *testing.T) (a, integrated cliWorktreeItem) {
	t.Helper()
	f.run(t, f.source, map[string]string{"a": "echo a >made.txt"})
	listed, _ := f.report(t)
	return worktreeOf(t, listed, "a"), refEnding(t, listed, "/integrated")
}

// Git leaves every entry named .git, and what is below it, out of its listings.
//
// roadmap: F3.1-AC5, F3.1-AC6
func TestWorktreesKeepsWhatItCannotInspectAlsoWithTheFlag(t *testing.T) {
	cases := map[string]func(t *testing.T, f cleanupFixture, path string) (left string){
		"a directory named .git": func(t *testing.T, _ cleanupFixture, path string) string {
			writeText(t, filepath.Join(path, "n", ".git", "secret.txt"), "secret\n")
			return filepath.Join(path, "n", ".git", "secret.txt")
		},
		"a file named .git": func(t *testing.T, _ cleanupFixture, path string) string {
			writeText(t, filepath.Join(path, "n", ".git"), "notes\n")
			return filepath.Join(path, "n", ".git")
		},
		"a repository without HEAD": func(t *testing.T, f cleanupFixture, path string) string {
			f.initRepository(t, filepath.Join(path, "n"))
			must(t, os.Remove(filepath.Join(path, "n", ".git", "HEAD")))
			return filepath.Join(path, "n", ".git", "objects")
		},
		"a user's worktree in an ignored directory": func(t *testing.T, f cleanupFixture, path string) string {
			isolationGit(t, f.source, "worktree", "add", "-q", "-b", "mine", filepath.Join(path, "x.log"))
			writeText(t, filepath.Join(path, "x.log", "draft.txt"), "draft\n")
			return filepath.Join(path, "x.log", "draft.txt")
		},
		"a repository in an ignored directory": func(t *testing.T, f cleanupFixture, path string) string {
			f.initRepository(t, filepath.Join(path, "x.log"))
			return filepath.Join(path, "x.log", ".git", "objects")
		},
		"a directory that cannot be read": func(t *testing.T, _ cleanupFixture, path string) string {
			if os.Geteuid() == 0 {
				t.Skip("root reads every directory")
			}
			closed := filepath.Join(path, "closed")
			writeText(t, filepath.Join(closed, "file"), "x\n")
			must(t, os.Chmod(closed, 0))
			t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
			return closed
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f := newCleanupFixture(t)
			a, _ := f.finishedA(t)
			left := change(t, f, a.Path)
			for range 2 { // nothing was touched, so the next call says the same
				report := f.removeEverything(t)
				wantItem(t, worktreeOf(t, report, "a"), cleanup.Kept, cleanup.NotInspectable)
				mustExist(t, left)
				mustExist(t, filepath.Join(a.Path, "made.txt"))
				mustExist(t, filepath.Join(a.Path, ".git"))
			}
		})
	}
}

// A link is content of its own: what it leads to is not walked.
//
// roadmap: F3.1-AC5
func TestWorktreesDoesNotFollowALink(t *testing.T) {
	t.Parallel()
	f := newCleanupFixture(t)
	a, _ := f.finishedA(t)
	outside, precious := outsideFile(t)
	f.initRepository(t, filepath.Join(outside, "n"))
	must(t, os.Symlink(outside, filepath.Join(a.Path, "link")))
	report, _ := f.report(t)
	wantItem(t, worktreeOf(t, report, "a"), cleanup.Unintegrated, cleanup.Uncommitted)
	f.removeEverything(t)
	mustBeGone(t, a.Path)
	mustExist(t, precious)
}

// roadmap: F3.1-AC5
func TestWorktreesTreatsAFIFOAsContent(t *testing.T) {
	f := newCleanupFixture(t)
	a, _ := f.finishedA(t)
	must(t, syscall.Mkfifo(filepath.Join(a.Path, "pipe"), 0o600))
	report, code := f.report(t, "--remove")
	if code != exitOK {
		t.Fatalf("exit %d %+v", code, report.Items)
	}
	wantItem(t, worktreeOf(t, report, "a"), cleanup.Unintegrated, cleanup.Uncommitted)
	mustExist(t, a.Path)
}

// The repository's settings do not decide what the inspection sees.
//
// roadmap: F3.1-AC5
func TestWorktreesSeesChangesThatARepositorySettingWouldHide(t *testing.T) {
	cases := map[string]struct {
		setting string
		change  func(t *testing.T, path string)
	}{
		"ignoreCase": {"core.ignoreCase=true", func(t *testing.T, path string) {
			writeText(t, filepath.Join(path, "BASE.txt"), "precious\n")
		}},
		"fileMode": {"core.fileMode=false", func(t *testing.T, path string) {
			must(t, os.Chmod(filepath.Join(path, "base.txt"), 0o700))
		}},
		"autocrlf": {"core.autocrlf=true", func(t *testing.T, path string) {
			writeText(t, filepath.Join(path, "base.txt"), "base\r\nmore\r\n")
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newCleanupFixture(t)
			a, _ := f.finishedA(t)
			key, value, _ := strings.Cut(tc.setting, "=")
			isolationGit(t, f.source, "config", key, value)
			tc.change(t, a.Path)
			report, _ := f.report(t)
			wantItem(t, worktreeOf(t, report, "a"), cleanup.Unintegrated, cleanup.Uncommitted)
		})
	}
}

// An untouched worktree is the checkout that the repository's settings for line
// endings and links wrote, not a change.
//
// roadmap: F3.1-AC5
func TestWorktreesRemovesAnUntouchedCheckoutOfAnySettings(t *testing.T) {
	t.Parallel()
	for setting, checkedOut := range map[string]string{"core.autocrlf=true": "base\r\n", "core.eol=crlf": "base\r\n", "core.symlinks=false": "base\n"} {
		t.Run(setting, func(t *testing.T) {
			f := newCleanupFixture(t)
			must(t, os.Symlink("base.txt", filepath.Join(f.source, "link")))
			if setting == "core.eol=crlf" {
				writeText(t, filepath.Join(f.source, ".gitattributes"), "base.txt text\n")
			}
			isolationGit(t, f.source, "add", "--all")
			isolationGit(t, f.source, "commit", "-q", "-m", "link")
			key, value, _ := strings.Cut(setting, "=")
			isolationGit(t, f.source, "config", key, value)
			_, path := f.unchanged(t)
			got, err := os.ReadFile(filepath.Join(path, "base.txt"))
			must(t, err)
			if string(got) != checkedOut {
				t.Fatalf("checked out %q, so the case shows nothing", got)
			}
			f.report(t, "--remove")
			mustBeGone(t, path)
		})
	}
}

// Listing runs no program that the repository's configuration names.
//
// roadmap: F3.1-AC3
func TestWorktreesListingRunsNoConfiguredProgram(t *testing.T) {
	f := newCleanupFixture(t)
	_, path := f.unchanged(t)
	scripts := t.TempDir()
	marker, program := filepath.Join(scripts, "ran"), filepath.Join(scripts, "verify")
	writeText(t, program, "#!/bin/sh\n: >"+marker+"\nexit 1\n")
	must(t, os.Chmod(program, 0o700))
	base := isolationGit(t, path, "rev-parse", "HEAD")
	commit := filepath.Join(scripts, "commit")
	writeText(t, commit, "tree "+isolationGit(t, path, "rev-parse", "HEAD^{tree}")+"\nparent "+base+
		"\nauthor T <t@example.invalid> 0 +0000\ncommitter T <t@example.invalid> 0 +0000\n"+
		"gpgsig -----BEGIN PGP SIGNATURE-----\n \n x\n -----END PGP SIGNATURE-----\n\nsigned\n")
	signed := isolationGit(t, path, "hash-object", "-t", "commit", "-w", commit)
	isolationGit(t, path, "update-ref", "HEAD", signed)
	isolationGit(t, path, "update-ref", "HEAD", base)
	isolationGit(t, f.source, "config", "log.showSignature", "true")
	isolationGit(t, f.source, "config", "gpg.program", program)

	report, _ := f.report(t)
	wantItem(t, worktreeOf(t, report, "a"), cleanup.Unintegrated, cleanup.UnreferencedCommits)
	mustBeGone(t, marker)
}

// A grafts file does not decide which refs contain a commit.
//
// roadmap: F3.1-AC5
func TestWorktreesIgnoresAGraftsFile(t *testing.T) {
	f := newCleanupFixture(t)
	_, integrated := f.finishedA(t)
	head := isolationGit(t, f.source, "rev-parse", "HEAD")
	writeText(t, filepath.Join(f.source, ".git", "info", "grafts"), head+" "+integrated.Commit+"\n")
	report, _ := f.report(t)
	wantItem(t, refEnding(t, report, "/integrated"), cleanup.Unintegrated, cleanup.NotContained)
}

// The base commit is the run's starting point only while a ref holds it.
//
// roadmap: F3.1-AC5
func TestWorktreesKeepsABaseCommitThatNoRefHolds(t *testing.T) {
	f := newCleanupFixture(t)
	writeText(t, filepath.Join(f.source, "more.txt"), "more\n")
	isolationGit(t, f.source, "add", "more.txt")
	isolationGit(t, f.source, "commit", "-qm", "more")
	_, path := f.unchanged(t)
	isolationGit(t, f.source, "reset", "-q", "--hard", "HEAD~1")
	report, code := f.report(t, "--remove")
	if code != exitOK {
		t.Fatalf("exit %d %+v", code, report.Items)
	}
	wantItem(t, worktreeOf(t, report, "a"), cleanup.Unintegrated, cleanup.UnreferencedCommits)
	mustExist(t, path)
}

// roadmap: F3.1-AC5
func TestWorktreesCountsACommitThatOnlyAWorktreeRefNames(t *testing.T) {
	f := newCleanupFixture(t)
	_, path := f.unchanged(t)
	aside := isolationGit(t, path, "commit-tree", "-m", "aside", "HEAD^{tree}")
	isolationGit(t, path, "update-ref", "refs/worktree/aside", aside)
	report, _ := f.report(t)
	wantItem(t, worktreeOf(t, report, "a"), cleanup.Unintegrated, cleanup.UnreferencedCommits)
}

// roadmap: F3.1-AC6
func TestWorktreesKeepsARefThatAWorktreeHasCheckedOut(t *testing.T) {
	t.Parallel()
	for _, where := range []string{"main", "linked"} {
		t.Run(where, func(t *testing.T) {
			f := newCleanupFixture(t)
			_, integrated := f.finishedA(t)
			dir := f.source
			if where == "linked" {
				dir = filepath.Join(filepath.Dir(f.source), "mine")
				isolationGit(t, f.source, "worktree", "add", "-q", "--detach", dir)
			}
			isolationGit(t, dir, "symbolic-ref", "HEAD", integrated.Ref)
			report := f.removeEverything(t)
			wantItem(t, refEnding(t, report, "/integrated"), cleanup.Kept, cleanup.CheckedOut)
			isolationGit(t, f.source, "rev-parse", "--verify", integrated.Ref)
		})
	}
}

// A symbolic ref holds nothing of its own.
//
// roadmap: F3.1-AC5
func TestWorktreesDoesNotCountASymbolicRefAsAHolder(t *testing.T) {
	f := newCleanupFixture(t)
	_, integrated := f.finishedA(t)
	isolationGit(t, f.source, "symbolic-ref", "refs/heads/alias", integrated.Ref)
	report, _ := f.report(t)
	wantItem(t, refEnding(t, report, "/units/a-"), cleanup.Unintegrated, cleanup.NotContained)
}

// An incomplete record does not say that nothing of the run is left.
//
// roadmap: F3.1-AC4
func TestWorktreesKeepsARunWithAnIncompleteProcessRecord(t *testing.T) {
	f := newCleanupFixture(t)
	runID, _ := f.unchanged(t)
	writeRecord(t, f.store, runID, `{"type":"runner","version":1,"boot_id":"boot-now","pid_namespace":3,"pid":10,"start_time":1}`,
		`{"type":"incomplete","reason":"size_cap"}`)
	cleaner := newWorktreeCleaner(store.Store{Dir: f.store}, f.source)
	cleaner.reporter = scriptedReporter(f.store, "linux")
	report, err := cleaner.list(context.Background())
	must(t, err)
	wantItem(t, worktreeOf(t, report, "a"), cleanup.Kept, cleanup.Processes)
}

// Every fact is read again under the lock: what changed after the listing, in
// the repository or in the store, is seen.
//
// roadmap: F3.1-AC7
func TestWorktreesReadsRepositoryAndRunAgainBeforeRemoving(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		change func(t *testing.T, f cleanupFixture, a, integrated cliWorktreeItem)
		kind   string
		reason cleanup.Reason
	}{
		"the run's log": {func(t *testing.T, f cleanupFixture, a, _ cliWorktreeItem) {
			writeText(t, filepath.Join(f.store, a.RunID, "events.jsonl"), "not an event\n")
		}, kindWorktree, cleanup.RunUnreadable},
		"a branch in the worktree": {func(t *testing.T, _ cleanupFixture, a, _ cliWorktreeItem) {
			isolationGit(t, a.Path, "checkout", "-q", "-b", "mine")
		}, kindWorktree, cleanup.CheckedOut},
		"a symbolic ref to the ref": {func(t *testing.T, f cleanupFixture, _, integrated cliWorktreeItem) {
			isolationGit(t, f.source, "symbolic-ref", "refs/heads/alias", integrated.Ref)
		}, kindRef, cleanup.CheckedOut},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newCleanupFixture(t)
			a, _ := f.finishedA(t)
			isolationGit(t, f.source, "branch", "keep", refEnding(t, listOf(t, f), "/integrated").Commit)
			cleaner := newWorktreeCleaner(store.Store{Dir: f.store}, f.source)
			report, err := cleaner.list(context.Background())
			must(t, err)
			integrated := refEnding(t, report, "/integrated")
			wantItem(t, integrated, cleanup.Removable, cleanup.Contained)
			tc.change(t, f, a, integrated)
			if !cleaner.removeAll(context.Background(), &report, false) {
				t.Fatal("no failure reported")
			}
			if tc.kind == kindWorktree {
				// An unreadable log names no node: the item is found by path.
				for _, item := range report.Items {
					if item.Path == a.Path {
						wantItem(t, item, cleanup.Failed, tc.reason)
					}
				}
				mustExist(t, a.Path)
				return
			}
			wantItem(t, refEnding(t, report, "/integrated"), cleanup.Failed, tc.reason)
			isolationGit(t, f.source, "rev-parse", "--verify", integrated.Ref)
		})
	}
}

func listOf(t *testing.T, f cleanupFixture) cliWorktrees {
	t.Helper()
	report, _ := f.report(t)
	return report
}

// What happens between the last check and the deletion does not lose anything:
// a ref that moved stays, and a tree that changed is walked once more.
//
// roadmap: F3.1-AC7
func TestWorktreesChecksOnceMoreAtTheDeletion(t *testing.T) {
	t.Parallel()
	t.Run("a ref that moved", func(t *testing.T) {
		f := newCleanupFixture(t)
		_, integrated := f.finishedA(t)
		isolationGit(t, f.source, "branch", "keep", integrated.Commit)
		other := isolationGit(t, f.source, "rev-parse", "HEAD")
		item := f.removeWhile(t, integrated.Ref, func(cliWorktreeItem) {
			isolationGit(t, f.source, "update-ref", integrated.Ref, other)
		})
		wantItem(t, item, cleanup.Failed, cleanup.Contained)
		if got := isolationGit(t, f.source, "rev-parse", integrated.Ref); got != other {
			t.Errorf("the ref is %s", got)
		}
	})
	t.Run("a nested .git that appeared", func(t *testing.T) {
		f := newCleanupFixture(t)
		a, _ := f.finishedA(t)
		secret := filepath.Join(a.Path, "n", ".git", "secret.txt")
		item := f.removeWhile(t, a.Path, func(cliWorktreeItem) { writeText(t, secret, "secret\n") })
		wantItem(t, item, cleanup.Failed, cleanup.Integrated)
		mustExist(t, secret)
	})
}

// removeWhile removes what is removable, running change between the last check
// of the named item and its deletion, and returns that item's result.
func (f cleanupFixture) removeWhile(t *testing.T, name string, change func(cliWorktreeItem)) cliWorktreeItem {
	t.Helper()
	cleaner := newWorktreeCleaner(store.Store{Dir: f.store}, f.source)
	cleaner.removing = func(item cliWorktreeItem) {
		if item.Path == name || item.Ref == name {
			change(item)
		}
	}
	report, err := cleaner.list(context.Background())
	must(t, err)
	cleaner.removeAll(context.Background(), &report, false)
	for _, item := range report.Items {
		if item.Path == name || item.Ref == name {
			return item
		}
	}
	t.Fatalf("no item %s", name)
	return cliWorktreeItem{}
}

// roadmap: F3.1-AC3
func TestWorktreesWarnsAboutAStoreThatDoesNotExist(t *testing.T) {
	f := newCleanupFixture(t)
	f.store = filepath.Join(filepath.Dir(f.store), "nowhere")
	var out, errOut bytes.Buffer
	if code := runCommand(context.Background(), f.args(), &out, &errOut); code != exitOK || !strings.Contains(errOut.String(), "does not exist") {
		t.Errorf("exit %d %q", code, &errOut)
	}
}
