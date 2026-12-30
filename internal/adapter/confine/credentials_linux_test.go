package confine

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

// readScript prints, for every argument, whether its content can be read.
const readScript = `for f in "$@"; do if cat -- "$f" >/dev/null 2>&1; then echo "read $f"; else echo "refused $f"; fi; done`

func shellCommand(dir, script string, arguments ...string) *exec.Cmd {
	command := exec.Command("/bin/sh", append([]string{"-c", script, "sh"}, arguments...)...)
	command.Dir, command.Env = dir, []string{"PATH=" + os.Getenv("PATH")}
	return command
}

func checkLimits(home, root string) Limits {
	limits := writesOnly(root, ".")
	limits.Credentials = &CredentialLimit{Home: home}
	return limits
}

// runLimited runs command held to limits and returns what it wrote.
func runLimited(t *testing.T, command *exec.Cmd, limits Limits) outcome {
	t.Helper()
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	start, err := Confine(command, limits)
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

// requireReads runs a check in root that tries every path and compares.
func requireReads(t *testing.T, home, root string, readable, refused []string) {
	t.Helper()
	paths := append(slices.Clone(readable), refused...)
	got := runLimited(t, shellCommand(root, readScript, paths...), checkLimits(home, root))
	if got.await != nil || got.err != nil {
		t.Fatalf("await %v, run %v, output %s", got.await, got.err, got.output)
	}
	lines := strings.Split(strings.TrimSuffix(got.output, "\n"), "\n")
	var want []string
	for _, path := range readable {
		want = append(want, "read "+path)
	}
	for _, path := range refused {
		want = append(want, "refused "+path)
	}
	if !slices.Equal(lines, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
}

// requireNoStart expects the helper to refuse the limits of a command in cwd.
func requireNoStart(t *testing.T, cwd string, limits Limits, reason string) {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "ran")
	command := shellCommand(cwd, `: > "$1"`, marker)
	got := runLimited(t, command, limits)
	var credentials interface{ Credentials() bool }
	if got.confined || !errors.As(got.await, &credentials) || !strings.Contains(got.await.Error(), reason) {
		t.Fatalf("confined %v, await %v; want a refusal that names %q", got.confined, got.await, reason)
	}
	var exit *exec.ExitError
	if !errors.As(got.err, &exit) || exit.ExitCode() != helperFailed || exists(marker) {
		t.Fatalf("the command ran: %v", got.err)
	}
	if home := limits.Credentials.Home; len(home) > 1 && strings.Contains(got.await.Error()+got.output, home) {
		t.Errorf("the error quotes HOME: %v %s", got.await, got.output)
	}
}

func put(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("content of "+filepath.Base(path)), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func link(t *testing.T, target, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	return path
}

// dirs returns a resolved HOME and a resolved directory for the check beside it.
func dirs(t *testing.T) (home, root string) {
	t.Helper()
	base := resolvedPath(t, t.TempDir())
	home, root = filepath.Join(base, "home"), filepath.Join(base, "work")
	for _, directory := range []string{home, root} {
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return home, root
}

// The list is a contract of the F3.9f spec; it is written out here again.
func TestCredentialListIsTheOneOfTheSpec(t *testing.T) {
	want := strings.Fields(`.ssh .gnupg .aws .azure .config/gcloud .kube .docker .netrc .npmrc .pypirc .git-credentials
		.config/gh .terraform.d .vault-token .codex .claude .claude.json .gemini .grok .copilot .cursor .config/cursor
		.config/opencode .local/share/opencode .mozilla .config/google-chrome .config/chromium
		snap/firefox/common/.mozilla snap/chromium/common/chromium .local/share/keyrings .password-store`)
	if !slices.Equal(credentialEntries, want) {
		t.Errorf("the list is %q", credentialEntries)
	}
}

// Every listed entry is unreadable, as a file and as a directory, while what
// lies beside it stays readable and nothing is changed.
//
// roadmap: F3.9f-AC3
func TestEveryListedEntryIsUnreadableAndItsNeighboursAreNot(t *testing.T) {
	requireLandlock(t)
	for _, shape := range []string{"files", "directories"} {
		t.Run(shape, func(t *testing.T) {
			home, root := dirs(t)
			var refused []string
			for _, entry := range credentialEntries {
				path := filepath.Join(home, entry)
				if shape == "directories" {
					path = filepath.Join(path, "deep", "secret")
				}
				refused = append(refused, put(t, path))
			}
			var readable []string
			for _, name := range []string{
				".gitconfig", ".ssh-notes", ".netrc.example", "project/main.go", ".config/git/config",
				".config/ghost", ".local/share/other/data", ".local/bin/tool", "snap/firefox/common/other", "snap/other",
			} {
				readable = append(readable, put(t, filepath.Join(home, name)))
			}
			readable = append(readable, put(t, filepath.Join(home, "..", "beside-home")), put(t, filepath.Join(root, "own")), "/etc/hostname")
			requireReads(t, home, root, readable, refused)
			for _, path := range refused {
				if content, err := os.ReadFile(path); err != nil || string(content) != "content of "+filepath.Base(path) {
					t.Errorf("%s changed: %q %v", path, content, err)
				}
			}
		})
	}
}

// Names stay visible; only the content is refused.
func TestNamesOfListedFilesStayVisible(t *testing.T) {
	requireLandlock(t)
	home, root := dirs(t)
	put(t, filepath.Join(home, ".ssh", "id_test"))
	got := runLimited(t, shellCommand(root, `ls "$1"`, filepath.Join(home, ".ssh")), checkLimits(home, root))
	if got.await != nil || got.output != "id_test\n" {
		t.Fatalf("await %v, output %q", got.await, got.output)
	}
}

// A linked entry covers what it leads to, by both paths, and an entry below a
// linked directory is found where it really is.
//
// roadmap: F3.9f-AC3
func TestLinkedEntriesCoverTheirTargets(t *testing.T) {
	requireLandlock(t)
	home, root := dirs(t)
	data := filepath.Join(filepath.Dir(home), "data")
	aws := put(t, filepath.Join(data, "aws-real", "credentials"))
	link(t, filepath.Join(data, "aws-real"), filepath.Join(home, ".aws"))
	netrc := put(t, filepath.Join(home, "dotfiles", "netrc"))
	link(t, "dotfiles/netrc", filepath.Join(home, ".netrc"))
	gcloud := put(t, filepath.Join(data, "config", "gcloud", "key"))
	link(t, "../data/config", filepath.Join(home, ".config"))
	token := put(t, filepath.Join(data, "token-end"))
	link(t, filepath.Join(data, "token-middle"), filepath.Join(home, ".vault-token"))
	link(t, "token-end", filepath.Join(data, "token-middle"))
	readable := []string{
		put(t, filepath.Join(data, "beside")), put(t, filepath.Join(home, "dotfiles", "gitconfig")),
		put(t, filepath.Join(data, "config", "git")), link(t, "dotfiles/gitconfig", filepath.Join(home, ".gitconfig")),
	}
	refused := []string{
		aws, filepath.Join(home, ".aws", "credentials"), netrc, filepath.Join(home, ".netrc"),
		gcloud, filepath.Join(home, ".config", "gcloud", "key"), token, filepath.Join(home, ".vault-token"),
	}
	requireReads(t, home, root, readable, refused)
}

// No rule is made through a link: neither for a link beside the entries, nor by
// going through one that stands on the way to a listed place.
func TestRulesFollowNoLink(t *testing.T) {
	requireLandlock(t)
	home, root := dirs(t)
	put(t, filepath.Join(home, ".ssh", "id_test"))
	put(t, filepath.Join(home, ".netrc"))
	link(t, ".ssh", filepath.Join(home, "keys"))
	link(t, ".netrc", filepath.Join(home, "login"))
	link(t, ".ssh", filepath.Join(home, "snap")) // a link on the way to listed places
	link(t, ".", filepath.Join(home, "self"))
	link(t, home, filepath.Join(filepath.Dir(home), "home-again"))
	requireReads(t, home, root, nil, []string{
		filepath.Join(home, ".ssh", "id_test"), filepath.Join(home, "keys", "id_test"), filepath.Join(home, "login"),
		filepath.Join(home, "self", ".netrc"), filepath.Join(filepath.Dir(home), "home-again", ".ssh", "id_test"),
	})
}

// A rule belongs to a file, not to a name: a second name beside a listed file
// gets none.
func TestSecondNameOfAListedFileGetsNoRule(t *testing.T) {
	requireLandlock(t)
	home, root := dirs(t)
	netrc := put(t, filepath.Join(home, ".netrc"))
	again := filepath.Join(home, "netrc-again")
	above := filepath.Join(filepath.Dir(home), "netrc-above")
	for _, name := range []string{again, above} {
		if err := os.Link(netrc, name); err != nil {
			t.Fatal(err)
		}
	}
	requireReads(t, home, root, []string{put(t, filepath.Join(home, "other"))}, []string{netrc, again, above})
}

func TestEntryThatLeadsToAHarmlessDeviceTakesNothingAway(t *testing.T) {
	requireLandlock(t)
	home, root := dirs(t)
	link(t, "/dev/null", filepath.Join(home, ".npmrc"))
	requireReads(t, home, root, []string{"/dev/null", filepath.Join(home, ".npmrc")}, nil)
}

func TestEntryThatCannotBeResolvedStartsNothing(t *testing.T) {
	requireLandlock(t)
	home, root := dirs(t)
	link(t, ".kube", filepath.Join(home, ".kube"))
	requireNoStart(t, root, checkLimits(home, root), ".kube")
}

// Listed places that do not exist at the start, and files that are replaced
// while the command runs, cannot be read. The command waits on its input, so
// the order does not depend on time.
//
// roadmap: F3.9f-AC3
func TestEntriesThatAppearOrAreReplacedAfterTheStart(t *testing.T) {
	requireLandlock(t)
	home, root := dirs(t)
	netrc := put(t, filepath.Join(home, ".netrc"))
	key := put(t, filepath.Join(home, ".ssh", "id_test"))
	beside := put(t, filepath.Join(home, "project", "kept"))
	link(t, filepath.Join(filepath.Dir(home), "later", "npmrc"), filepath.Join(home, ".npmrc"))
	missing := filepath.Join(home, ".docker", "config.json")
	linked := filepath.Join(filepath.Dir(home), "later", "npmrc")
	inSibling := filepath.Join(home, "project", "new")
	direct := filepath.Join(home, "new-in-home")
	paths := []string{netrc, key, missing, linked, direct, beside, inSibling}
	command := shellCommand(root, "echo ready; read go; "+readScript, paths...)
	input, output, start := startWaiting(t, command, checkLimits(home, root))
	defer func() { _ = start.Close() }()
	replace(t, netrc, filepath.Join(home, "netrc.new"))
	replace(t, key, filepath.Join(filepath.Dir(home), "key.new"))
	for _, path := range []string{missing, linked, direct, inSibling} {
		put(t, path)
	}
	if _, err := io.WriteString(input, "go\n"); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(output)
	if err := errors.Join(err, command.Wait()); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("refused %s\nrefused %s\nrefused %s\nrefused %s\nrefused %s\nread %s\nread %s\n", netrc, key, missing, linked, direct, beside, inSibling)
	if string(got) != want {
		t.Errorf("got:\n%swant:\n%s", got, want)
	}
}

// startWaiting starts a command that prints "ready" and then waits for a line.
func startWaiting(t *testing.T, command *exec.Cmd, limits Limits) (io.Writer, *bufio.Reader, *Start) {
	t.Helper()
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	start, err := Confine(command, limits)
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := start.Await(); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(output)
	if line, err := reader.ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("%q, %v", line, err)
	}
	return input, reader, start
}

// replace saves path the way many programs do: a new file, then a rename.
func replace(t *testing.T, path, temporary string) {
	t.Helper()
	put(t, temporary)
	if err := os.Rename(temporary, path); err != nil {
		t.Fatal(err)
	}
}

// roadmap: F3.9f-AC3
func TestUnusableHOMEStartsNothing(t *testing.T) {
	requireLandlock(t)
	home, root := dirs(t)
	file := put(t, filepath.Join(home, "file"))
	for name, c := range map[string]struct{ home, reason string }{
		"unset":    {"", "HOME is not set"},
		"relative": {"home", "not an absolute path"},
		"missing":  {filepath.Join(home, "nobody"), "does not lead to a directory"},
		"a file":   {file, "does not lead to a directory"},
	} {
		t.Run(name, func(t *testing.T) {
			requireNoStart(t, root, checkLimits(c.home, root), c.reason)
		})
	}
}

func TestLinkedHOMEIsResolved(t *testing.T) {
	requireLandlock(t)
	home, root := dirs(t)
	key := put(t, filepath.Join(home, ".ssh", "id_test"))
	linked := link(t, home, filepath.Join(filepath.Dir(home), "linked"))
	requireReads(t, linked, root, []string{put(t, filepath.Join(home, "other"))},
		[]string{key, filepath.Join(linked, ".ssh", "id_test")})
}

// A directory the command is given may neither contain nor lie below a listed
// place, existing or not.
//
// roadmap: F3.9f-AC3
func TestDirectoryThatOverlapsTheListStartsNothing(t *testing.T) {
	requireLandlock(t)
	home, root := dirs(t)
	data := filepath.Join(filepath.Dir(home), "data")
	put(t, filepath.Join(data, "aws", "inner", "f"))
	link(t, filepath.Join(data, "aws"), filepath.Join(home, ".aws"))
	for _, directory := range []string{".ssh/sub", "project", ".config"} {
		if err := os.MkdirAll(filepath.Join(home, directory), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, cwd := range map[string]string{
		"HOME itself": home, "above HOME": filepath.Dir(home), "a listed entry": filepath.Join(home, ".ssh"),
		"below an entry": filepath.Join(home, ".ssh", "sub"), "above a missing entry": filepath.Join(home, ".config"),
		"above a linked target": data, "below a linked target": filepath.Join(data, "aws", "inner"), "the root": "/",
	} {
		t.Run(name, func(t *testing.T) {
			limits := writesOnly(cwd)
			limits.Credentials = &CredentialLimit{Home: home}
			requireNoStart(t, cwd, limits, "of HOME")
		})
	}
	t.Run("a project in HOME", func(t *testing.T) {
		project := filepath.Join(home, "project")
		requireReads(t, home, project, []string{put(t, filepath.Join(project, "f"))}, nil)
	})
	t.Run("a granted directory", func(t *testing.T) {
		project := filepath.Join(home, "project")
		limits := checkLimits(home, project)
		limits.Writes = &WriteLimit{Root: home, Directories: []string{"."}, Cwd: project}
		requireNoStart(t, project, limits, "of HOME")
	})
	t.Run("the scratch directory", func(t *testing.T) {
		t.Setenv("TMPDIR", filepath.Join(home, ".ssh", "sub"))
		requireNoStart(t, root, checkLimits(home, root), ".ssh")
	})
}

// The write root can be another directory than the one the command starts in.
func TestWriteRootApartFromTheCommandsDirectory(t *testing.T) {
	requireLandlock(t)
	home, root := dirs(t)
	cwd := filepath.Join(root, "check")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	limits := checkLimits(home, root)
	limits.Writes = &WriteLimit{Root: root, Directories: []string{"out"}, Cwd: cwd}
	got := runLimited(t, shellCommand(cwd, `echo x > ../out/a && ! (echo x > here) 2>/dev/null && ! (echo x > ../stray) 2>/dev/null && cat ../out/a`), limits)
	if got.await != nil || got.err != nil || got.output != "x\n" {
		t.Fatalf("await %v, run %v, output %s", got.await, got.err, got.output)
	}
}

func TestWriteRootAndCommandDirectoryAreBothChecked(t *testing.T) {
	requireLandlock(t)
	_, root := dirs(t)
	cwd := filepath.Join(root, "check")
	other := resolvedPath(t, t.TempDir())
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	linked := link(t, other, filepath.Join(root, "linked"))
	for name, c := range map[string]struct {
		command, root, cwd string
	}{
		"command elsewhere":  {other, root, cwd},
		"linked check dir":   {linked, root, linked},
		"linked write root":  {cwd, linked, cwd},
		"relative write dir": {cwd, "check", cwd},
	} {
		t.Run(name, func(t *testing.T) {
			command := exec.Command("/bin/true")
			command.Dir = c.command
			if start, err := Confine(command, Limits{Writes: &WriteLimit{Root: c.root, Cwd: c.cwd}}); err == nil {
				_ = start.Close()
				t.Error("accepted")
			}
		})
	}
}

func TestManyEntriesBesideTheList(t *testing.T) {
	requireLandlock(t)
	home, root := dirs(t)
	for i := range 3000 {
		put(t, filepath.Join(home, fmt.Sprintf("file-%04d", i)))
	}
	requireReads(t, home, root,
		[]string{filepath.Join(home, "file-0000"), filepath.Join(home, "file-2999")},
		[]string{put(t, filepath.Join(home, ".netrc"))})
}

// What cannot be listed or reached gets no rule: it stays unreadable rather
// than making the start fail.
func TestDirectoryOnTheWayThatCannotBeListed(t *testing.T) {
	requireLandlock(t)
	testenv.RequireNonRootUser(t, "the directory must not be listable")
	home, root := dirs(t)
	beside := put(t, filepath.Join(filepath.Dir(home), "beside"))
	kept := put(t, filepath.Join(home, "kept"))
	locked := filepath.Join(home, ".config")
	if err := os.Mkdir(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	above := filepath.Dir(home)
	if err := os.Chmod(above, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = errors.Join(os.Chmod(above, 0o700), os.Chmod(locked, 0o700)) })
	requireReads(t, home, root, []string{kept}, []string{beside})
}

// Neither a file the runner holds open, nor the runner's own view of the
// system, gives a check a listed file.
func TestListedFileIsNotReachedThroughTheRunner(t *testing.T) {
	requireLandlock(t)
	home, root := dirs(t)
	key := put(t, filepath.Join(home, ".ssh", "id_test"))
	file, err := os.Open(key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	inherited, err := unix.FcntlInt(file.Fd(), unix.F_DUPFD, 40) // without close-on-exec
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(inherited) }()
	requireReads(t, home, root, nil, []string{
		fmt.Sprintf("/proc/self/fd/%d", inherited), fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), inherited),
		fmt.Sprintf("/proc/%d/root%s", os.Getpid(), key),
	})
}

// A helper whose read rules left HOME readable does not become the command.
func TestProofOfTheReadRestrictionFailsWhereNothingIsRestricted(t *testing.T) {
	requireLandlock(t)
	home, root := dirs(t)
	s, err := newShield(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.prepareProof(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.proof.Close() }()
	directory, err := unix.Open(root, directoryFlags, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(directory) }()
	if err := s.verify(directory); err == nil || !strings.Contains(err.Error(), "not refused") {
		t.Fatalf("err = %v", err)
	}
	entries, err := fs.ReadDir(os.DirFS(home), ".")
	if err != nil || len(entries) != 0 {
		t.Errorf("the proof left %v in HOME, %v", entries, err)
	}
}

// The whole profile together: no network, held writes, held reading.
//
// roadmap: F3.9f-AC1
// roadmap: F3.9f-AC2
func TestCheckProfileHoldsNetworkWritesAndReading(t *testing.T) {
	requireLandlock(t)
	requireNetworkNamespaces(t)
	home, root := dirs(t)
	key := put(t, filepath.Join(home, ".ssh", "id_test"))
	limits := checkLimits(home, root)
	limits.Offline = true
	seen, _ := lookWith(t, root, limits, listeners(t))
	requireOffline(t, seen)
	requirePowerless(t, seen)
	script := `echo x > own && echo y > "$TMPDIR/t" && cat "$TMPDIR/t" own && ! cat "$1" 2>/dev/null && ! (echo x > "$2") 2>/dev/null && exit 3`
	stray := filepath.Join(home, "stray")
	got := runLimited(t, shellCommand(root, script, key, stray), limits)
	var exit *exec.ExitError
	if got.await != nil || !errors.As(got.err, &exit) || exit.ExitCode() != 3 || got.output != "y\nx\n" {
		t.Fatalf("await %v, run %v, output %q", got.await, got.err, got.output)
	}
	if exists(stray) || exists(got.base) {
		t.Errorf("left behind: stray %v, scratch %v", exists(stray), exists(got.base))
	}
}
