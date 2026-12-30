package confine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

// insideVariable marks a test that runs again in a mount namespace of its own.
const insideVariable = "TARMIND_CONFINE_TEST_INSIDE"

// inOwnMounts runs the calling test a second time as root of new user and mount
// namespaces, where it can mount without changing anything on the machine, and
// reports true there.
func inOwnMounts(t *testing.T) bool {
	t.Helper()
	requireLandlock(t)
	if os.Getenv(insideVariable) != "" {
		if err := unix.Mount("none", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
			t.Fatal(err)
		}
		return true
	}
	testenv.RequireNamespacePowers(t)
	command := inNewNamespace("", append(os.Environ(), insideVariable+"=1"))
	command.Args = append(command.Args, "-test.run=^"+t.Name()+"$", "-test.v")
	command.SysProcAttr.Cloneflags |= unix.CLONE_NEWNS
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v:\n%s", err, output)
	}
	return false
}

func mountAt(t *testing.T, source, target, kind string, flags uintptr, options string) {
	t.Helper()
	if err := unix.Mount(source, target, kind, flags, options); err != nil {
		t.Fatalf("mount %s: %v", target, err)
	}
	t.Cleanup(func() { _ = unix.Unmount(target, unix.MNT_DETACH) })
}

func bind(t *testing.T, source, target string) string {
	t.Helper()
	mountAt(t, source, target, "", unix.MS_BIND, "")
	return target
}

func directory(t *testing.T, elements ...string) string {
	t.Helper()
	path := filepath.Join(elements...)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// disk is a file system of its own that holds a HOME with listed files.
type disk struct {
	base, point, home, root string
}

func newDisk(t *testing.T) disk {
	t.Helper()
	base := resolvedPath(t, t.TempDir())
	d := disk{base: base, point: directory(t, base, "disk"), root: directory(t, base, "work")}
	mountAt(t, "none", d.point, "tmpfs", 0, "")
	d.home = directory(t, d.point, "home")
	for _, name := range []string{".ssh/keys/id_test", ".ssh/id_test", ".netrc", ".config/gh/hosts.yml", ".config/tool/settings", "project/main.go"} {
		put(t, filepath.Join(d.home, name))
	}
	return d
}

// secrets are the listed files below a path of HOME; plain are others there.
func secrets(home string) []string {
	return []string{
		filepath.Join(home, ".ssh", "keys", "id_test"), filepath.Join(home, ".ssh", "id_test"), filepath.Join(home, ".netrc"),
		filepath.Join(home, ".config", "gh", "hosts.yml"),
	}
}

func plain(home string) []string {
	return []string{filepath.Join(home, ".config", "tool", "settings"), filepath.Join(home, "project", "main.go")}
}

// A listed file is refused by each path that leads to it, and what lies beside
// it stays readable by each.
//
// roadmap: F3.9f-AC3
func TestFurtherMountsOfAListedPlaceAreUnreadable(t *testing.T) {
	if !inOwnMounts(t) {
		return
	}
	for name, layout := range map[string]func(t *testing.T, d disk) (readable, refused []string){
		"the file system below an ordinary directory": func(t *testing.T, d disk) ([]string, []string) {
			again := filepath.Join(bind(t, d.point, directory(t, d.base, "mnt", "a", "distro")), "home")
			return plain(again), secrets(again)
		},
		"HOME beside a directory on the way": func(t *testing.T, d disk) ([]string, []string) {
			again := bind(t, d.home, directory(t, d.base, "home-again"))
			return plain(again), secrets(again)
		},
		"a directory on the way beside another one": func(t *testing.T, d disk) ([]string, []string) {
			again := bind(t, filepath.Join(d.home, ".config"), directory(t, d.base, "config-again"))
			return []string{filepath.Join(again, "tool", "settings")}, []string{filepath.Join(again, "gh", "hosts.yml")}
		},
		"a listed directory and a part of it": func(t *testing.T, d disk) ([]string, []string) {
			whole := bind(t, filepath.Join(d.home, ".ssh"), directory(t, d.base, "mnt", "whole"))
			part := bind(t, filepath.Join(d.home, ".ssh", "keys"), directory(t, d.base, "mnt", "part"))
			return []string{put(t, filepath.Join(d.base, "mnt", "beside"))},
				[]string{filepath.Join(whole, "id_test"), filepath.Join(whole, "keys", "id_test"), filepath.Join(part, "id_test")}
		},
		"a listed file, replaced since": func(t *testing.T, d disk) ([]string, []string) {
			again := bind(t, filepath.Join(d.home, ".netrc"), put(t, filepath.Join(d.base, "mnt", "netrc")))
			replace(t, filepath.Join(d.home, ".netrc"), filepath.Join(d.home, "netrc.new"))
			return nil, []string{again}
		},
		"a mount in a listed directory": func(t *testing.T, d disk) ([]string, []string) {
			vault := put(t, filepath.Join(d.base, "vault", "key"))
			again := bind(t, filepath.Dir(vault), directory(t, d.home, ".ssh", "more"))
			return nil, []string{vault, filepath.Join(again, "key")}
		},
		"a listed directory that another mount hides": func(t *testing.T, d disk) ([]string, []string) {
			again := filepath.Join(bind(t, d.point, directory(t, d.base, "mnt", "distro")), "home")
			mountAt(t, "none", filepath.Join(d.home, ".ssh"), "tmpfs", 0, "")
			put(t, filepath.Join(d.home, ".ssh", "id_test"))
			put(t, filepath.Join(d.home, ".ssh", "keys", "id_test"))
			return plain(again), secrets(again)
		},
		"a further mount that is hidden": func(t *testing.T, d disk) ([]string, []string) {
			outer := directory(t, d.base, "mnt")
			bind(t, d.point, directory(t, outer, "distro"))
			mountAt(t, "none", outer, "tmpfs", 0, "")
			return []string{put(t, filepath.Join(outer, "seen"))}, nil
		},
		"two mounts on one directory": func(t *testing.T, d disk) ([]string, []string) {
			target := directory(t, d.base, "mnt", "twice")
			bind(t, filepath.Join(d.home, "project"), target)
			bind(t, d.home, target)
			return plain(target), secrets(target)
		},
		"names with blanks and backslashes": func(t *testing.T, d disk) ([]string, []string) {
			again := filepath.Join(bind(t, d.point, directory(t, d.base, "a b\\040\tc#d", "e")), "home")
			return plain(again), secrets(again)
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDisk(t)
			readable, refused := layout(t, d)
			requireReads(t, d.home, d.root, append(readable, plain(d.home)...), append(refused, secrets(d.home)...))
		})
	}
}

// HOME lies on an overlay, and its layers are visible elsewhere. A kernel that
// makes no file without a name there cannot prove the rules, so nothing starts.
func TestLayersOfAnOverlayThatHoldsHOMEAreUnreadable(t *testing.T) {
	if !inOwnMounts(t) {
		return
	}
	d := newDisk(t)
	upper, work, merged := directory(t, d.base, "upper"), directory(t, d.base, "wrk"), directory(t, d.base, "merged")
	options := fmt.Sprintf("lowerdir=%s,upperdir=%s,workdir=%s,userxattr", d.home, upper, work)
	if err := unix.Mount("overlay", merged, "overlay", 0, options); err != nil {
		t.Skipf("no overlay in a user namespace here: %v", err)
	}
	t.Cleanup(func() { _ = unix.Unmount(merged, unix.MNT_DETACH) })
	added := put(t, filepath.Join(merged, ".aws", "credentials"))
	refused := append(secrets(merged), added, filepath.Join(upper, ".aws", "credentials"))
	t.Run("HOME on the overlay", func(t *testing.T) {
		unnamed, err := unix.Open(merged, unix.O_TMPFILE|unix.O_WRONLY|unix.O_CLOEXEC, 0o600)
		if err != nil {
			requireNoStart(t, d.root, checkLimits(merged, d.root), "no file can be made in HOME")
			return
		}
		_ = unix.Close(unnamed)
		requireReads(t, merged, d.root, append(plain(merged), plain(d.home)...), append(refused, secrets(d.home)...))
	})
	t.Run("an overlay over HOME", func(t *testing.T) {
		requireReads(t, d.home, d.root, append(plain(merged), plain(d.home)...), append(secrets(merged), secrets(d.home)...))
	})
}

// The layout of WSL2 with its desktop support: the whole file system a second
// time, read-only. The profile is available and the start is confined.
//
// roadmap: F3.9f-AC3
func TestReadOnlySecondMountKeepsTheProfileAvailable(t *testing.T) {
	if !inOwnMounts(t) {
		return
	}
	requireNetworkNamespaces(t)
	d := newDisk(t)
	again := bind(t, d.point, directory(t, d.base, "mnt", "wslg", "distro"))
	if err := unix.Mount("", again, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY, ""); err != nil {
		t.Fatal(err)
	}
	if err := ProfileAvailable(context.Background(), d.home, d.root); err != nil {
		t.Fatal(err)
	}
	again = filepath.Join(again, "home")
	requireReads(t, d.home, d.root, append(plain(again), plain(d.home)...), append(secrets(again), secrets(d.home)...))
	project := filepath.Join(d.home, "project")
	requireReads(t, d.home, project, append(plain(again), plain(d.home)...), append(secrets(again), secrets(d.home)...))
}

// A command's directory that is a listed place, or on the way to one, by another
// path starts nothing.
func TestDirectoryThatIsAFurtherMountOfTheListStartsNothing(t *testing.T) {
	if !inOwnMounts(t) {
		return
	}
	for name, source := range map[string]string{"on the way": ".config", "listed": ".ssh", "below it": ".ssh/keys", "HOME": "."} {
		t.Run(name, func(t *testing.T) {
			d := newDisk(t)
			cwd := bind(t, filepath.Join(d.home, source), directory(t, d.base, "mnt", "cwd"))
			requireNoStart(t, cwd, checkLimits(d.home, cwd), "of HOME")
		})
	}
	t.Run("a listed directory mounted in it", func(t *testing.T) {
		d := newDisk(t)
		bind(t, filepath.Join(d.home, ".ssh"), directory(t, d.root, "inner"))
		requireNoStart(t, d.root, checkLimits(d.home, d.root), ".ssh")
	})
}

func TestManyMountsStillStart(t *testing.T) {
	if !inOwnMounts(t) {
		return
	}
	d := newDisk(t)
	readable, refused := plain(d.home), secrets(d.home)
	for i := range 60 {
		bind(t, filepath.Join(d.home, "project"), directory(t, d.base, "mnt", fmt.Sprint("project-", i)))
		again := bind(t, d.home, directory(t, d.base, "mnt", fmt.Sprint("home-", i)))
		readable, refused = append(readable, plain(again)...), append(refused, secrets(again)...)
	}
	requireReads(t, d.home, d.root, readable, refused)
}

// No rule is made for a file that is a listed place or on the way to one, also
// when the mount table does not tell of it. Here the other paths are left out.
func TestSecondPathThatIsNotInTheMountTableGetsNoRule(t *testing.T) {
	if !inOwnMounts(t) {
		return
	}
	for name, source := range map[string]string{"HOME": ".", "on the way": ".config", "listed": ".ssh"} {
		t.Run(name, func(t *testing.T) {
			d := newDisk(t)
			again := bind(t, filepath.Join(d.home, source), directory(t, d.base, "again"))
			s, err := newShield(d.home)
			if err != nil {
				t.Fatal(err)
			}
			s.places = placesBelow(s.places, d.home)
			if err := holdOnItsOwnThread(t, s, d.root); err != nil {
				t.Fatalf("the rules open what they should not: %v", err)
			}
			if !exists(again) {
				t.Error("the second path is gone")
			}
		})
	}
}

// A granted directory is told apart by what it is as well, not by its path alone.
func TestGrantedDirectoryThatIsASecondPathIsRefused(t *testing.T) {
	if !inOwnMounts(t) {
		return
	}
	d := newDisk(t)
	again := bind(t, filepath.Join(d.home, ".config"), directory(t, d.base, "again"))
	s, err := newShield(d.home)
	if err != nil {
		t.Fatal(err)
	}
	s.places = placesBelow(s.places, d.home)
	fd, err := unix.Open(again, directoryFlags, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(fd) }()
	t.Chdir(d.root)
	if err := s.refuseDirectories([]int{fd}); err == nil {
		t.Error("accepted")
	}
}

func placesBelow(places []place, home string) []place {
	var kept []place
	for _, p := range places {
		if isBelow(p.path, home) {
			kept = append(kept, p)
		}
	}
	return kept
}

// onThreadWithoutProc calls do on a thread, which ends with the calling
// goroutine, that may read everything but /proc and write below writable.
func onThreadWithoutProc(writable string, do func() error) error {
	runtime.LockOSThread() // never unlocked
	fd, err := unix.Open(writable, directoryFlags, 0)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	s := &shield{places: []place{{"/proc", "/proc"}}, identities: map[fileIdentity]bool{}}
	if err := restrictReadsAndWrites([]int{fd}, s); err != nil {
		return err
	}
	return do()
}
