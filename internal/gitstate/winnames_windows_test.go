package gitstate

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// writeVerbatim creates name under dir through a \\?\ path, which keeps the
// name Win32 would otherwise rewrite, and removes it the same way.
func writeVerbatim(t *testing.T, dir, name, content string) {
	t.Helper()
	parts := strings.Split(name, "/")
	full := `\\?\` + dir
	for _, part := range parts[:len(parts)-1] {
		full = mkdirVerbatim(t, full, part)
	}
	full += `\` + parts[len(parts)-1]
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(full) })
}

// mkdirVerbatim creates parent\name through a \\?\ path, if missing.
func mkdirVerbatim(t *testing.T, parent, name string) string {
	t.Helper()
	full := parent + `\` + name
	err := os.Mkdir(full, 0o700)
	if errors.Is(err, os.ErrExist) {
		return full
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(full) })
	return full
}

// Issue #324 (F1.8).
func TestConfinedPathRefusesNamesWindowsRewrites(t *testing.T) {
	root := t.TempDir()
	for _, bad := range []string{"dot.", "tail ", "CON", "nul", "COM1", "trail./f", "a/sp /f", "a/aux", `a\b`} {
		_, err := ConfinedPath(root, bad)
		if err == nil {
			t.Errorf("accepted %q", bad)
		} else if !strings.Contains(err.Error(), "rename") || strings.Contains(err.Error(), bad) {
			t.Errorf("%q: error must say what to do without the path: %v", bad, err)
		}
	}
	for _, good := range []string{"a.b", ".gitignore", "console", "a b/c.d"} {
		if _, err := ConfinedPath(root, good); err != nil {
			t.Errorf("refused %q: %v", good, err)
		}
	}
}

// Issue #324 (F1.8): a file the Gate cannot observe is an inspection error,
// also when the name Win32 would resolve to exists.
func TestChangedFailsForNamesWindowsRewrites(t *testing.T) {
	for _, tc := range []struct{ name, sibling string }{
		{name: "dot."}, {name: "dot.", sibling: "dot"}, {name: "space "}, {name: "CON"},
	} {
		t.Run(tc.name+"|"+tc.sibling, func(t *testing.T) {
			ctx := context.Background()
			dir := anyRepo(t)
			if tc.sibling != "" {
				write(t, dir, tc.sibling, "sibling")
			}
			baseline, err := Capture(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			writeVerbatim(t, dir, tc.name, "new")
			if got, err := Changed(ctx, baseline); err == nil {
				t.Fatalf("Changed reported %q instead of an inspection error", got)
			}
			if _, err := Capture(ctx, dir); err == nil {
				t.Fatal("Capture accepted the file")
			}
			if _, err := SnapshotNow(ctx, dir); err == nil {
				t.Fatal("SnapshotNow accepted the file")
			}
		})
	}
}

// hiddenByGit are names below a folder that Git for Windows opens under another
// name, so it lists nothing there; sibling is an optional folder "dot".
var hiddenByGit = []struct{ name, path, sibling string }{
	{name: "no sibling", path: "dot./evil.txt"},
	{name: "empty sibling", path: "dot./evil.txt", sibling: "dot"},
	{name: "nested folder", path: "a/dot./evil.txt"},
	{name: "deeper file", path: "dot./sub/evil.txt"},
	{name: "beside ignored files only", path: "logs/dot./evil.txt"},
	// A lone UTF-16 surrogate: Git reads it as U+FFFD and cannot open the folder.
	{name: "folder name that is not Unicode", path: "x\xed\xa0\x80/evil.txt"},
}

// Issue #324 (F1.8, F2.5e).
func TestObservationFailsForFilesBelowARewrittenFolder(t *testing.T) {
	for _, tc := range hiddenByGit {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			dir := anyRepo(t)
			write(t, dir, ".gitignore", "*.log\n")
			write(t, dir, "logs/a.log", "ignored")
			if tc.sibling != "" {
				if err := os.Mkdir(filepath.Join(dir, tc.sibling), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			baseline, err := Capture(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			writeVerbatim(t, dir, tc.path, "new")
			if got, err := Changed(ctx, baseline); err == nil {
				t.Errorf("Changed reported %q instead of an inspection error", got)
			}
			if _, err := SnapshotNow(ctx, dir); err == nil {
				t.Error("SnapshotNow accepted the folder")
			}
			_, err = CountWorkingTree(ctx, dir)
			var counted *CountError
			if !errors.As(err, &counted) || counted.Reason != CountFailed {
				t.Errorf("count error = %v, want %s", err, CountFailed)
			}
		})
	}
}

// Issue #324 (F1.8, F2.5e): the Gate's snapshot covers ignored files, so it
// refuses the folder; the count never includes them, so it stays known.
func TestRewrittenFolderInsideAnIgnoredFolder(t *testing.T) {
	ctx := context.Background()
	dir := anyRepo(t)
	write(t, dir, ".gitignore", "ign/\n")
	baseline, err := Capture(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	writeVerbatim(t, dir, "ign/dot./evil.txt", "new")
	if got, err := Changed(ctx, baseline); err == nil {
		t.Errorf("Changed reported %q instead of an inspection error", got)
	}
	if _, err := SnapshotNow(ctx, dir); err == nil {
		t.Error("SnapshotNow accepted the folder")
	}
	if got, err := CountWorkingTree(ctx, dir); err != nil || got != (WorkingTreeCount{Untracked: 1}) {
		t.Errorf("count = %+v, %v", got, err)
	}
}

// Issue #324: the name walk enters neither .git nor a junction, and stops when
// its context ends.
func TestCheckNamesSkipsGitDirAndJunctions(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	writeVerbatim(t, outside, "dot./evil.txt", "x")
	writeVerbatim(t, root, ".git/dot./x", "x")
	link := filepath.Join(root, "junction")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v %s", err, out)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
	if err := CheckNames(context.Background(), root); err != nil {
		t.Fatalf("walked into .git or a junction: %v", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := CheckNames(cancelled, root); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

// Issue #324: a folder removed during the walk does not fail it; a folder that
// stays and cannot be listed does.
func TestCheckNamesToleratesOnlyAVanishedFolder(t *testing.T) {
	t.Cleanup(func() { readDir = os.ReadDir })
	for _, vanishes := range []bool{true, false} {
		root := t.TempDir()
		sub := filepath.Join(root, "sub")
		if err := os.Mkdir(sub, 0o700); err != nil {
			t.Fatal(err)
		}
		readDir = func(dir string) ([]os.DirEntry, error) {
			if dir != sub {
				return os.ReadDir(dir)
			}
			if vanishes {
				if err := os.Remove(sub); err != nil {
					t.Fatal(err)
				}
			}
			return nil, os.ErrPermission
		}
		if err := CheckNames(context.Background(), root); (err == nil) != vanishes {
			t.Errorf("vanishes=%v: got %v", vanishes, err)
		}
	}
}
