//go:build linux || darwin

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// searchRepo is a repository that ignores .env and old/.
func searchRepo(t *testing.T) string {
	t.Helper()
	root := canonicalDir(t)
	isolationGit(t, root, "init", "-q")
	writeTestFile(t, filepath.Join(root, ".gitignore"), ".env\nold/\n")
	writeTestFile(t, filepath.Join(root, ".gitattributes"), "*.id ident\n")
	writeTestFile(t, filepath.Join(root, "version.id"), "$Id$\n")
	isolationGit(t, root, "add", "-A")
	isolationGit(t, root, "commit", "-qm", "base")
	return root
}

func leftTarget(t *testing.T) secrets.ScanTarget {
	t.Helper()
	target, err := secrets.NewScanTarget("login", secrets.NewValue(leftKey))
	if err != nil {
		t.Fatal(err)
	}
	return target
}

func searchForLeftKey(t *testing.T, root string) secrets.ScanReport {
	t.Helper()
	report, err := gitWorkspaceScanner{}.SearchWorkTree(context.Background(), root, secrets.RunStart{}, []secrets.ScanTarget{leftTarget(t)})
	if err != nil {
		t.Fatal(err)
	}
	return report
}

// writeAt writes a file that was last modified at the given time.
func writeAt(t *testing.T, path, content string, at time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, content)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// More old files than the bound do not keep a newer one from being read, and
// the search still says that it left files out.
//
// roadmap: F3.8-AC11
func TestSearchWorkTreeReadsTheNewestFilesFirst(t *testing.T) {
	const older = 300
	for name, c := range map[string]struct{ folder, left string }{
		"ignored":   {"old", "zz/.env"},
		"untracked": {"notes", "zz.txt"},
	} {
		t.Run(name, func(t *testing.T) {
			root, at := searchRepo(t), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			for i := range older {
				writeAt(t, filepath.Join(root, c.folder, fmt.Sprintf("%03d", i)), "x\n", at)
			}
			writeAt(t, filepath.Join(root, c.left), "token="+leftKey+"\n", at.Add(time.Hour))
			report := searchForLeftKey(t, root)
			if len(report.Findings) != 1 || report.Findings[0].Path != c.left {
				t.Fatalf("findings %+v", report.Findings)
			}
			want := secrets.ScanGap{Reason: secrets.GapFileLimitReached, Count: older + 1 - secrets.MaxScanFiles}
			if len(report.Gaps) == 0 || report.Gaps[0] != want {
				t.Fatalf("gaps %+v, want %+v", report.Gaps, want)
			}
		})
	}
}

// Git stores "$Id: key $" as "$Id$", so it sees no change in the file.
//
// roadmap: F3.8-AC11
func TestSearchWorkTreeFindsAValueThatIdentHides(t *testing.T) {
	root := searchRepo(t)
	writeTestFile(t, filepath.Join(root, "version.id"), "$Id: "+leftKey+" $\n")
	report := searchForLeftKey(t, root)
	if len(report.Findings) != 1 || report.Findings[0].Path != "version.id" {
		t.Fatalf("%+v", report)
	}
}

// The window that is open since before the search sees a file that appeared
// after it, an ignored one included, and no older one.
//
// roadmap: F3.8-AC11
func TestWindowSeesAFileThatAppearedAfterTheSearch(t *testing.T) {
	root := searchRepo(t)
	writeTestFile(t, filepath.Join(root, "older.txt"), "token="+leftKey+"\n")
	window, err := gitWorkspaceScanner{}.Begin(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	searchForLeftKey(t, root)
	writeTestFile(t, filepath.Join(root, ".env"), "token="+leftKey+"\n")
	report, err := window.Scan(context.Background(), []secrets.ScanTarget{leftTarget(t)})
	if err != nil || len(report.Findings) != 1 || report.Findings[0].Path != ".env" {
		t.Fatalf("%+v %v", report, err)
	}
}
