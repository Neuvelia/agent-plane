//go:build linux

package proctree

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// fakeStat is a stat line whose fields 6-21 hold their own number, so a wrong
// index is visible.
func fakeStat(comm string, pgrp int, start string) string {
	var middle strings.Builder
	for field := 6; field <= 21; field++ {
		fmt.Fprintf(&middle, "%d ", field)
	}
	return fmt.Sprintf("10 (%s) S 1 %d %s%s 23 24\n", comm, pgrp, middle.String(), start)
}

func TestStartTimeIsReadAfterTheCommandName(t *testing.T) {
	for _, comm := range []string{"sh", "a b", "a) S 1 2 3 (b", ") Z 9 9 9", "((", "line\nbreak)"} {
		if got, err := statStart(fakeStat(comm, 10, "987654")); err != nil || got != 987654 {
			t.Errorf("command name %q: start = %d, %v; want 987654", comm, got, err)
		}
	}
}

func TestAnUnreadableStartTimeIsAnError(t *testing.T) {
	for name, stat := range map[string]string{
		"empty":           "",
		"no command name": "10 S 1 10",
		"truncated":       "10 (sh) S 1 10 10",
		"not a number":    fakeStat("sh", 10, "x"),
		"negative":        fakeStat("sh", 10, "-1"),
	} {
		if got, err := statStart(stat); err == nil {
			t.Errorf("%s: start = %d; want an error", name, got)
		}
	}
}

func TestGroupListingReportsWhatItCannotRead(t *testing.T) {
	member := fakeStat("a) b", 10, "5")
	tests := []struct {
		name    string
		stats   map[string]string // pid -> stat line or marker (count_linux_test.go)
		wantErr bool
	}{
		{name: "others and vanished processes are skipped", stats: map[string]string{
			"10": member, "11": fakeStat("x", 11, "6"), "12": vanishedStat}},
		{name: "a process cannot be read", stats: map[string]string{"10": member, "12": unreadableStat}, wantErr: true},
		{name: "a line has no group", stats: map[string]string{"10": member, "12": "garbage"}, wantErr: true},
		{name: "a member has no start time", stats: map[string]string{"10": "10 (x) S 1 10 10"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeStats(t, root, tt.stats)
			members, err := groupProcesses(root, 10)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("members = %+v; want an error, not a partial list", members)
				}
				return
			}
			want := Process{Identity: Identity{PID: 10, Start: 5}, Group: 10, Live: true}
			if err != nil || len(members) != 1 || members[0] != want {
				t.Fatalf("members = %+v, %v; want %+v", members, err, want)
			}
		})
	}
	if _, err := groupProcesses(filepath.Join(t.TempDir(), "missing"), 10); err == nil {
		t.Fatal("an unreadable process table must be an error")
	}
}

const (
	plainProcMount  = "22 28 0:21 / /proc rw,relatime shared:12 - proc proc rw\n"
	hidingProcMount = "22 28 0:21 / /proc rw,relatime - proc proc rw,gid=5,hidepid=invisible\n"
)

// fakeProc is a procfs root whose reader has the process id self.
func fakeProc(t *testing.T, self int, mountinfo string, stats map[string]string) string {
	t.Helper()
	root := t.TempDir()
	writeStats(t, root, stats)
	own := filepath.Join(root, strconv.Itoa(self))
	if err := os.MkdirAll(own, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(own, "mountinfo"), []byte(mountinfo), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(strconv.Itoa(self), filepath.Join(root, "self")); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestAProcOfAnotherPIDNamespaceIsRefused(t *testing.T) {
	stats := map[string]string{"10": fakeStat("sh", 10, "5")}
	own := fakeProc(t, os.Getpid(), plainProcMount, stats)
	if _, err := readProcess(own, 10); err != nil {
		t.Fatalf("fixture: readProcess in our own namespace: %v", err)
	}
	if _, err := groupMembers(own, 10); err != nil {
		t.Fatalf("fixture: groupMembers in our own namespace: %v", err)
	}
	foreign := fakeProc(t, os.Getpid()+1, plainProcMount, stats)
	_, hostErr := readHost(foreign)
	_, processErr := readProcess(foreign, 10)
	_, groupErr := groupMembers(foreign, 10)
	for name, err := range map[string]error{"host": hostErr, "process": processErr, "group": groupErr} {
		if err == nil || errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrNoProcess) {
			t.Errorf("%s: error = %v; want the namespace refused", name, err)
		}
	}
}

func TestAProcThatMayHideProcessesIsRefused(t *testing.T) {
	for name, tt := range map[string]struct {
		mountinfo string
		wantErr   bool
	}{
		"plain":                    {mountinfo: "28 1 8:1 / / rw - ext4 /dev/sda rw\n" + plainProcMount},
		"hidden elsewhere only":    {mountinfo: plainProcMount + "9 8 0:4 / /jail/proc rw - proc proc rw,hidepid=2\n"},
		"by name":                  {mountinfo: hidingProcMount, wantErr: true},
		"by number":                {mountinfo: "22 28 0:21 / /proc rw - proc proc rw,hidepid=1\n", wantErr: true},
		"one of two mounts hides":  {mountinfo: hidingProcMount + plainProcMount, wantErr: true},
		"no procfs on /proc":       {mountinfo: "22 28 0:21 / /proc rw - tmpfs tmpfs rw\n", wantErr: true},
		"unreadable mount options": {mountinfo: "garbage", wantErr: true},
	} {
		if err := checkProcMounts(tt.mountinfo); (err != nil) != tt.wantErr {
			t.Errorf("%s: error = %v; want error %v", name, err, tt.wantErr)
		}
	}
	root := fakeProc(t, os.Getpid(), hidingProcMount, map[string]string{"10": fakeStat("sh", 10, "5")})
	if members, err := groupMembers(root, 10); err == nil {
		t.Fatalf("members = %+v; want an error, as others may be hidden", members)
	}
}

func TestAProcessThatEndsWhileItIsReadHasVanished(t *testing.T) {
	for _, errno := range []syscall.Errno{syscall.ENOENT, syscall.ESRCH} {
		if !vanished(&fs.PathError{Op: "read", Path: "/proc/10/stat", Err: errno}) {
			t.Errorf("%v must count as vanished", errno)
		}
	}
	if vanished(&fs.PathError{Op: "read", Path: "/proc/10/stat", Err: syscall.EACCES}) {
		t.Error("an unreadable process must not count as vanished")
	}
}

// The group has a live member all along. Terminate may believe it is gone when
// the process table cannot be read completely; Empty and the record must not.
func TestEmptyNeedsACompleteProcessTable(t *testing.T) {
	zombie := strings.Replace(fakeStat("sh", 10, "5"), ") S ", ") Z ", 1)
	live := fakeStat("sh", 10, "6")
	tests := []struct {
		name  string
		self  int
		mount string
		stats map[string]string
		want  bool
	}{
		{name: "only zombies", stats: map[string]string{"10": zombie}, want: true},
		{name: "a live member", stats: map[string]string{"10": zombie, "11": live}},
		{name: "an unreadable process", stats: map[string]string{"10": zombie, "11": unreadableStat}},
		{name: "processes may be hidden", mount: hidingProcMount, stats: map[string]string{"10": zombie}},
		{name: "another namespace", self: os.Getpid() + 1, stats: map[string]string{"10": zombie}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := fakeProc(t, cmp.Or(tt.self, os.Getpid()), cmp.Or(tt.mount, plainProcMount), tt.stats)
			// The main thread's own task list, so that Z means the whole process.
			writeTasks(t, filepath.Join(root, "10"), map[string]string{"10": zombie})
			recorder := &fakeRecorder{}
			tree, r := startRecorded(t, recorder, "hold")
			readReadyPID(t, r)
			t.Cleanup(func() { _ = tree.cmd.Process.Kill() })
			tree.onlyZombies = func(int) bool { return onlyZombiesIn(root, 10) }
			tree.gone = true // what Terminate concludes from a table it cannot read
			out, err := tree.Terminate(context.Background(), Policy{Grace: testGrace})
			if err != nil || out.Method != MethodAlreadyExited {
				t.Fatalf("Terminate = %+v, %v; want its answer unchanged", out, err)
			}
			if got := tree.Empty(); got != tt.want {
				t.Fatalf("Empty = %v; want %v", got, tt.want)
			}
			if tt.want {
				recorder.only(t, "starting", "started", "ended")
			} else {
				recorder.only(t, "starting", "started")
			}
		})
	}
}

// A process whose main thread alone exited still runs (ADR-0059).
func TestAProcessWhoseMainThreadExitedIsLive(t *testing.T) {
	tree, r := startHelper(t, "exit-main-thread")
	pid := readReadyPID(t, r)
	t.Cleanup(func() { _ = tree.cmd.Process.Kill() })
	waitMainThreadExited(t, pid)
	if process := mustRead(t, pid); !process.Live || process.Start == 0 {
		t.Fatalf("process = %+v; want it live with a start time", process)
	}
}

func TestHostNamesThePIDNamespace(t *testing.T) {
	host, err := ReadHost()
	if err != nil {
		t.Fatal(err)
	}
	link, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("pid:[%d]", host.PIDNamespace); link != want {
		t.Fatalf("namespace %q; want %q", want, link)
	}
}
