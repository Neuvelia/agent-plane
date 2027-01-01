package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// These tests run the entry point on a pseudo-terminal, so they fail when it
// stops wrapping its streams or a JSON path stops unwrapping them.

const entryPointEnv = "TARMIND_ENTRY_POINT_HELPER"

// TestEntryPointHelperProcess is main with the arguments after `--`. The child
// is this test binary, not a built one: a change of runMain then always changes
// the test binary, so `go test` cannot answer with a cached result.
func TestEntryPointHelperProcess(*testing.T) {
	if os.Getenv(entryPointEnv) != "1" {
		return
	}
	os.Args = append(os.Args[:1:1], helperArgs()...)
	os.Exit(runMain())
}

// bidi is a character JSON encoding leaves as it is and a terminal stream
// escapes.
const bidi = "\u202e"

// plainOutput switches off the output processing of tty, which would turn
// every "\n" into "\r\n".
func plainOutput(t *testing.T, tty *os.File) {
	t.Helper()
	var state syscall.Termios
	ioctl := func(request uintptr) {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, tty.Fd(), request, uintptr(unsafe.Pointer(&state))); errno != 0 {
			t.Fatal(errno)
		}
	}
	ioctl(syscall.TCGETS)
	state.Oflag &^= syscall.OPOST
	ioctl(syscall.TCSETS)
}

// captured is what a child wrote to one stream, and why reading it failed.
type captured struct {
	text string
	err  error
}

// capture opens a terminal or a pipe for one stream of a child and reads it
// until every writer has closed it, which the death of the child also does.
func capture(t *testing.T, onTerminal bool) (*os.File, <-chan captured) {
	t.Helper()
	var read, write *os.File
	if onTerminal {
		read, write = terminal(t)
		plainOutput(t, write)
	} else {
		var err error
		if read, write, err = os.Pipe(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = errors.Join(write.Close(), read.Close()) })
	}
	result := make(chan captured, 1)
	go func() {
		data, err := io.ReadAll(read)
		if errors.Is(err, syscall.EIO) { // the end of a terminal nobody writes to
			err = nil
		}
		result <- captured{string(data), err}
	}()
	return write, result
}

// onTerminals says which streams of a child are terminals; the others are pipes.
type onTerminals struct{ stdout, stderr bool }

// runEntryPoint runs the CLI to success in a child and returns both streams.
func runEntryPoint(t *testing.T, on onTerminals, args ...string) (string, string) {
	t.Helper()
	stdout, stderr, err := entryPoint(t, on, args...)
	if err != nil {
		t.Fatalf("%v: %v\n%q\n%q", args, err, stdout, stderr)
	}
	return stdout, stderr
}

// entryPoint is runEntryPoint for a command that may fail.
func entryPoint(t *testing.T, on onTerminals, args ...string) (string, string, error) {
	t.Helper()
	stdout, out := capture(t, on.stdout)
	stderr, errout := capture(t, on.stderr)
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestEntryPointHelperProcess$", "--"}, args...)...)
	cmd.Env = append(os.Environ(), entryPointEnv+"=1")
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Start()
	_ = errors.Join(stdout.Close(), stderr.Close()) // only the child writes now
	if err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()
	texts := [2]string{}
	for i, stream := range []<-chan captured{out, errout} {
		select {
		case got := <-stream:
			if got.err != nil {
				t.Fatal(got.err)
			}
			texts[i] = got.text
		case <-time.After(hangGuard):
			t.Fatal("a stream stayed open after the child ended")
		}
	}
	return texts[0], texts[1], errors.Join(err, ctx.Err())
}

const clearScreenDoc = `schema_version: 0
id: clear-screen
inputs: {}
nodes:
  n:
    type: shell
    config: {command: /bin/sh, args: [-c, "printf '\\033[2J\\n'; printf '\\033[2J\\n' >&2"]}
    outputs: {stdout: {type: string}}
edges: []
outputs: {}
`

func TestEntryPointEscapesNodeOutputOnATerminal(t *testing.T) {
	graph := graphFile(t, clearScreenDoc)
	check := func(t *testing.T, label, text string, onTerminal bool) {
		t.Helper()
		want := label + "\x1b[2J\n"
		if onTerminal {
			want = label + `\x1b[2J` + "\n"
		}
		if !strings.Contains(text, want) || onTerminal && strings.Contains(text, "\x1b") {
			t.Errorf("terminal=%t: got %q, want %q in it", onTerminal, text, want)
		}
	}
	for name, on := range map[string]onTerminals{
		"both terminals":  {stdout: true, stderr: true},
		"stdout terminal": {stdout: true},
		"stderr terminal": {stderr: true},
	} {
		t.Run(name, func(t *testing.T) {
			stdout, stderr := runEntryPoint(t, on, "run", graph)
			check(t, "[n stdout] ", stdout, on.stdout)
			check(t, "[n stderr] ", stderr, on.stderr)
		})
	}
}

// runOnBidiBranch stores a run whose repository branch holds bidi, which the
// export repeats.
func runOnBidiBranch(t *testing.T) (storeDir, id string) {
	t.Helper()
	graph, storeDir := graphFile(t, clearScreenDoc), filepath.Join(t.TempDir(), "runs")
	repo := filepath.Dir(graph)
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"symbolic-ref", "HEAD", "refs/heads/b" + bidi},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "--quiet", "--allow-empty", "-m", "c"},
	} {
		if output, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, output)
		}
	}
	runEntryPoint(t, onTerminals{}, "run", graph, "--store-dir", storeDir)
	return storeDir, onlyRunID(t, storeDir)
}

func TestEntryPointJSONIsTheSameOnATerminalAndAPipe(t *testing.T) {
	storeDir, id := runOnBidiBranch(t)
	source := importSource(t, "version: 1\nname: g\nnodes:\n  a: {type: shell, run: \"true\"}\n")
	imported := filepath.Join(t.TempDir(), "graph"+bidi+".yaml") // the report names it
	cases := map[string]struct {
		args     []string
		contains string
	}{
		"runs export":  {[]string{"runs", "export", id, "--format", "json", "--store-dir", storeDir}, bidi},
		"adapters":     {[]string{"adapters", "--json"}, `"id":"codex"`},
		"graph import": {[]string{"graph", "import", "--from", "agentctl-v1", source, "--output", imported, "--json"}, bidi},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			piped, _ := runEntryPoint(t, onTerminals{}, tc.args...)
			shown, _ := runEntryPoint(t, onTerminals{stdout: true, stderr: true}, tc.args...)
			if !strings.Contains(piped, tc.contains) {
				t.Fatalf("the document lacks %q: %q", tc.contains, piped)
			}
			if shown != piped {
				t.Errorf("on a terminal %q\nthrough a pipe %q", shown, piped)
			}
		})
	}
}

// roadmap: F3.7b-AC7
func TestRunsArtifactPrintsNoContentOnATerminal(t *testing.T) {
	t.Parallel()
	dir, id, file := finishedArtifact(t, binaryContent)
	args := []string{"runs", "artifact", artifactRunID, id, "--store-dir", dir, "--output"}
	for name, on := range map[string]onTerminals{
		"both terminals":  {stdout: true, stderr: true},
		"stdout terminal": {stdout: true},
		"stderr terminal": {stderr: true},
		"both pipes":      {},
	} {
		t.Run(name, func(t *testing.T) {
			for output, succeeds := range map[string]bool{outputPath(t): true, file: false, t.TempDir(): false} {
				stdout, stderr, err := entryPoint(t, on, append(slices.Clone(args), output)...)
				if (err == nil) != succeeds || stdout != "" || strings.Contains(stderr, artifactMarker) {
					t.Fatalf("%v: stdout=%q stderr=%q", err, stdout, stderr)
				}
			}
		})
	}
}
