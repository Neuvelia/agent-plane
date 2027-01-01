package confine

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

// The test binary is the helper, as the tarmind binary is in production.
func TestMain(m *testing.M) {
	RunHelper()
	playNetworkRole(os.Getenv(roleVariable))
	playRole(os.Getenv(roleVariable))
	os.Exit(m.Run())
}

func requireLandlock(t *testing.T) {
	t.Helper()
	testenv.RequireProbedLandlock(t, Available())
}

type outcome struct {
	confined bool
	await    error
	err      error
	output   string
	base     string
}

// runConfined runs argv confined to directories of root and waits for it.
func runConfined(t *testing.T, root string, directories []string, environment []string, argv ...string) outcome {
	t.Helper()
	path, err := exec.LookPath(argv[0])
	if err != nil {
		t.Skipf("no %s: %v", argv[0], err)
	}
	command := exec.Command(path, argv[1:]...)
	command.Dir, command.Env = root, environment
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	start, err := Confine(command, writesOnly(resolvedPath(t, root), directories...))
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	result := outcome{base: start.base}
	result.confined, result.await = start.Await()
	result.err = command.Wait()
	result.output = output.String()
	if err := start.Close(); err != nil {
		t.Fatal(err)
	}
	return result
}

func writesOnly(root string, directories ...string) Limits {
	return Limits{Writes: &WriteLimit{Root: root, Directories: directories}}
}

func resolvedPath(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// roadmap: F3.9-AC1
func TestConfinedCommandWritesOnlyBelowItsDirectories(t *testing.T) {
	requireLandlock(t)
	root := t.TempDir()
	for name, text := range map[string]string{"kept.txt": "kept", "moved.txt": "moved"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	script := `
echo in > out/deep/in.txt || exit 10
mkdir out/deep/sub && mv out/deep/in.txt out/deep/sub/in.txt || exit 11
echo quiet > /dev/null || exit 12
echo tmp > "$TMPDIR/tmp.txt" || exit 13
(echo x > created.txt) 2>/dev/null && exit 20
(echo x >> kept.txt) 2>/dev/null && exit 21
(: > kept.txt) 2>/dev/null && exit 22
rm -f kept.txt 2>/dev/null && exit 23
mv moved.txt out/deep/moved.txt 2>/dev/null && exit 24
ln kept.txt out/deep/linked.txt 2>/dev/null && exit 25
mkdir made 2>/dev/null && exit 26
sh -c 'echo x > grandchild.txt' 2>/dev/null && exit 27
ln -s ../../kept.txt out/deep/link && (echo x > out/deep/link) 2>/dev/null && exit 28
exit 0`
	got := runConfined(t, root, []string{"out/deep"}, []string{"PATH=" + os.Getenv("PATH")}, "sh", "-c", script)
	if got.await != nil || got.err != nil {
		t.Fatalf("await %v, run %v, output %s", got.await, got.err, got.output)
	}
	if kept, err := os.ReadFile(filepath.Join(root, "kept.txt")); err != nil || string(kept) != "kept" {
		t.Fatalf("kept.txt = %q, %v", kept, err)
	}
	for _, name := range []string{"created.txt", "made", "grandchild.txt", "out/deep/moved.txt", "out/deep/linked.txt"} {
		if exists(filepath.Join(root, name)) {
			t.Errorf("%s was created", name)
		}
	}
	if !exists(filepath.Join(root, "out/deep/sub/in.txt")) {
		t.Error("the allowed write is missing")
	}
	if exists(got.base) {
		t.Error("the scratch directory was left behind")
	}
}

func TestNoGrantedDirectoryAllowsOnlyTheScratchDirectory(t *testing.T) {
	requireLandlock(t)
	root := t.TempDir()
	got := runConfined(t, root, nil, nil, "sh", "-c", `echo x > "$TMPDIR/a" && ! (echo x > b) 2>/dev/null`)
	if got.await != nil || got.err != nil || exists(filepath.Join(root, "b")) {
		t.Fatalf("await %v, run %v, output %s", got.await, got.err, got.output)
	}
}

// The command keeps its argv, environment, directory and exit code, gets no
// descriptor of the launch and cannot gain privileges.
func TestConfinedCommandIsOtherwiseUnchanged(t *testing.T) {
	requireLandlock(t)
	root := t.TempDir()
	// A subshell lists the descriptors into a file: with a pipe or a redirection
	// of its own the shell holds more than 0 1 2 for a moment, and ls can see it.
	script := `printf '%s|' "$0" "$1" "$SECRET" "$(pwd -P)"; env | cut -d= -f1 | grep -c TMPDIR; (ls /proc/$$/fd > fds); tr '\n' ' ' < fds; grep NoNewPrivs /proc/$$/status; tr '\0' ' ' < /proc/$$/environ | grep -c tarmind-confined; exit 7`
	got := runConfined(t, root, []string{"."}, []string{"SECRET=a b", "TMPDIR=/elsewhere", "PATH=" + os.Getenv("PATH")}, "sh", "-c", script, "zero", "one two")
	var exit *exec.ExitError
	if got.await != nil || !errors.As(got.err, &exit) || exit.ExitCode() != 7 {
		t.Fatalf("await %v, run %v, output %s", got.await, got.err, got.output)
	}
	want := "zero|one two|a b|" + resolvedPath(t, root) + "|1\n0 1 2 NoNewPrivs:\t1\n0\n"
	if got.output != want {
		t.Fatalf("output = %q, want %q", got.output, want)
	}
}

func TestCommandThatCannotBeExecutedIsAStartFailure(t *testing.T) {
	requireLandlock(t)
	root := t.TempDir()
	broken := filepath.Join(root, "broken")
	if err := os.WriteFile(broken, []byte("#!/nonexistent/interpreter\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	got := runConfined(t, root, []string{"."}, nil, broken)
	if !got.confined || got.await == nil {
		t.Fatalf("await = %v, %v; want a confined start failure", got.confined, got.await)
	}
}

func TestSymbolicLinkBelowTheRootIsNotGranted(t *testing.T) {
	requireLandlock(t)
	root, outside := resolvedPath(t, t.TempDir()), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "out")); err != nil {
		t.Fatal(err)
	}
	for _, directory := range []string{"out", "out/deep", "../elsewhere"} {
		requireRefused(t, root, root, "fresh/a", directory)
	}
	if exists(filepath.Join(outside, "deep")) || exists(filepath.Join(root, "fresh")) {
		t.Error("a refused launch created a directory")
	}
}

func requireRefused(t *testing.T, cwd, root string, directories ...string) {
	t.Helper()
	command := exec.Command("/bin/true")
	command.Dir = cwd
	if start, err := Confine(command, writesOnly(root, directories...)); err == nil {
		_ = start.Close()
		t.Errorf("%v of %s was granted for a command in %s", directories, root, cwd)
	}
}

// A neighbour can replace the node's own directory between the preflight and
// the start; the grant never follows it.
func TestReplacedRootIsNotGranted(t *testing.T) {
	requireLandlock(t)
	base, victim := resolvedPath(t, t.TempDir()), t.TempDir()
	root := filepath.Join(base, "build")
	if err := os.Symlink(victim, root); err != nil {
		t.Fatal(err)
	}
	requireRefused(t, root, root, ".")
	requireRefused(t, victim, base, ".")
	requireRefused(t, base, "", ".")
	requireRefused(t, base, filepath.Join(base, "missing"), ".")
}

// A file the runner itself had open is not restricted by the kernel, so it
// must not reach the command.
func TestOpenFilesOfTheRunnerDoNotReachTheCommand(t *testing.T) {
	requireLandlock(t)
	outside := filepath.Join(t.TempDir(), "outside.txt")
	file, err := os.Create(outside)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	inherited, err := unix.FcntlInt(file.Fd(), unix.F_DUPFD, 40) // without close-on-exec
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(inherited)
	got := runConfined(t, t.TempDir(), []string{"."}, nil, "sh", "-c", fmt.Sprintf("test ! -e /proc/self/fd/%d", inherited))
	if got.await != nil || got.err != nil {
		t.Fatalf("await %v, run %v, output %s", got.await, got.err, got.output)
	}
}

func TestTextThatIsNotUTF8ArrivesUnchanged(t *testing.T) {
	requireLandlock(t)
	got := runConfined(t, t.TempDir(), nil, []string{"LATIN=caf\xe9"}, "sh", "-c", `printf %s "$LATIN$1"`, "zero", "\xff")
	if got.await != nil || got.err != nil || got.output != "caf\xe9\xff" {
		t.Fatalf("await %v, run %v, output %q", got.await, got.err, got.output)
	}
}

// The helper's own argv and environment are readable by the user's other
// processes for longer than needed, so they hold nothing of the node.
func TestHelperIsStartedWithoutTheNodesValues(t *testing.T) {
	requireLandlock(t)
	root := resolvedPath(t, t.TempDir())
	command := exec.Command("/bin/true", "argument-value")
	command.Dir, command.Env = root, []string{"TOKEN=secret-value"}
	start, err := Confine(command, writesOnly(root))
	if err != nil {
		t.Fatal(err)
	}
	defer start.Close()
	if shown := strings.Join(append(command.Args, command.Env...), " "); shown != helperName+" "+helperProtocol {
		t.Fatalf("the helper is started with %q", shown)
	}
}

func TestReadOnlyScratchDirectoryIsRemoved(t *testing.T) {
	requireLandlock(t)
	got := runConfined(t, t.TempDir(), nil, []string{"PATH=" + os.Getenv("PATH")}, "sh", "-c", `mkdir -p "$TMPDIR/a/b" && echo x > "$TMPDIR/a/b/c" && chmod 500 "$TMPDIR/a/b" "$TMPDIR/a"`)
	if got.err != nil || exists(got.base) {
		t.Fatalf("run %v, left behind: %v, output %s", got.err, exists(got.base), got.output)
	}
}

// A runner whose temporary directory lies inside a granted one cannot show
// that anything is refused, so nothing is started.
func TestUnprovenRestrictionStartsNothing(t *testing.T) {
	requireLandlock(t)
	root := t.TempDir()
	t.Setenv("TMPDIR", root)
	got := runConfined(t, root, []string{"."}, nil, "sh", "-c", "echo ran > ran.txt")
	if got.confined || got.await == nil || !strings.Contains(got.await.Error(), "was not refused") {
		t.Fatalf("await = %v", got.await)
	}
	if exists(filepath.Join(root, "ran.txt")) {
		t.Fatal("the command ran without a proven restriction")
	}
}

// roadmap: F3.9-AC1
func TestLandlockHelperRejectsTamperedArgv(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	cases := map[string][]string{
		"no protocol":      {helperName},
		"other protocol":   {helperName, "v0"},
		"extra argument":   {helperName, helperProtocol, "--", "touch", marker},
		"unknown flag":     {helperName, "--allow=/", helperProtocol},
		"not by a runner":  {helperName, helperProtocol},
		"command directly": {helperName, "touch", marker},
	}
	for name, argv := range cases {
		t.Run(name, func(t *testing.T) {
			command := &exec.Cmd{Path: selfExecutable, Args: argv}
			output, err := command.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != helperFailed || exists(marker) {
				t.Fatalf("err = %v, output %s", err, output)
			}
		})
	}
}

func TestLandlockHelperRejectsATamperedRequest(t *testing.T) {
	for name, text := range map[string]string{
		"empty":         ``,
		"truncated":     `{"path":"L2Jpbi90cnVl","args":["dHJ1ZQ=="]`,
		"unknown field": `{"path":"L2Jpbi90cnVl","args":["dHJ1ZQ=="],"env":[],"grants":1,"allow":"/"}`,
		"relative path": `{"path":"dHJ1ZQ==","args":["dHJ1ZQ=="],"env":[],"grants":1}`,
		"no arguments":  `{"path":"L2Jpbi90cnVl","args":[],"env":[],"grants":1}`,
		"no scratch":    `{"path":"L2Jpbi90cnVl","args":["dHJ1ZQ=="],"env":[],"grants":0}`,
		"no limit":      `{"path":"L2Jpbi90cnVl","args":["dHJ1ZQ=="],"env":[],"grants":0,"offline":false}`,
		"negative":      `{"path":"L2Jpbi90cnVl","args":["dHJ1ZQ=="],"env":[],"grants":-1,"offline":true}`,
		"online probe":  `{"path":"","args":[],"env":[],"grants":1,"probe":true}`,
		"two requests":  `{"path":"L2Jpbi90cnVl","args":["dHJ1ZQ=="],"env":[],"grants":1}{}`,
	} {
		t.Run(name, func(t *testing.T) {
			if request, err := readLaunch(strings.NewReader(text)); err == nil {
				t.Fatalf("accepted %+v", request)
			}
		})
	}
	// A count that does not match the directories that were passed.
	if _, err := inheritedDirectories(1 << 20); err == nil {
		t.Fatal("missing directories were accepted")
	}
}

func TestStatusTellsAnUnconfinedLaunchFromAFailedExec(t *testing.T) {
	for status, want := range map[string]struct{ failed, confined bool }{
		statusConfined: {confined: true}, "": {failed: true}, "add a rule: x": {failed: true},
		statusConfined + statusExec + "x": {failed: true, confined: true},
	} {
		confined, err := parseStatus(status)
		if (err != nil) != want.failed || confined != want.confined {
			t.Errorf("parseStatus(%q) = %v, %v", status, confined, err)
		}
	}
}

// The command starts in another directory than the runner, so a relative
// temporary directory of the runner must not reach it as it is.
func TestScratchDirectoryOfARelativeTMPDIRIsReachable(t *testing.T) {
	requireLandlock(t)
	runner := t.TempDir()
	if err := os.Mkdir(filepath.Join(runner, "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	t.Chdir(runner)
	t.Setenv("TMPDIR", "tmp")
	got := runConfined(t, root, nil, nil, "sh", "-c", `case "$TMPDIR" in /*) echo x > "$TMPDIR/a";; *) exit 9;; esac`)
	if got.await != nil || got.err != nil {
		t.Fatalf("await %v, run %v, output %s", got.await, got.err, got.output)
	}
}

func TestMissingTemporaryDirectoryIsToldWithoutItsPath(t *testing.T) {
	requireLandlock(t)
	missing := filepath.Join(t.TempDir(), "private-name")
	t.Setenv("TMPDIR", missing)
	root := resolvedPath(t, t.TempDir())
	command := exec.Command("/bin/true")
	command.Dir = root
	_, err := Confine(command, writesOnly(root))
	if err == nil || strings.Contains(err.Error(), "private-name") || !strings.Contains(err.Error(), "TMPDIR") {
		t.Fatalf("err = %v, want a fixed text that names TMPDIR only", err)
	}
}

// A device node in a granted directory would lead to the disk behind it.
func TestConfinedCommandCannotMakeADevice(t *testing.T) {
	requireLandlock(t)
	if !administers(t) {
		t.Skip("only an administrator can make a device node anywhere")
	}
	root := t.TempDir()
	got := runConfined(t, root, []string{"."}, []string{"PATH=" + os.Getenv("PATH")}, "sh", "-c", "mkfifo pipe && ! mknod disk b 7 99 && ! mknod tty c 5 0")
	if got.await != nil || got.err != nil || exists(filepath.Join(root, "disk")) || exists(filepath.Join(root, "tty")) {
		t.Fatalf("await %v, run %v, output %s", got.await, got.err, got.output)
	}
}
