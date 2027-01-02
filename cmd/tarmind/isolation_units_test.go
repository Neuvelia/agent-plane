package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/canonpath"
)

// Isolated Shell units through `tarmind run` without a POSIX shell, so that they
// are proven on every system (F3.1c, ADR-0082 W-T4). The commands of the graphs
// are this test binary; the scripted forms are in isolation_shell_test.go.

// unitCommand is the command and args of a node that runs mode of
// TestIsolatedUnitHelper.
func unitCommand(mode string, args ...string) string {
	list, _ := json.Marshal(append([]string{"-test.run=^TestIsolatedUnitHelper$", "--", mode}, args...))
	return "command: " + quote(os.Args[0]) + ", args: " + string(list)
}

// TestIsolatedUnitHelper is not a test: it is the process of a unit or of its
// check. Anything that goes wrong in it exits 1.
func TestIsolatedUnitHelper(t *testing.T) {
	args := flag.Args()
	if len(args) == 0 {
		return // a normal test run
	}
	modes := map[string]func([]string) error{
		"pass":     func([]string) error { return nil },
		"edit":     editTogether,
		"contains": requireFileText,
		"draft":    draftThenFinish,
		"swap":     swapDirectory,
		"link":     func(args []string) error { return linkPath(args[0], "out") },
		"leave":    leaveGrandchild,
		"hold":     func([]string) error { time.Sleep(time.Hour); return nil },
	}
	if err := modes[args[0]](args[1:]); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	os.Exit(0)
}

// editTogether replaces the line old of shared.txt with text, waits until every
// other unit has done its own edit, and then requires its file unchanged.
func editTogether(args []string) error {
	address, old, text := args[0], args[1], args[2]
	base, err := os.ReadFile("shared.txt")
	if err != nil {
		return err
	}
	edited := strings.Replace(string(base), old, text, 1)
	if edited == string(base) {
		return fmt.Errorf("no line %q to edit in %q", old, base)
	}
	if err := os.WriteFile("shared.txt", []byte(edited), 0o600); err != nil {
		return err
	}
	barrier, err := net.Dial("tcp", address)
	if err != nil {
		return err
	}
	defer func() { _ = barrier.Close() }()
	if _, err := io.ReadFull(barrier, make([]byte, 1)); err != nil {
		return fmt.Errorf("the other unit never wrote: %w", err)
	}
	if now, err := os.ReadFile("shared.txt"); err != nil || string(now) != edited {
		return fmt.Errorf("another unit changed this file: %q, %w", now, err)
	}
	return nil
}

func requireFileText(args []string) error {
	text, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	for _, want := range args[1:] {
		if !strings.Contains(string(text), want) {
			return fmt.Errorf("%s lacks %q: %q", args[0], want, text)
		}
	}
	return nil
}

// draftThenFinish leaves a draft in attempt 1, which the check rejects. Attempt
// 2 finds it in the same worktree and replaces it with done.txt.
func draftThenFinish([]string) error {
	if os.Getenv("TARMIND_ATTEMPT") == "1" {
		return errors.Join(os.WriteFile("draft.txt", []byte("draft\n"), 0o600), os.WriteFile("shared.txt", []byte("rejected\n"), 0o600))
	}
	return errors.Join(os.Remove("draft.txt"), os.WriteFile("done.txt", []byte("done\n"), 0o600), os.WriteFile("shared.txt", []byte("accepted\n"), 0o600))
}

// swapDirectory puts a link to target where the directory levels above the
// working directory was. Attempt 2 would delete what it finds there.
func swapDirectory(args []string) error {
	if os.Getenv("TARMIND_ATTEMPT") != "1" {
		return os.Remove("shared.txt")
	}
	here, err := os.Getwd()
	if err != nil {
		return err
	}
	directory := filepath.Join(here, args[0])
	// Windows does not rename a directory that is some process's own.
	if err := os.Chdir(filepath.Dir(os.Args[0])); err != nil {
		return err
	}
	if err := os.Rename(directory, directory+".moved"); err != nil {
		return err
	}
	return linkPath(args[1], directory)
}

// linkPath puts a link to the directory target at link: a junction on Windows,
// which needs no privilege (ADR-0082 section 2), a symlink elsewhere.
func linkPath(target, link string) error {
	if goruntime.GOOS != "windows" {
		return os.Symlink(target, link)
	}
	// A Shell node has no PATH unless its graph gives it one.
	shell := filepath.Join(os.Getenv("SYSTEMROOT"), "System32", "cmd.exe")
	if out, err := exec.Command(shell, "/d", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		return fmt.Errorf("mklink: %w: %s", err, out)
	}
	return nil
}

// leaveGrandchild starts a process that stays in the working directory, and ends.
func leaveGrandchild([]string) error {
	return exec.Command(os.Args[0], "-test.run=^TestIsolatedUnitHelper$", "--", "hold").Start()
}

// unitsFixture is a committed repository with sub/dir/shared.txt, and a worktree
// root that does not exist yet.
type unitsFixture struct{ source, cwd, root string }

const sharedText = "top\n1\n2\n3\n4\n5\n6\n7\nbottom\n"

func newUnitsFixture(t *testing.T) unitsFixture {
	t.Helper()
	source := jobRepo(t)
	base, err := canonpath.Resolve(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := unitsFixture{source: source, cwd: filepath.Join(source, "sub", "dir"), root: filepath.Join(base, "wt")}
	if err := os.MkdirAll(f.cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.cwd, "shared.txt"), []byte(sharedText), 0o600); err != nil {
		t.Fatal(err)
	}
	pathGit(t, source, "add", ".")
	pathGit(t, source, "commit", "-q", "-m", "files")
	return f
}

// unit is an isolated loop Shell in cwd with its producer and check commands.
func unit(id, cwd, producer, check string, attempts int) string {
	return fmt.Sprintf(`  %[1]s:
    type: shell
    config: {%[3]s, cwd: %[2]s, isolation: worktree}
    outputs: {stdout: {type: string, required: true}, exit_code: {type: number, required: true}}
    loop:
      max_attempts: %[5]d
      gate:
        inputs: {candidate: {type: string, required: true}}
        config: {check_id: tests, kind: test_command, input: candidate, %[4]s, cwd: %[2]s, side_effects: none}
      bindings:
        - {from: candidate.outputs.stdout, to: gate.inputs.candidate}
`, id, quote(cwd), producer, check, attempts)
}

// run runs the nodes and requires the source checkout, its index and its branch
// to be what they were.
func (f unitsFixture) run(t *testing.T, units, nodes, edges string) (doc isolationJSON, stdout string, exit int) {
	t.Helper()
	before := f.state(t)
	path := writeGraph(t, "schema_version: 0\nid: isolated-units\nunits: "+units+"\ninputs: {}\nnodes:\n"+nodes+"edges: "+edges+"\noutputs: {}\n")
	exit, stdout, stderr := cli(t, "run", path, "--json", "--worktree-root", f.root)
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("exit %d, %v in %s (stderr %s)", exit, err, stdout, stderr)
	}
	if after := f.state(t); after != before {
		t.Fatalf("the source checkout changed from\n%s\nto\n%s", before, after)
	}
	return doc, stdout, exit
}

func (f unitsFixture) state(t *testing.T) string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join(f.cwd, "shared.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return pathGit(t, f.source, "symbolic-ref", "HEAD") + "\n" + pathGit(t, f.source, "rev-parse", "HEAD") + "\n" +
		pathGit(t, f.source, "status", "--porcelain", "--ignored") + "\n" + string(text)
}

// requireNoWorktree asserts that no worktree is left, on disk or in Git.
func (f unitsFixture) requireNoWorktree(t *testing.T) {
	t.Helper()
	if entries, err := os.ReadDir(f.root); err != nil || len(entries) != 0 {
		t.Fatalf("the worktree root holds %v, %v", entries, err)
	}
	if list := pathGit(t, f.source, "worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 1 {
		t.Fatalf("registered worktrees:\n%s", list)
	}
}

// meetingPoint listens for two units and releases both once both are there.
func meetingPoint(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	// Bounds the test when a unit never comes: the other one is then refused.
	if err := listener.(*net.TCPListener).SetDeadline(time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		var waiting []net.Conn
		for len(waiting) < 2 {
			connection, err := listener.Accept()
			if err != nil {
				break
			}
			waiting = append(waiting, connection)
		}
		for _, connection := range waiting {
			if len(waiting) == 2 {
				_, _ = connection.Write([]byte{1})
			}
			_ = connection.Close()
		}
	}()
	t.Cleanup(func() { _ = listener.Close(); <-done })
	return listener.Addr().String()
}

// Two units edit the same file while both are running. Edits of different lines
// are merged, and a node with a view reads both; edits of the same line are a
// conflict that keeps the first unit.
//
// roadmap: F3.1c-AC3, F3.1c-AC6, F3.1c-AC10, F3.1b-AC13
func TestCLIIsolatedShellUnitsEditTheSameFileInParallel(t *testing.T) {
	for name, tc := range map[string]struct {
		second, merged, tip string
		exit                int
	}{
		"different lines": {"bottom", "first\n1\n2\n3\n4\n5\n6\n7\nsecond", "", exitOK},
		"the same line":   {"top", "first\n1\n2\n3\n4\n5\n6\n7\nbottom", "b", exitRun},
	} {
		t.Run(name, func(t *testing.T) {
			f := newUnitsFixture(t)
			address := meetingPoint(t)
			nodes := unit("a", f.cwd, unitCommand("edit", address, "top", "first"), unitCommand("contains", "shared.txt", "first"), 1) +
				unit("b", f.cwd, unitCommand("edit", address, tc.second, "second"), unitCommand("contains", "shared.txt", "second"), 1) +
				"  reader:\n    type: shell\n    config: {" + unitCommand("contains", "shared.txt", "first", "second") + ", cwd: " + quote(f.cwd) + ", workspace_view: integrated}\n" +
				"    inputs: {a: {type: string, required: true}, b: {type: string, required: true}}\n" +
				"    outputs: {exit_code: {type: number, required: true}}\n"
			doc, stdout, exit := f.run(t, "[a, b]", nodes, "[{from: a.outputs.stdout, to: reader.inputs.a}, {from: b.outputs.stdout, to: reader.inputs.b}]")
			if exit != tc.exit || doc.Isolation == nil {
				t.Fatalf("exit %d, want %d: %s", exit, tc.exit, stdout)
			}
			if got := pathGit(t, f.source, "show", doc.Isolation.IntegratedRef+":sub/dir/shared.txt"); got != tc.merged {
				t.Fatalf("integrated %q, want %q", got, tc.merged)
			}
			if tc.tip == "" {
				f.requireNoWorktree(t)
				return
			}
			if retained := doc.Isolation.Retained; len(retained) != 1 || retained[0].NodeID != tc.tip || retained[0].Reason != "conflict" {
				t.Fatalf("retained %+v", retained)
			}
		})
	}
}

// What a rejected attempt wrote stays in its worktree: the next attempt finds it
// there, and neither the source checkout nor a ref ever holds it.
//
// roadmap: F3.1c-AC4, F3.1c-AC6, F3.1c-AC7, F3.1c-AC10
func TestCLIRejectedShellAttemptDoesNotReachTheSource(t *testing.T) {
	t.Run("then accepted", func(t *testing.T) {
		f := newUnitsFixture(t)
		doc, stdout, exit := f.run(t, "[a]", unit("a", f.cwd, unitCommand("draft"), unitCommand("contains", "done.txt", "done"), 2), "[]")
		if exit != exitOK || doc.Isolation == nil {
			t.Fatalf("exit %d: %s", exit, stdout)
		}
		if got := pathGit(t, f.source, "ls-tree", "--name-only", doc.Isolation.IntegratedRef+":sub/dir"); got != "done.txt\nshared.txt" {
			t.Fatalf("integrated files %q", got)
		}
		if got := pathGit(t, f.source, "show", doc.Isolation.IntegratedRef+":sub/dir/shared.txt"); got != "accepted" {
			t.Fatalf("integrated %q", got)
		}
		f.requireNoWorktree(t)
	})
	t.Run("never accepted", func(t *testing.T) {
		f := newUnitsFixture(t)
		_, stdout, exit := f.run(t, "[a]", unit("a", f.cwd, unitCommand("draft"), unitCommand("contains", "done.txt", "done"), 1), "[]")
		if exit != exitRun {
			t.Fatalf("exit %d: %s", exit, stdout)
		}
		if refs := pathGit(t, f.source, "for-each-ref", "refs/tarmind"); refs != "" {
			t.Fatalf("refs %s", refs)
		}
	})
}

// A unit that puts a link to the source in place of its directory, a parent or
// the worktree root ends before its check and before a second attempt, which
// would delete a file of the source.
//
// roadmap: F3.1c-AC6, F3.1c-AC10
func TestCLIShellUnitIsStoppedAtALinkToTheSource(t *testing.T) {
	for name, tc := range map[string]struct{ up, target string }{
		"directory": {".", filepath.Join("sub", "dir")},
		"parent":    {"..", "sub"},
		"root":      {filepath.Join("..", ".."), "."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newUnitsFixture(t)
			swap := unitCommand("swap", tc.up, filepath.Join(f.source, tc.target))
			doc, stdout, exit := f.run(t, "[a]", unit("a", f.cwd, swap, unitCommand("pass"), 2), "[]")
			if exit != exitRun || !strings.Contains(stdout, "E_WORKSPACE_REPLACED") || strings.Contains(stdout, `"gate_check"`) || strings.Contains(stdout, "exit status") {
				t.Fatalf("exit %d: %s", exit, stdout)
			}
			if doc.Isolation == nil || len(doc.Isolation.Units) != 0 || len(doc.Isolation.Retained) != 1 {
				t.Fatalf("isolation %+v", doc.Isolation)
			}
			if refs := pathGit(t, f.source, "for-each-ref", "refs/tarmind"); refs != "" {
				t.Fatalf("refs %s", refs)
			}
		})
	}
}

// The files behind a link that leads out of the worktree are never delivered.
//
// roadmap: F3.1c-AC10
func TestCLIFilesBehindALinkOutOfTheWorktreeAreNotDelivered(t *testing.T) {
	f := newUnitsFixture(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, stdout, exit := f.run(t, "[a]", unit("a", f.cwd, unitCommand("link", outside), unitCommand("pass"), 1), "[]")
	if objects := pathGit(t, f.source, "rev-list", "--objects", "--all"); strings.Contains(objects, "secret.txt") {
		t.Fatalf("delivered objects:\n%s\n%s", objects, stdout)
	}
	if strings.Contains(stdout, "exit status") {
		t.Fatalf("the unit could not make the link: %s", stdout)
	}
	// Git for Windows follows a junction, so the snapshot is refused. Elsewhere
	// the link itself is committed.
	if goruntime.GOOS != "windows" && exit != exitOK {
		t.Fatalf("exit %d: %s", exit, stdout)
	}
	if goruntime.GOOS == "windows" && (exit != exitRun || !strings.Contains(stdout, "files behind a directory junction")) {
		t.Fatalf("exit %d, want a refused snapshot: %s", exit, stdout)
	}
	if text, err := os.ReadFile(filepath.Join(outside, "secret.txt")); err != nil || string(text) != "secret\n" {
		t.Fatalf("the file outside is %q, %v", text, err)
	}
}

// Preflight judges a cwd by where it really is, and a refused run creates
// neither a worktree nor an event.
//
// roadmap: F3.1c-AC5, F3.1c-AC10
func TestCLIShellUnitWithACwdOutsideTheSourceIsRefused(t *testing.T) {
	f := newUnitsFixture(t)
	outside := t.TempDir()
	link := filepath.Join(f.source, "away")
	if err := linkPath(outside, link); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct{ cwd, gate, mention string }{
		"outside a repository":        {outside, f.cwd, "not inside a non-bare Git worktree"},
		"through a link":              {link, f.cwd, "not inside a non-bare Git worktree"},
		"a check through a link":      {f.cwd, link, "outside the source repository"},
		"a check outside":             {f.cwd, outside, "outside the source repository"},
		"a directory that is missing": {filepath.Join(f.source, "none"), f.cwd, "is not an existing directory"},
	} {
		t.Run(name, func(t *testing.T) {
			node := strings.Replace(unit("a", tc.cwd, unitCommand("pass"), unitCommand("pass"), 1), "cwd: "+quote(tc.cwd)+", side_effects", "cwd: "+quote(tc.gate)+", side_effects", 1)
			doc, stdout, exit := f.run(t, "[a]", node, "[]")
			if exit != exitGraph || len(doc.Diagnostics) != 1 || strings.Contains(stdout, "run_started") {
				t.Fatalf("exit %d: %s", exit, stdout)
			}
			if d := doc.Diagnostics[0]; d.Code != "E_ISOLATION_PREFLIGHT" || !strings.Contains(d.Message, `node "a"`) || !strings.Contains(d.Message, tc.mention) {
				t.Fatalf("diagnostic %+v, want %q", d, tc.mention)
			}
			if entries, err := os.ReadDir(f.root); len(entries) != 0 {
				t.Fatalf("the worktree root holds %v, %v", entries, err)
			}
		})
	}
}
