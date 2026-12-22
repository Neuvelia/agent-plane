//go:build linux

package proctree

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
