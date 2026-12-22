//go:build linux

package proctree

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// startTimeField is the index of starttime (field 22 of /proc/<pid>/stat) among
// the fields after the command name, which begin with field 3.
const startTimeField = 22 - 3

// procRoot is where procfs is mounted. Tests pass another root to the unexported
// readers below.
const procRoot = "/proc"

// ReadHost reads the boot identity and the pid namespace of this process.
func ReadHost() (Host, error) { return readHost(procRoot) }

func readHost(root string) (Host, error) {
	if err := checkOwnProc(root); err != nil {
		return Host{}, err
	}
	data, err := os.ReadFile(root + "/sys/kernel/random/boot_id")
	if err != nil {
		return Host{}, fmt.Errorf("reading the boot identity: %w", err)
	}
	boot := strings.TrimSpace(string(data))
	if boot == "" {
		return Host{}, errors.New("reading the boot identity: empty value")
	}
	var ns syscall.Stat_t
	if err := syscall.Stat(root+"/self/ns/pid", &ns); err != nil {
		return Host{}, fmt.Errorf("reading the pid namespace: %w", err)
	}
	return Host{BootID: boot, PIDNamespace: ns.Ino}, nil
}

// ReadProcess observes the process pid. It returns ErrNoProcess when there is
// none, and another error when it cannot be read.
//
// Linux also answers for the id of a thread that is not a main thread, with that
// thread's start time and its process's group. A caller that expects a group
// leader must check Group == PID.
func ReadProcess(pid int) (Process, error) { return readProcess(procRoot, pid) }

func readProcess(root string, pid int) (Process, error) {
	if err := errors.Join(checkPID(pid), checkOwnProc(root)); err != nil {
		return Process{}, err
	}
	entry, err := readStat(root, pid)
	if vanished(err) {
		return Process{}, confirmNoProcess(pid)
	}
	if err != nil {
		return Process{}, err
	}
	return entry.process()
}

// GroupMembers lists the members of the process group pgid, zombies included.
// It fails rather than return a list that may lack a member it could not read.
// A /proc mounted with hidepid may hide processes without a trace, so there it
// always fails, for root too.
func GroupMembers(pgid int) ([]Process, error) { return groupMembers(procRoot, pgid) }

func groupMembers(root string, pgid int) ([]Process, error) {
	if err := errors.Join(checkGroup(pgid), checkOwnProc(root), checkNothingHidden(root)); err != nil {
		return nil, err
	}
	members, err := groupProcesses(root, pgid)
	if err != nil {
		return nil, err
	}
	if len(members) == 0 {
		return nil, confirmNoGroup(pgid)
	}
	return members, nil
}

func groupProcesses(root string, pgid int) ([]Process, error) {
	entries, err := groupStats(root, pgid)
	if err != nil {
		return nil, err
	}
	members := make([]Process, 0, len(entries))
	for _, entry := range entries {
		member, err := entry.process()
		if err != nil {
			return nil, err
		}
		members = append(members, member)
	}
	return members, nil
}

// checkOwnProc refuses a /proc mounted for another pid namespace: there our
// process ids name strangers.
func checkOwnProc(root string) error {
	self, err := os.Readlink(root + "/self")
	if err != nil {
		return fmt.Errorf("reading /proc: %w", err)
	}
	if self != strconv.Itoa(os.Getpid()) {
		return errors.New("/proc belongs to another pid namespace")
	}
	return nil
}

// checkNothingHidden refuses a /proc mounted with hidepid. The mount option is
// read because no single process can stand for the others: which ones are hidden
// depends on the user and the dumpable flag of each.
func checkNothingHidden(root string) error {
	data, err := os.ReadFile(root + "/self/mountinfo")
	if err != nil {
		return fmt.Errorf("reading the mount options of /proc: %w", err)
	}
	return checkProcMounts(string(data))
}

// checkProcMounts judges every procfs mounted on /proc, because mountinfo does
// not say plainly which of several is visible. The kernel shows hidepid only
// when it is on.
func checkProcMounts(mountinfo string) error {
	found := false
	for _, line := range strings.Split(mountinfo, "\n") {
		mount, filesystem, ok := strings.Cut(line, " - ")
		fields, source := strings.Fields(mount), strings.Fields(filesystem)
		if !ok || len(fields) < 5 || len(source) < 3 || fields[4] != procRoot || source[0] != "proc" {
			continue
		}
		found = true
		for _, option := range strings.Split(source[2], ",") {
			if strings.HasPrefix(option, "hidepid=") {
				return fmt.Errorf("/proc may hide processes (%s)", option)
			}
		}
	}
	if !found {
		return errors.New("no procfs is mounted on /proc")
	}
	return nil
}

// procEntry is one process as read from procfs.
type procEntry struct {
	pid  int
	dir  string // /proc/<pid>
	stat string
}

func (e procEntry) process() (Process, error) {
	start, err := statStart(e.stat)
	if err != nil {
		return Process{}, fmt.Errorf("%s/stat: %w", e.dir, err)
	}
	return Process{
		Identity: Identity{PID: e.pid, Start: start},
		Group:    statGroup(e.stat),
		Live:     memberLive(e.dir, e.stat),
	}, nil
}

func readStat(root string, pid int) (procEntry, error) {
	dir := root + "/" + strconv.Itoa(pid)
	data, err := os.ReadFile(dir + "/stat")
	if err != nil {
		return procEntry{}, err
	}
	return procEntry{pid: pid, dir: dir, stat: string(data)}, nil
}

// vanished reports the two ways a process disappears under a reader: before the
// open (ENOENT) and between open and read (ESRCH).
func vanished(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH)
}

// groupStats reads every process of the group pgid under root. The entries are
// valid even with an error, which says that root or some process could not be
// read and members may therefore be missing.
func groupStats(root string, pgid int) ([]procEntry, error) {
	names, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var members []procEntry
	var unreadable error
	for _, name := range names {
		pid, err := strconv.Atoi(name.Name())
		if err != nil {
			continue
		}
		entry, err := readStat(root, pid)
		if err != nil {
			if !vanished(err) {
				unreadable = err
			}
			continue
		}
		switch statGroup(entry.stat) {
		case pgid:
			members = append(members, entry)
		case unknownGroup:
			unreadable = fmt.Errorf("%s/stat: no process group", entry.dir)
		}
	}
	return members, unreadable
}

// statFields returns the fields of /proc/<pid>/stat after the command name. The
// name is parenthesized and may itself contain spaces and parentheses, so they
// are counted after the last ')': state, ppid, pgrp.
func statFields(stat string) []string {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return nil
	}
	return strings.Fields(stat[i+1:])
}

// statStart extracts starttime, in clock ticks since boot.
func statStart(stat string) (uint64, error) {
	fields := statFields(stat)
	if len(fields) <= startTimeField {
		return 0, errors.New("no start time")
	}
	start, err := strconv.ParseUint(fields[startTimeField], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("start time: %w", err)
	}
	return start, nil
}
