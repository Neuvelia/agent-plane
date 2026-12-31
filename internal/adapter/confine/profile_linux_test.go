package confine

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// The probe makes the helper prove the limits and become only a shell that does
// nothing: never this binary, which, started as a command, leaves a mark in the
// granted directory.
//
// roadmap: F3.9f-AC4
func TestProfileProbeStartsNoCommandAndWritesNothing(t *testing.T) {
	requireLandlock(t)
	requireNetworkNamespaces(t)
	home, root := dirs(t)
	scratch := t.TempDir()
	t.Setenv("TMPDIR", scratch)
	// A helper that became this binary would leave the mark.
	mark := filepath.Join(root, "mark")
	t.Setenv(roleVariable, roleMark)
	t.Setenv(markVariable, mark)
	noChildLeft(t)
	for _, directory := range []string{root, ""} {
		if err := ProfileAvailable(context.Background(), home, directory); err != nil {
			t.Fatalf("directory %q: %v", directory, err)
		}
	}
	noChildLeft(t)
	for _, directory := range []string{home, root, scratch} {
		if entries, err := os.ReadDir(directory); err != nil || len(entries) != 0 {
			t.Errorf("the probe left %v, %v", entries, err)
		}
	}
}

func TestProfileProbeRefusesWhatALaunchRefuses(t *testing.T) {
	requireLandlock(t)
	requireNetworkNamespaces(t)
	home, root := dirs(t)
	linked := link(t, root, filepath.Join(home, "linked"))
	for name, c := range map[string]struct{ home, directory, reason string }{
		"no HOME":           {"", root, "HOME is not set"},
		"directory is HOME": {home, home, "of HOME"},
		"linked directory":  {home, linked, "open the node's directory"},
		"no directory":      {home, filepath.Join(root, "missing"), "open the node's directory"},
	} {
		t.Run(name, func(t *testing.T) {
			err := ProfileAvailable(context.Background(), c.home, c.directory)
			if err == nil || !strings.Contains(err.Error(), c.reason) || strings.Contains(err.Error(), home) {
				t.Fatalf("err = %v, want %q and no path of HOME", err, c.reason)
			}
		})
	}
}

// The probe is held to the write limit of a start, so it finds what a start finds:
// here a temporary directory that lies inside the granted one.
func TestProfileProbeUsesTheWriteLimitOfAStart(t *testing.T) {
	requireLandlock(t)
	requireNetworkNamespaces(t)
	home, root := dirs(t)
	t.Setenv("TMPDIR", root)
	err := ProfileAvailable(context.Background(), home, root)
	if err == nil || !strings.Contains(err.Error(), "may lie inside one of them") {
		t.Fatalf("err = %v", err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Errorf("the probe left %v, %v", entries, err)
	}
}

// A system can accept every limit and still refuse the exec that follows, as
// Ubuntu 24.04 did (#735), so the probe runs a command. Here the shell lies on
// the credential list through a link, which refuses exactly that exec.
//
// roadmap: F3.9f-AC4
func TestProfileProbeRefusesWhereNoCommandCanBeExecuted(t *testing.T) {
	requireLandlock(t)
	requireNetworkNamespaces(t)
	home, root := dirs(t)
	shell, err := filepath.EvalSymlinks(probeShell)
	if err != nil {
		t.Fatal(err)
	}
	link(t, shell, filepath.Join(home, ".netrc"))
	noChildLeft(t)
	err = ProfileAvailable(context.Background(), home, root)
	if err == nil || !strings.Contains(err.Error(), "a confined command cannot be started: exec: permission denied") {
		t.Fatalf("err = %v", err)
	}
	noChildLeft(t)
}

func TestProfileProbeEndsWithItsContext(t *testing.T) {
	requireLandlock(t)
	requireNetworkNamespaces(t)
	home, root := dirs(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := ProfileAvailable(ctx, home, root); err == nil {
		t.Fatal("a cancelled probe said yes")
	}
	noChildLeft(t)
}

func TestCredentialLimitNeedsAWriteLimit(t *testing.T) {
	command := exec.Command("/bin/true")
	for _, limits := range []Limits{
		{Credentials: &CredentialLimit{Home: "/h"}},
		{Credentials: &CredentialLimit{Home: "/h"}, Offline: true},
	} {
		if _, err := Confine(command, limits); err == nil {
			t.Error("accepted")
		}
	}
	text := `{"path":"L2Jpbi90cnVl","args":["dHJ1ZQ=="],"env":[],"grants":0,"offline":true,"credentials":{"home":"L2g="}}`
	if request, err := readLaunch(strings.NewReader(text)); err == nil {
		t.Errorf("the helper accepted %+v", request)
	}
}

// A Shell step is held by the same rules as before the credential limit: the
// request names no credentials, and the rules handle no reading.
func TestRuleSetOfAShellStepIsUnchanged(t *testing.T) {
	for abi, want := range map[int]rights{
		3: {handled: 0x7ff2, directory: 0x77b2, device: 0x4002},
		5: {handled: 0xfff2, directory: 0x77b2, device: 0xc002},
		7: {handled: 0xfff2, directory: 0x77b2, device: 0xc002},
	} {
		if got := writeLimitRights(abi); got != want {
			t.Errorf("version %d: %#x", abi, got)
		}
		reading := writeLimitRights(abi).protectingReads()
		if reading.handled != want.handled|unix.LANDLOCK_ACCESS_FS_READ_FILE || reading.directory != want.directory|unix.LANDLOCK_ACCESS_FS_READ_FILE {
			t.Errorf("version %d with reading: %#x", abi, reading)
		}
	}
}

func TestLaunchRequestOfAShellStepIsUnchanged(t *testing.T) {
	requireLandlock(t)
	root := resolvedPath(t, t.TempDir())
	command := exec.Command("/bin/true")
	command.Dir = root
	start, err := Confine(command, writesOnly(root, "."))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = start.Close() }()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(start.request, &fields); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(fields)); !slices.Equal(got, []string{"args", "env", "grants", "path"}) {
		t.Errorf("the request holds %v", got)
	}
}

// A Shell step still reads what it read before: the list does not concern it.
func TestShellStepStillReadsTheCredentialList(t *testing.T) {
	requireLandlock(t)
	home, root := dirs(t)
	key := put(t, filepath.Join(home, ".ssh", "id_test"))
	got := runLimited(t, shellCommand(root, `cat "$1"`, key), writesOnly(root, "."))
	if got.await != nil || got.err != nil || got.output != "content of id_test" {
		t.Fatalf("await %v, run %v, output %s", got.await, got.err, got.output)
	}
}

// A kernel without Landlock, or with a version that leaves a right out, is not
// used.
func TestKernelThatCannotHoldIsNotUsed(t *testing.T) {
	for _, c := range []struct {
		abi   int
		errno unix.Errno
		ok    bool
	}{{0, unix.ENOSYS, false}, {0, unix.EOPNOTSUPP, false}, {1, 0, false}, {2, 0, false}, {3, 0, true}, {7, 0, true}} {
		if _, err := usableABI(c.abi, c.errno); (err == nil) != c.ok {
			t.Errorf("usableABI(%d, %v) = %v", c.abi, c.errno, err)
		}
	}
}
