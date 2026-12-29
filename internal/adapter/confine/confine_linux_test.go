package confine

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

// The test binary is the helper, as the tarmind binary is in production.
func TestMain(m *testing.M) {
	RunHelper()
	os.Exit(m.Run())
}

func requireLandlock(t *testing.T) {
	t.Helper()
	testenv.RequireLandlock(t, Available())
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
	start, err := Confine(command, root, directories)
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
	script := `printf '%s|' "$0" "$1" "$SECRET" "$(pwd -P)"; env | cut -d= -f1 | grep -c TMPDIR; ls /proc/$$/fd | tr '\n' ' '; grep NoNewPrivs /proc/$$/status; tr '\0' ' ' < /proc/$$/environ | grep -c tarmind-confined; exit 7`
	got := runConfined(t, root, []string{"."}, []string{"SECRET=a b", "TMPDIR=/elsewhere", "PATH=" + os.Getenv("PATH")}, "sh", "-c", script, "zero", "one two")
	var exit *exec.ExitError
	if got.await != nil || !errors.As(got.err, &exit) || exit.ExitCode() != 7 {
		t.Fatalf("await %v, run %v, output %s", got.await, got.err, got.output)
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	want := "zero|one two|a b|" + resolved + "|1\n0 1 2 NoNewPrivs:\t1\n0\n"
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
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "out")); err != nil {
		t.Fatal(err)
	}
	for _, directory := range []string{"out", "out/deep", "../elsewhere"} {
		if start, err := Confine(exec.Command("/bin/true"), root, []string{directory}); err == nil {
			start.Close()
			t.Errorf("%s was granted", directory)
		}
	}
	if exists(filepath.Join(outside, "deep")) {
		t.Error("a directory was created behind the link")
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
		"truncated":     `{"path":"/bin/true","args":["true"]`,
		"unknown field": `{"path":"/bin/true","args":["true"],"env":[],"grants":1,"allow":"/"}`,
		"relative path": `{"path":"true","args":["true"],"env":[],"grants":1}`,
		"no arguments":  `{"path":"/bin/true","args":[],"env":[],"grants":1}`,
		"no scratch":    `{"path":"/bin/true","args":["true"],"env":[],"grants":0}`,
		"two requests":  `{"path":"/bin/true","args":["true"],"env":[],"grants":1}{}`,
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
