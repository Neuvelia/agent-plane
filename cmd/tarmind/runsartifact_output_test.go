package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
)

// roadmap: F3.7b-AC5
func TestRunsArtifactReplacesAFileAndALinkItself(t *testing.T) {
	dir, id, _ := finishedArtifact(t, binaryContent)
	for name, prepare := range map[string]func(t *testing.T, output, behind string){
		"regular file": func(t *testing.T, output, _ string) {
			if err := os.WriteFile(output, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"link to a file": func(t *testing.T, output, behind string) {
			if err := os.WriteFile(behind, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
			symlink(t, behind, output)
		},
		"dangling link": func(t *testing.T, output, behind string) { symlink(t, behind, output) },
	} {
		t.Run(name, func(t *testing.T) {
			output, behind := outputPath(t), filepath.Join(t.TempDir(), "behind")
			prepare(t, output, behind)
			if code, _, stderr := runArtifactCLI(t, dir, id, output); code != exitOK {
				t.Fatalf("code=%d stderr=%q", code, stderr)
			}
			if info, err := os.Lstat(output); err != nil || !info.Mode().IsRegular() {
				t.Fatalf("output is %v (%v)", info, err)
			}
			assertContent(t, output, binaryContent)
			if name == "link to a file" {
				assertContent(t, behind, "old")
			} else if _, err := os.Lstat(behind); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("something appeared behind the link: %v", err)
			}
		})
	}
}

// assertNotAFile checks that output is refused with exit 1 and stays as it was.
func assertNotAFile(t *testing.T, dir, id, output, message string) {
	t.Helper()
	before := storeState(t, filepath.Dir(output))
	code, stdout, stderr := runArtifactCLI(t, dir, id, output)
	if code != exitInternal || stdout != "" || !strings.Contains(stderr, "write artifact ") || !strings.Contains(stderr, message) {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if after := storeState(t, filepath.Dir(output)); after != before {
		t.Fatalf("the output changed:\n%s\nwas:\n%s", after, before)
	}
}

// roadmap: F3.7b-AC5
func TestRunsArtifactRefusesAnOutputThatIsNotAFile(t *testing.T) {
	dir, id, _ := finishedArtifact(t, binaryContent)
	directory := func(t *testing.T, output string) {
		if err := os.Mkdir(output, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		prepare func(t *testing.T, output string)
		message string
	}{
		"directory":           {directory, "not a regular file"},
		"link to a directory": {func(t *testing.T, output string) { symlink(t, t.TempDir(), output) }, "not a regular file"},
		"link to itself":      {func(t *testing.T, output string) { symlink(t, output, output) }, "write artifact "},
	} {
		t.Run(name, func(t *testing.T) {
			output := outputPath(t)
			tc.prepare(t, output)
			assertNotAFile(t, dir, id, output, tc.message)
		})
	}
}

// roadmap: F3.7b-AC5
func TestRunsArtifactRefusesAnOutputInsideTheStore(t *testing.T) {
	dir, id, file := finishedArtifact(t, binaryContent)
	linked := filepath.Join(t.TempDir(), "linked")
	symlink(t, filepath.Join(dir, artifactRunID), linked)
	before := storeState(t, dir)
	for name, output := range map[string]string{
		"new file":           filepath.Join(dir, "out.log"),
		"the artifact":       file,
		"a linked directory": filepath.Join(linked, "events.jsonl"),
	} {
		t.Run(name, func(t *testing.T) {
			code, _, stderr := runArtifactCLI(t, dir, id, output)
			if code != exitUsage || !strings.Contains(stderr, "--output must not be inside --store-dir") {
				t.Fatalf("code=%d stderr=%q", code, stderr)
			}
		})
	}
	if after := storeState(t, dir); after != before {
		t.Fatalf("the store changed:\n%s\nwas:\n%s", after, before)
	}
}

// roadmap: F3.7b-AC6
func TestRunsArtifactFailureKeepsThePreviousFile(t *testing.T) {
	dir, id, _ := finishedArtifact(t, binaryContent)
	t.Run("missing directory", func(t *testing.T) {
		parent := t.TempDir()
		code, _, stderr := runArtifactCLI(t, dir, id, filepath.Join(parent, "absent", "out.log"))
		if code != exitInternal || !strings.Contains(stderr, "write artifact") {
			t.Fatalf("code=%d stderr=%q", code, stderr)
		}
		assertEntries(t, parent)
	})
	t.Run("directory without write permission", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("needs a directory without write permission")
		}
		output := outputPath(t)
		if err := os.WriteFile(output, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Dir(output), 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(filepath.Dir(output), 0o700) })
		code, _, stderr := runArtifactCLI(t, dir, id, output)
		if code != exitInternal || !strings.Contains(stderr, "write artifact") {
			t.Fatalf("code=%d stderr=%q", code, stderr)
		}
		assertContent(t, output, "old")
		assertEntries(t, filepath.Dir(output), "out.log")
	})
}

// A rename over a directory that holds a file fails on every platform.
//
// roadmap: F3.7b-AC6
func TestWriteFileAtomicRemovesItsTemporaryFileWhenTheRenameFails(t *testing.T) {
	parent := t.TempDir()
	target := filepath.Join(parent, "out.log")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(target, "kept")
	if err := os.WriteFile(kept, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := writeFileAtomic(target, "artifact", []byte("new"), ownerOnly)
	if err == nil || !strings.HasPrefix(err.Error(), "write artifact ") {
		t.Fatalf("err = %v", err)
	}
	assertContent(t, kept, "old")
	assertEntries(t, parent, "out.log")
}

// roadmap: F3.7b-AC6
func TestRunsArtifactOutputIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no file mode")
	}
	dir, id, _ := finishedArtifact(t, binaryContent)
	for _, existing := range []bool{false, true} {
		output := outputPath(t)
		if existing {
			if err := errors.Join(os.WriteFile(output, []byte("old"), 0o600), os.Chmod(output, 0o644)); err != nil {
				t.Fatal(err)
			}
		}
		if code, _, stderr := runArtifactCLI(t, dir, id, output); code != exitOK {
			t.Fatalf("code=%d stderr=%q", code, stderr)
		}
		if info, err := os.Stat(output); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("existing=%t: mode %v %v", existing, info.Mode(), err)
		}
	}
}

// roadmap: F3.7b-AC7
func TestRunsArtifactNeedsAnOutputFile(t *testing.T) {
	dir, id, _ := finishedArtifact(t, binaryContent)
	for _, flags := range [][]string{nil, {"--output", ""}} {
		args := append([]string{"runs", "artifact", artifactRunID, id, "--store-dir", dir}, flags...)
		code, stdout, stderr := cli(t, args...)
		if code != exitUsage || stdout != "" || !strings.Contains(stderr, "runs artifact requires --output FILE") || strings.Contains(stderr, artifactMarker) {
			t.Fatalf("%v: code=%d stdout=%q stderr=%q", flags, code, stdout, stderr)
		}
	}
}

// roadmap: F3.7b-AC7
func TestRunsArtifactNeverPrintsContent(t *testing.T) {
	dir, id, file := finishedArtifact(t, binaryContent)
	check := func(wantCode int, output string) {
		t.Helper()
		code, stdout, stderr := runArtifactCLI(t, dir, id, output)
		if code != wantCode || stdout != "" || strings.Contains(stderr, artifactMarker) {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
	}
	check(exitOK, outputPath(t))
	check(exitInternal, t.TempDir())
	check(exitInternal, filepath.Join(t.TempDir(), "absent", "out.log"))
	check(exitUsage, file)
	if err := os.WriteFile(file, []byte(binaryContent+"X"), 0o600); err != nil {
		t.Fatal(err)
	}
	check(exitRun, outputPath(t))
}

// roadmap: F3.7b-AC9
func TestRunsArtifactUsesNoNameFromTheRun(t *testing.T) {
	const hostile = "\x1b[2J../../escape"
	dir := t.TempDir()
	p := recordOf(binaryContent, events.ArtifactLog)
	p.MediaType = hostile
	list := []events.Event{
		artifactRunEvent(1, events.RunStarted, events.RunStartedPayload{NodeCount: 1}),
		artifactRunEvent(2, events.ArtifactRecorded, p),
	}
	w := store.Store{Dir: dir}.NewWriter([]byte("schema_version: 0\n"))
	for _, e := range list {
		e.GraphID = hostile
		if e.NodeID != "" {
			e.NodeID = hostile
		}
		if err := w.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	putArtifact(t, dir, binaryContent)
	output := outputPath(t)
	code, _, stderr := runArtifactCLI(t, dir, p.ArtifactID, output)
	if code != exitOK || stderr != artifactNotice+"\n" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	assertEntries(t, filepath.Dir(output), "out.log")
	assertRefused(t, dir, "sha256-\x1b[2J\n", exitRun, `invalid artifact ID "sha256-\x1b[2J\n"`)
}

// roadmap: F3.7b-AC10
func TestRunsArtifactUsageErrorsExitTwo(t *testing.T) {
	dir, id, _ := finishedArtifact(t, binaryContent)
	output := outputPath(t)
	flags := []string{"--output", output, "--store-dir", dir}
	separator := string(filepath.Separator)
	cases := map[string]struct {
		args    []string
		message string
	}{
		"no operand":            {flags, "requires a run ID and an artifact ID first"},
		"one operand":           {append([]string{artifactRunID}, flags...), "requires a run ID and an artifact ID first"},
		"flags before operands": {append(slices.Clone(flags), artifactRunID, id), "requires a run ID and an artifact ID first"},
		"extra argument":        {append([]string{artifactRunID, id}, append(slices.Clone(flags), "extra")...), "unexpected positional argument"},
		"third operand":         {append([]string{artifactRunID, id, "extra"}, flags...), "unexpected positional argument"},
		"unknown flag":          {[]string{artifactRunID, id, "--json"}, "flag provided but not defined"},
		"force":                 {[]string{artifactRunID, id, "--force"}, "flag provided but not defined"},
		"trailing separator":    {[]string{artifactRunID, id, "--output", output + separator}, "must name a file"},
		"dot":                   {[]string{artifactRunID, id, "--output", "."}, `--output "." must name a file`},
		"dot dot":               {[]string{artifactRunID, id, "--output", ".."}, `--output ".." must name a file`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			code, stdout, stderr := cli(t, append([]string{"runs", "artifact"}, tc.args...)...)
			if code != exitUsage || stdout != "" || !strings.Contains(stderr, tc.message) || !strings.Contains(stderr, `Run "tarmind runs artifact --help"`) {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
		})
	}
	assertEntries(t, filepath.Dir(output))
}

// outputCommands are the two commands that write a stored run's data to a file,
// each with the arguments before --output.
func outputCommands(id string) map[string][]string {
	return map[string][]string{
		"runs artifact": {"runs", "artifact", artifactRunID, id},
		"runs export":   {"runs", "export", artifactRunID, "--format", "json"},
	}
}

// assertStoreRefusal runs each command against output and checks that it is
// refused and that the store at storeAt stays as it was.
func assertStoreRefusal(t *testing.T, id, storeAt, storeFlag, output string) {
	t.Helper()
	before := storeState(t, storeAt)
	for name, args := range outputCommands(id) {
		t.Run(name, func(t *testing.T) {
			code, stdout, stderr := cli(t, append(args, "--output", output, "--store-dir", storeFlag)...)
			if code != exitUsage || stdout != "" || !strings.Contains(stderr, "--output must not be inside --store-dir") {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
			if after := storeState(t, storeAt); after != before {
				t.Fatalf("the store changed:\n%s\nwas:\n%s", after, before)
			}
		})
	}
}

// storeIn writes a finished run with one artifact into a new directory dir.
func storeIn(t *testing.T, dir string) string {
	t.Helper()
	p := recordOf(binaryContent, events.ArtifactLog)
	if err := writeArtifactRun(t, dir, true, p).Close(); err != nil {
		t.Fatal(err)
	}
	putArtifact(t, dir, binaryContent)
	return p.ArtifactID
}

// The store is read at the cleaned --store-dir, so the boundary is checked
// there too.
//
// roadmap: F3.7b-AC5
func TestOutputInsideTheStoreIsRefusedAtTheCleanedStorePath(t *testing.T) {
	t.Run("empty --store-dir", func(t *testing.T) {
		dir := t.TempDir()
		id := storeIn(t, dir)
		t.Chdir(dir)
		assertStoreRefusal(t, id, dir, "", filepath.Join(artifactRunID, "events.jsonl"))
	})
	t.Run("link and dot dot", func(t *testing.T) {
		base := t.TempDir()
		storeAt := filepath.Join(base, "runs")
		id := storeIn(t, storeAt)
		if err := os.MkdirAll(filepath.Join(base, "other", "deep"), 0o700); err != nil {
			t.Fatal(err)
		}
		symlink(t, filepath.Join(base, "other", "deep"), filepath.Join(base, "lnk"))
		t.Chdir(base)
		flag := "lnk" + string(filepath.Separator) + ".." + string(filepath.Separator) + "runs"
		assertStoreRefusal(t, id, storeAt, flag, filepath.Join(storeAt, artifactRunID, "events.jsonl"))
	})
}

// roadmap: F3.7b-AC5
func TestOutputInsideALinkedRunDirectoryIsRefused(t *testing.T) {
	storeAt := t.TempDir()
	id := storeIn(t, storeAt)
	moved := filepath.Join(t.TempDir(), artifactRunID)
	if err := os.Rename(filepath.Join(storeAt, artifactRunID), moved); err != nil {
		t.Fatal(err)
	}
	symlink(t, moved, filepath.Join(storeAt, artifactRunID))
	assertStoreRefusal(t, id, moved, storeAt, filepath.Join(moved, "graph.yaml"))
}

// roadmap: F3.7b-AC6
func TestWriteFileAtomicRemovesItsTemporaryFileWhenAPrepareStepFails(t *testing.T) {
	output := outputPath(t)
	if err := os.WriteFile(output, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("step failed")
	err := writeFileAtomic(output, "artifact", []byte("new"), func(*os.File) error { return failure })
	if !errors.Is(err, failure) {
		t.Fatalf("err = %v", err)
	}
	assertContent(t, output, "old")
	assertEntries(t, filepath.Dir(output), "out.log")
}

// The path of a failed write is printed quoted, and the system error repeats no
// path.
//
// roadmap: F3.7b-AC9
func TestRunsArtifactQuotesTheOutputPathOfAFailedWrite(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows refuses a control character in a name")
	}
	dir, id, _ := finishedArtifact(t, binaryContent)
	output := filepath.Join(t.TempDir(), "absent\x1b[2J", "out.log")
	code, _, stderr := runArtifactCLI(t, dir, id, output)
	if code != exitInternal || strings.Contains(stderr, "\x1b") || !strings.Contains(stderr, `absent\x1b[2J`) {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}
