//go:build linux

package proctree

import (
	"cmp"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// The leader starts a process that starts a daemon and exits at once. Until the
// daemon is killed below it lives, so "empty" is wrong whenever it is said.
func TestEmptySeesADaemonStartedDuringTheScan(t *testing.T) {
	const rounds = 200
	wrong := 0
	for range rounds {
		recorder := &fakeRecorder{}
		tree, err := StartRecorded(exec.Command("/bin/sh", "-c", "(sleep 1000 &) &"), nil, recorder)
		if err != nil {
			t.Fatal(err)
		}
		waitErr := tree.Wait()
		empty := tree.Empty()
		// The daemon holds the group id, so this reaches only our group.
		killErr := syscall.Kill(-tree.pgid, syscall.SIGKILL)
		if waitErr != nil || killErr != nil {
			t.Fatalf("fixture: Wait %v, killing the daemon %v", waitErr, killErr)
		}
		if empty {
			wrong++
		}
	}
	if wrong > 0 {
		t.Fatalf("Empty was true in %d of %d rounds while the daemon lived", wrong, rounds)
	}
}

// raceMember makes the stat of process 10 a FIFO. A reader blocks on it after
// the listing, so duringScan runs at exactly that point of every scan; then the
// reader gets the line of a zombie.
func raceMember(t *testing.T, root string, duringScan func(scan int)) {
	t.Helper()
	zombie := strings.Replace(fakeStat("sh", 10, "5"), ") S ", ") Z ", 1)
	writeTasks(t, filepath.Join(root, "10"), map[string]string{"10": zombie})
	stat := filepath.Join(root, "10", "stat")
	if err := syscall.Mkfifo(stat, 0o600); err != nil {
		t.Fatal(err)
	}
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for scan := 1; ; scan++ {
			w, err := os.OpenFile(stat, os.O_WRONLY, 0) // blocks until a reader opens
			if err != nil {
				t.Error(err)
				return
			}
			select {
			case <-stop:
				w.Close()
				return
			default:
			}
			// The next scan gets a new FIFO, so a round never meets its own reader.
			next := stat + ".next"
			if err := syscall.Mkfifo(next, 0o600); err != nil {
				t.Error(err)
			}
			if err := os.Rename(next, stat); err != nil {
				t.Error(err)
			}
			duringScan(scan)
			if _, err := w.WriteString(zombie); err != nil {
				t.Error(err)
			}
			w.Close()
		}
	}()
	t.Cleanup(func() {
		close(stop)
		// Non-blocking, so it succeeds without a writer and releases one.
		r, err := os.OpenFile(stat, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			t.Error(err)
			return
		}
		<-stopped
		r.Close()
	})
}

// In every scan the listed successor forks the next one and is gone before it is
// read. Each scan sees only the zombie; only the last process id gives it away.
func TestAChainOfForksDuringTheScansIsDoubt(t *testing.T) {
	root := fakeProc(t, os.Getpid(), plainProcMount, map[string]string{"11": fakeStat("sh", 10, "6")})
	raceMember(t, root, func(scan int) {
		if err := os.RemoveAll(filepath.Join(root, strconv.Itoa(10+scan))); err != nil {
			t.Error(err)
		}
		successor := 11 + scan
		writeStats(t, root, map[string]string{strconv.Itoa(successor): fakeStat("sh", 10, "7")})
		writeLoadavg(t, root, strconv.Itoa(100+scan))
	})
	if members, err := groupMembers(root, 10); err == nil {
		t.Fatalf("members = %+v; want an error while processes keep starting", members)
	}
}

// The fork had its process id before the first scan began, so the last process
// id does not move; the child appears after the listing.
func TestAForkAlreadyUnderWayIsSeenByTheSecondScan(t *testing.T) {
	root := fakeProc(t, os.Getpid(), plainProcMount, nil)
	raceMember(t, root, func(scan int) {
		if scan == 1 {
			writeStats(t, root, map[string]string{"11": fakeStat("sh", 10, "6")})
		}
	})
	members, err := groupMembers(root, 10)
	if err != nil || !anyLive(members) {
		t.Fatalf("members = %+v, %v; want the live child 11", members, err)
	}
}

func TestAnUnrelatedForkOnlyRepeatsTheScan(t *testing.T) {
	root := fakeProc(t, os.Getpid(), plainProcMount, nil)
	raceMember(t, root, func(scan int) {
		if scan == 1 {
			writeLoadavg(t, root, "101")
		}
	})
	if members, err := groupMembers(root, 10); err != nil || len(members) != 1 || members[0].Live {
		t.Fatalf("members = %+v, %v; want the zombie alone", members, err)
	}
}

// The group has a live member all along. Terminate may believe it is gone when
// the process table cannot be read completely; Empty and the record must not.
func TestEmptyNeedsACompleteProcessTable(t *testing.T) {
	zombie := strings.Replace(fakeStat("sh", 10, "5"), ") S ", ") Z ", 1)
	live := fakeStat("sh", 10, "6")
	const emulatedLoadavg = plainProcMount + "9 22 0:4 /proc/loadavg /proc/loadavg rw - fuse.lxcfs lxcfs rw\n"
	tests := []struct {
		name  string
		self  int
		mount string
		stats map[string]string
		last  string // of loadavg; empty keeps a plausible one
		want  bool
	}{
		{name: "only zombies", stats: map[string]string{"10": zombie}, want: true},
		{name: "a live member", stats: map[string]string{"10": zombie, "11": live}},
		{name: "an unreadable process", stats: map[string]string{"10": zombie, "11": unreadableStat}},
		{name: "processes may be hidden", mount: hidingProcMount, stats: map[string]string{"10": zombie}},
		{name: "loadavg is emulated", mount: emulatedLoadavg, stats: map[string]string{"10": zombie}},
		{name: "loadavg has no last id", last: "0", stats: map[string]string{"10": zombie}},
		{name: "loadavg is malformed", last: "1 2", stats: map[string]string{"10": zombie}},
		{name: "another namespace", self: os.Getpid() + 1, stats: map[string]string{"10": zombie}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := fakeProc(t, cmp.Or(tt.self, os.Getpid()), cmp.Or(tt.mount, plainProcMount), tt.stats)
			if tt.last != "" {
				writeLoadavg(t, root, tt.last)
			}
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
