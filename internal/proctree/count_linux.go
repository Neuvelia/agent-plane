//go:build linux

package proctree

import (
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
)

// countGroup counts processes (zombies included, as kill(-pgid, 0) does) whose
// process group id is pgid.
func countGroup(pgid int) int { return countGroupMembers(pgid, true) }

// countLiveGroup counts the members of the group that can still run: a member
// counts while any of its threads is not a zombie (ADR-0059). An unreadable
// /proc counts as one live member.
func countLiveGroup(pgid int) int {
	n := countGroupMembers(pgid, false)
	if n == 0 && !procReadable() {
		return 1
	}
	return n
}

func procReadable() bool {
	_, err := os.ReadDir("/proc")
	return err == nil
}

func countGroupMembers(pgid int, zombies bool) int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		dir := "/proc/" + e.Name()
		data, err := os.ReadFile(dir + "/stat")
		if err != nil {
			continue
		}
		if statGroup(string(data)) == pgid && (zombies || memberLive(dir, string(data))) {
			n++
		}
	}
	return n
}

// memberLive reports whether the process at dir can still run. Its own stat is
// the main thread's state only: after the main thread exits (pthread_exit) it
// reads Z while other threads keep running, so a zombie leader is checked
// thread by thread (ADR-0059, #278).
func memberLive(dir, stat string) bool {
	return !statZombie(stat) || anyTaskLive(dir)
}

// anyTaskLive reports whether some thread in dir/task is not a zombie. Doubt
// fails toward live, never toward dead: an unreadable task list or thread stat
// counts as live unless the process itself is gone (reaped meanwhile). A
// thread whose entry vanished between listing and reading has exited.
func anyTaskLive(dir string) bool {
	tasks, err := os.ReadDir(dir + "/task")
	if err != nil {
		return processEntryExists(dir)
	}
	for _, task := range tasks {
		data, err := os.ReadFile(dir + "/task/" + task.Name() + "/stat")
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || !statZombie(string(data)) {
			return true
		}
	}
	return false
}

// processEntryExists is false only when dir provably no longer exists.
func processEntryExists(dir string) bool {
	_, err := os.Stat(dir)
	return !errors.Is(err, fs.ErrNotExist)
}

// statGroup extracts pgrp from /proc/<pid>/stat. The command name is
// parenthesized and may itself contain spaces and parentheses, so fields are
// counted after the last ')': state, ppid, pgrp.
func statGroup(stat string) int {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return -1
	}
	fields := strings.Fields(stat[i+1:])
	if len(fields) < 3 {
		return -1
	}
	pgrp, err := strconv.Atoi(fields[2])
	if err != nil {
		return -1
	}
	return pgrp
}

// statZombie reports whether /proc/<pid>/stat says the process is a zombie: the
// state is the first field after the last ')'.
func statZombie(stat string) bool {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return false
	}
	fields := strings.Fields(stat[i+1:])
	return len(fields) > 0 && fields[0] == "Z"
}
