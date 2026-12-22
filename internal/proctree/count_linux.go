//go:build linux

package proctree

import (
	"errors"
	"io/fs"
	"os"
	"strconv"
)

// countGroup counts the processes it can read (zombies included, as
// kill(-pgid, 0) does) whose process group id is pgid.
func countGroup(pgid int) int {
	entries, _ := groupStats(procRoot, pgid)
	return len(entries)
}

// onlyZombies proves that the group has no member that can run, by the rule of
// GroupMembers.
func onlyZombies(pgid int) bool { return onlyZombiesIn(procRoot, pgid) }

func onlyZombiesIn(root string, pgid int) bool {
	members, err := groupMembers(root, pgid)
	return err == nil && !anyLive(members)
}

// noneListed reports that a complete listing shows no member that can run. That
// is proof only if no member can fork any more: unlike onlyZombies it does not
// ask whether processes were created meanwhile, so other programs that keep
// forking cannot make it fail. Whatever cannot be read makes it false.
func noneListed(pgid int) bool { return noneListedIn(procRoot, pgid) }

func noneListedIn(root string, pgid int) bool {
	if checkListable(root, pgid) != nil {
		return false
	}
	members, err := scanGroupTwice(root, pgid)
	if err != nil || anyLive(members) {
		return false
	}
	return len(members) > 0 || confirmNoGroup(pgid) == nil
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

// unknownGroup is statGroup's answer for a line without a process group.
const unknownGroup = -1

// statGroup extracts pgrp from /proc/<pid>/stat.
func statGroup(stat string) int {
	fields := statFields(stat)
	if len(fields) < 3 {
		return unknownGroup
	}
	pgrp, err := strconv.Atoi(fields[2])
	if err != nil {
		return unknownGroup
	}
	return pgrp
}

// statZombie reports whether /proc/<pid>/stat says the process is a zombie.
func statZombie(stat string) bool {
	fields := statFields(stat)
	return len(fields) > 0 && fields[0] == "Z"
}
