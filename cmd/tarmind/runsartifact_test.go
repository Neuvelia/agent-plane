package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// roadmap: F3.7b-AC1
func TestRunsArtifactWritesTheStoredBytes(t *testing.T) {
	for _, typ := range []events.ArtifactType{events.ArtifactLog, events.ArtifactTestOutput} {
		t.Run(string(typ), func(t *testing.T) {
			dir := t.TempDir()
			p := recordOf(binaryContent, typ)
			if err := writeArtifactRun(t, dir, true, p).Close(); err != nil {
				t.Fatal(err)
			}
			putArtifact(t, dir, binaryContent)
			output := outputPath(t)
			code, stdout, stderr := runArtifactCLI(t, dir, p.ArtifactID, output)
			if code != exitOK || stdout != "" {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
			assertContent(t, output, binaryContent)
			assertEntries(t, filepath.Dir(output), "out.log")
		})
	}
}

// roadmap: F3.7b-AC1
func TestRunsArtifactLeavesTheStoreUnchanged(t *testing.T) {
	dir, id, _ := finishedArtifact(t, binaryContent)
	before := storeState(t, dir)
	if code, _, stderr := runArtifactCLI(t, dir, id, outputPath(t)); code != exitOK {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if after := storeState(t, dir); after != before {
		t.Fatalf("the store changed:\n%s\nwas:\n%s", after, before)
	}
}

// shownArtifactID takes the ID of the first artifact line of runs show.
func shownArtifactID(t *testing.T, dir, runID string) string {
	t.Helper()
	code, out, errout := cli(t, "runs", "show", runID, "--store-dir", dir)
	_, lines, found := strings.Cut(out, "Artifacts:\n")
	fields := strings.Fields(lines)
	if code != exitOK || !found || len(fields) == 0 {
		t.Fatalf("runs show: %d %q %q", code, out, errout)
	}
	return fields[0]
}

// exportedShellLog runs one Shell node with --keep-shell-logs and writes its
// log with runs artifact, taking the ID from runs show.
func exportedShellLog(t *testing.T, script string, flags ...string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	graph := shellGraph(t, shNode("talk", script, ""))
	args := append([]string{"run", graph, "--store-dir", dir, "--keep-shell-logs"}, flags...)
	if code, _, errout := cli(t, args...); code != exitOK {
		t.Fatalf("run: code=%d stderr=%s", code, errout)
	}
	runID, _ := onlyRun(t, dir)
	id, output := shownArtifactID(t, dir, runID), outputPath(t)
	if code, out, errout := cli(t, "runs", "artifact", runID, id, "--output", output, "--store-dir", dir); code != exitOK || out != "" {
		t.Fatalf("runs artifact: code=%d stdout=%q stderr=%s", code, out, errout)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return string(data), strings.TrimPrefix(id, store.ArtifactID(hex.EncodeToString(sum[:])))
}

// roadmap: F3.7b-AC1
func TestKeptShellLogIsExportedByID(t *testing.T) {
	t.Parallel()
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	const size = 3 << 20
	data, mismatch := exportedShellLog(t, "head -c 3145728 /dev/zero")
	if data != string(make([]byte, size)) || mismatch != "" {
		t.Fatalf("%d bytes, ID mismatch %q", len(data), mismatch)
	}
}

// roadmap: F3.7b-AC8
func TestExportedArtifactHoldsTheMaskedLog(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	const secret = "artifact-SECRET-739"
	t.Setenv("AP_ARTIFACT_SECRET", secret)
	script := "printf 'one artifact-'; printf 'SECRET-739 two\\n'"
	data, mismatch := exportedShellLog(t, script, "--redact-env", "AP_ARTIFACT_SECRET")
	if strings.Contains(data, secret) || !strings.HasPrefix(data, "one ") || !strings.HasSuffix(data, " two\n") || mismatch != "" {
		t.Fatalf("artifact %q, ID mismatch %q", data, mismatch)
	}
}

// roadmap: F3.7b-AC2
func TestRunsArtifactRefusesAnIDTheRunDoesNotName(t *testing.T) {
	dir, id, _ := finishedArtifact(t, binaryContent)
	unnamed := filepath.Base(putArtifact(t, dir, "a file no event names "+artifactMarker))
	finishedArtifact(t, "of another run")
	otherRun := recordOf("of another run", events.ArtifactLog).ArtifactID
	hexSum := strings.TrimPrefix(id, "sha256-")
	cases := map[string]struct{ id, message string }{
		"bare hash":          {hexSum, `invalid artifact ID "` + hexSum + `"; tarmind runs show lists`},
		"prefix":             {id[:20], `invalid artifact ID "` + id[:20] + `"`},
		"upper case":         {"sha256-" + strings.ToUpper(hexSum), "invalid artifact ID"},
		"path":               {filepath.Join(dir, artifactRunID, "artifacts", hexSum), "invalid artifact ID"},
		"other run":          {otherRun, "has no artifact " + otherRun + "; tarmind runs show lists its artifacts"},
		"file without event": {"sha256-" + unnamed, "run " + artifactRunID + " has no artifact sha256-" + unnamed},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) { assertRefused(t, dir, tc.id, exitRun, tc.message) })
	}
}

// roadmap: F3.7b-AC3
func TestRunsArtifactRefusesADamagedArtifact(t *testing.T) {
	change := func(data string) func(*testing.T, string) {
		return func(t *testing.T, file string) {
			if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	remove := func(t *testing.T, file string) {
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	link := func(t *testing.T, path string) {
		moved := filepath.Join(t.TempDir(), "moved")
		if err := os.Rename(path, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(moved, path); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	linkDirectory := func(t *testing.T, file string) { link(t, filepath.Dir(file)) }
	const plain = "is not a plain file in the store, so it is not read"
	const corrupt = "is corrupt: its file does not match the recorded size or hash"
	cases := map[string]struct {
		damage  func(*testing.T, string)
		message string
	}{
		"missing":           {remove, "is missing: its file was removed from the store"},
		"one changed byte":  {change("X" + binaryContent[1:]), corrupt},
		"one appended byte": {change(binaryContent + "X"), corrupt},
		"linked file":       {link, plain},
		"linked artifacts/": {linkDirectory, plain},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir, id, file := finishedArtifact(t, binaryContent)
			tc.damage(t, file)
			assertRefused(t, dir, id, exitRun, "artifact "+id+" "+tc.message)
		})
	}
	t.Run("recorded size above the cap", func(t *testing.T) {
		dir := t.TempDir()
		p := recordOf(binaryContent, events.ArtifactLog)
		p.SizeBytes = store.MaxArtifactBytes + 1
		writeArtifactRun(t, dir, true, p)
		putArtifact(t, dir, binaryContent)
		assertRefused(t, dir, p.ArtifactID, exitRun, "artifact "+p.ArtifactID+" "+corrupt)
	})
}

func TestRunsArtifactReportsAStoredFileItCannotRead(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a file without read permission")
	}
	dir, id, file := finishedArtifact(t, binaryContent)
	if err := os.Chmod(file, 0); err != nil {
		t.Fatal(err)
	}
	assertRefused(t, dir, id, exitRun, "read artifact "+id+": ")
}

// roadmap: F3.7b-AC4
func TestRunsArtifactReadsARunningAndAnInterruptedRun(t *testing.T) {
	for _, running := range []bool{true, false} {
		t.Run(fmt.Sprintf("running=%t", running), func(t *testing.T) {
			dir := t.TempDir()
			p := recordOf(binaryContent, events.ArtifactLog)
			w := writeArtifactRun(t, dir, false, p)
			putArtifact(t, dir, binaryContent)
			if !running {
				if err := w.Close(); err != nil {
					t.Fatal(err)
				}
			}
			output := outputPath(t)
			code, _, stderr := runArtifactCLI(t, dir, p.ArtifactID, output)
			if code != exitOK || strings.Contains(stderr, "incomplete line") {
				t.Fatalf("code=%d stderr=%q", code, stderr)
			}
			assertContent(t, output, binaryContent)
		})
	}
}

// roadmap: F3.7b-AC4
func TestRunsArtifactWarnsAboutATornLog(t *testing.T) {
	dir := t.TempDir()
	p := recordOf(binaryContent, events.ArtifactLog)
	if err := writeArtifactRun(t, dir, false, p).Close(); err != nil {
		t.Fatal(err)
	}
	putArtifact(t, dir, binaryContent)
	appendToLog(t, dir, tornTail)
	output := outputPath(t)
	code, _, stderr := runArtifactCLI(t, dir, p.ArtifactID, output)
	if code != exitOK || !strings.Contains(stderr, "warning: event log ends with an incomplete line\n") {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	assertContent(t, output, binaryContent)
}

// roadmap: F3.7b-AC4
func TestRunsArtifactRefusesAnUnreadableRun(t *testing.T) {
	p := recordOf(binaryContent, events.ArtifactLog)
	damaged := func(t *testing.T, tail string) string {
		dir, _, _ := finishedArtifact(t, binaryContent)
		appendToLog(t, dir, tail)
		return dir
	}
	t.Run("starting", func(t *testing.T) {
		dir := t.TempDir()
		writeArtifactRun(t, dir, false, p)
		if err := os.Truncate(filepath.Join(dir, artifactRunID, "events.jsonl"), 0); err != nil {
			t.Fatal(err)
		}
		assertRefused(t, dir, p.ArtifactID, exitRun, store.ErrRunStarting.Error())
	})
	t.Run("unknown", func(t *testing.T) {
		assertRefused(t, t.TempDir(), p.ArtifactID, exitRun, "no such run in the store")
	})
	t.Run("corrupt", func(t *testing.T) {
		assertRefused(t, damaged(t, "{not json}\n{}\n"), p.ArtifactID, exitRun, "corrupt")
	})
	t.Run("newer schema", func(t *testing.T) {
		newer := fmt.Sprintf("{\"event_schema_version\":%d}\n", events.SchemaVersion+1)
		dir := damaged(t, newer)
		_, _, show := runsShow(t, dir)
		assertRefused(t, dir, p.ArtifactID, exitRun, show)
	})
	t.Run("malformed run ID", func(t *testing.T) {
		output := outputPath(t)
		code, _, stderr := cli(t, "runs", "artifact", "not-a-run", p.ArtifactID, "--output", output, "--store-dir", t.TempDir())
		if code != exitRun || !strings.Contains(stderr, `invalid run ID "not-a-run"`) {
			t.Fatalf("code=%d stderr=%q", code, stderr)
		}
		assertEntries(t, filepath.Dir(output))
	})
}

// roadmap: F3.7b-AC4
func TestRunsArtifactOfAnOldStoreHasNoArtifact(t *testing.T) {
	id := recordOf(binaryContent, events.ArtifactLog).ArtifactID
	for version := 1; version < events.SchemaArtifactRecorded; version++ {
		name := fmt.Sprintf("v%d.jsonl", version)
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			storeLogFixture(t, dir, name)
			before := storeState(t, dir)
			output := outputPath(t)
			code, _, stderr := cli(t, "runs", "artifact", fixtureRunID, id, "--output", output, "--store-dir", dir)
			if code != exitRun || !strings.Contains(stderr, "has no artifact "+id) {
				t.Fatalf("code=%d stderr=%q", code, stderr)
			}
			assertEntries(t, filepath.Dir(output))
			if after := storeState(t, dir); after != before {
				t.Fatalf("the store changed:\n%s\nwas:\n%s", after, before)
			}
		})
	}
}

// roadmap: F3.7b-AC8
func TestRunsArtifactSaysWhatWasMasked(t *testing.T) {
	dir, id, _ := finishedArtifact(t, binaryContent)
	code, _, stderr := runArtifactCLI(t, dir, id, outputPath(t))
	const want = "tarmind: the artifact is stored command output; only --redact-env and secret-reference values were masked when it was recorded, so read it before you share it\n"
	if code != exitOK || stderr != want {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}

// cutArtifact stores a run whose second record of the same bytes is truncated.
func cutArtifact(t *testing.T) (dir, id string) {
	t.Helper()
	dir = t.TempDir()
	whole := recordOf(binaryContent, events.ArtifactLog)
	cut := whole
	cut.Truncated, cut.OmittedBytes = true, 7
	if err := writeArtifactRun(t, dir, true, whole, cut).Close(); err != nil {
		t.Fatal(err)
	}
	putArtifact(t, dir, binaryContent)
	return dir, whole.ArtifactID
}

// roadmap: F3.7b-AC8
func TestRunsArtifactWarnsAboutACutArtifact(t *testing.T) {
	dir, id := cutArtifact(t)
	output := outputPath(t)
	code, _, stderr := runArtifactCLI(t, dir, id, output)
	want := artifactNotice + "\nwarning: the artifact is incomplete: its output was cut at a storage limit; see tarmind runs show " + artifactRunID + "\n"
	if code != exitOK || stderr != want {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	assertContent(t, output, binaryContent)
}

// streamClosingAfter accepts ok writes and fails the ones after them.
type streamClosingAfter struct{ ok int }

func (w *streamClosingAfter) Write(p []byte) (int, error) {
	if w.ok == 0 {
		return 0, errors.New("stream closed")
	}
	w.ok--
	return len(p), nil
}

// roadmap: F3.7b-AC8
func TestRunsArtifactWithoutANoticeWritesNothing(t *testing.T) {
	dir, id := cutArtifact(t)
	for name, accepted := range map[string]int{"notice": 0, "warning": 1} {
		t.Run(name, func(t *testing.T) {
			output := outputPath(t)
			args := []string{artifactRunID, id, "--output", output, "--store-dir", dir}
			if code := runsArtifactCommand(args, io.Discard, &streamClosingAfter{ok: accepted}); code != exitInternal {
				t.Fatalf("code=%d", code)
			}
			assertEntries(t, filepath.Dir(output))
		})
	}
}

// roadmap: F3.7b-AC10
func TestRunsShowPrintsTheArtifactID(t *testing.T) {
	dir := t.TempDir()
	id, _ := seedArtifactStore(t, dir)
	code, out, errout := runsShow(t, dir)
	if code != exitOK || !strings.Contains(out, "\n  "+id+"  build  at-1  log/stdout  ") {
		t.Fatalf("human: %d %q %q", code, out, errout)
	}
	if got := artifactLine(cliArtifact{}); !strings.HasPrefix(got, "  -  ") {
		t.Fatalf("a record without a file: %q", got)
	}
}

// roadmap: F3.7b-AC8
func TestRunsArtifactDoesNotWarnAboutAnotherCutArtifact(t *testing.T) {
	dir := t.TempDir()
	whole := recordOf(binaryContent, events.ArtifactLog)
	other := recordOf("another, cut", events.ArtifactLog)
	other.Truncated, other.OmittedBytes = true, 7
	if err := writeArtifactRun(t, dir, true, whole, other).Close(); err != nil {
		t.Fatal(err)
	}
	putArtifact(t, dir, binaryContent)
	code, _, stderr := runArtifactCLI(t, dir, whole.ArtifactID, outputPath(t))
	if code != exitOK || stderr != artifactNotice+"\n" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}
