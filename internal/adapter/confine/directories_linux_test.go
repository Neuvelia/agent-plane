package confine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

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
	t.Run("the scratch directory below the list", func(t *testing.T) {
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

// The write proof is made with a credential limit as well: with the runner's
// temporary directory inside a granted one, nothing would be shown.
func TestScratchDirectoryInsideAGrantedDirectoryStartsNothing(t *testing.T) {
	requireLandlock(t)
	home, root := dirs(t)
	t.Setenv("TMPDIR", root)
	got := runLimited(t, shellCommand(root, "echo started"), checkLimits(home, root))
	if got.confined || got.await == nil || !strings.Contains(got.await.Error(), "may lie inside one of them") || strings.Contains(got.output, "started") {
		t.Fatalf("confined %v, await %v, output %s", got.confined, got.await, got.output)
	}
}

// holdOnItsOwnThread restricts a thread that ends with the call.
func holdOnItsOwnThread(t *testing.T, s *shield, granted string) error {
	t.Helper()
	directories := make([]int, 2)
	for i := range directories {
		directory := filepath.Join(granted, fmt.Sprint(i))
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
		fd, err := unix.Open(directory, directoryFlags, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = unix.Close(fd) }()
		directories[i] = fd
	}
	answer := make(chan error)
	go func() {
		runtime.LockOSThread() // never unlocked: the thread ends here
		answer <- s.hold(directories[:1], directories[1])
	}()
	return <-answer
}

// Rules that leave a place of the list out of account restrict writing as they
// should, and only the read proof can tell. Each place is made readable in turn,
// after the proof was prepared for the right list.
func TestRulesThatLeaveAPlaceReadableDoNotPassTheProof(t *testing.T) {
	requireLandlock(t)
	for name, drop := range map[string]func(s *shield){
		"the whole list": func(s *shield) { s.places, s.identities = nil, nil },
		"one listed directory": func(s *shield) {
			s.places = slices.DeleteFunc(s.places, func(p place) bool { return p.entry == ".ssh" })
			s.identities = nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			home, root := dirs(t)
			put(t, filepath.Join(home, ".ssh", "id_test"))
			s, err := newShield(home)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.prepareProof(); err != nil {
				t.Fatal(err)
			}
			drop(s)
			if err := holdOnItsOwnThread(t, s, root); err == nil || !strings.Contains(err.Error(), "was not refused") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

// The proof fails where nothing is restricted, and leaves nothing behind in the
// directories it uses.
func TestProofOfTheReadRestrictionFailsWhereNothingIsRestricted(t *testing.T) {
	requireLandlock(t)
	home, root := dirs(t)
	listed := filepath.Join(home, ".config", "gh")
	if err := os.MkdirAll(listed, 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := newShield(home)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeAll(s.proofs) }()
	if err := s.prepareProof(); err != nil {
		t.Fatal(err)
	}
	if len(s.proofs) < 4 { // HOME twice, .config and .config/gh
		t.Errorf("%d proofs", len(s.proofs))
	}
	directory, err := unix.Open(root, directoryFlags, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(directory) }()
	if err := s.verify(directory); err == nil || !strings.Contains(err.Error(), "not refused") {
		t.Fatalf("err = %v", err)
	}
	for directory, want := range map[string]int{home: 1, filepath.Dir(listed): 1, listed: 0} {
		if entries, err := fs.ReadDir(os.DirFS(directory), "."); err != nil || len(entries) != want {
			t.Errorf("the proof left %v, %v", entries, err)
		}
	}
}
