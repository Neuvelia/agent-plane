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
	if err := checkTimeNamespace(root); err != nil {
		return Host{}, err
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
//
// A list with a live member may lack one that was forked meanwhile. A list
// without a live member is proof that the group has none.
func GroupMembers(pgid int) ([]Process, error) { return groupMembers(procRoot, pgid) }

func groupMembers(root string, pgid int) ([]Process, error) {
	if err := checkListable(root, pgid); err != nil {
		return nil, err
	}
	for range settleAttempts {
		before, err := lastPID(root)
		if err != nil {
			return nil, err
		}
		members, err := scanGroupTwice(root, pgid)
		if err != nil {
			return nil, err
		}
		if anyLive(members) {
			return members, nil
		}
		if len(members) == 0 {
			return nil, confirmNoGroup(pgid)
		}
		if after, err := lastPID(root); err != nil || after == before {
			return members, err
		}
	}
	return nil, fmt.Errorf("listing process group %d: new processes kept starting", pgid)
}

// readGroups is scanGroupTwice for many groups at once. The argument there
// speaks of one group but uses only that no process id was allocated between
// before the first scan and after the second. Both scans and both readings of
// the last id are shared here, so it holds for every group of the listing: an
// unchanged id makes each list without a live member a proof.
func readGroups(wanted map[int]bool) (groupListing, error) { return readGroupsUnder(procRoot, wanted) }

func readGroupsUnder(root string, wanted map[int]bool) (groupListing, error) {
	if err := errors.Join(checkOwnProc(root), checkNothingHidden(root)); err != nil {
		return groupListing{}, err
	}
	before, err := lastPID(root)
	if err != nil {
		return groupListing{}, err
	}
	first, err := processesByGroup(root, wanted)
	if err != nil {
		return groupListing{}, err
	}
	second, err := processesByGroup(root, wanted)
	if err != nil {
		return groupListing{}, err
	}
	after, err := lastPID(root)
	if err != nil {
		return groupListing{}, err
	}
	for pgid, members := range first {
		if anyLive(members) {
			second[pgid] = members
		}
	}
	return groupListing{members: second, final: after == before}, nil
}

// processesByGroup is groupProcesses for every wanted group in one scan.
func processesByGroup(root string, wanted map[int]bool) (map[int][]Process, error) {
	entries, err := scanStats(root, func(pgrp int) bool { return wanted[pgrp] })
	if err != nil {
		return nil, err
	}
	groups := map[int][]Process{}
	for _, entry := range entries {
		member, err := entry.process()
		if err != nil {
			return nil, err
		}
		groups[member.Group] = append(groups[member.Group], member)
	}
	return groups, nil
}

// checkListable refuses a /proc that may lack a member of the group.
func checkListable(root string, pgid int) error {
	return errors.Join(checkGroup(pgid), checkOwnProc(root), checkNothingHidden(root))
}

// settleAttempts bounds how often a listing without a live member is repeated
// because some process was created meanwhile.
const settleAttempts = 5

// scanGroupTwice reads the group a second time when the first scan shows no live
// member. One scan is not enough: a member may fork and exit between being
// listed and being read, and its child is then in no list. If no process id was
// allocated from before the first scan until after the second, two are:
//
//   - A child created in that time would have been given an id, so an unseen
//     child had its id before, from a fork still under way.
//   - A process cannot exit in the middle of its fork. The first scan saw every
//     member dead or gone, so those forks had finished by then.
//   - The second scan therefore lists every such child.
func scanGroupTwice(root string, pgid int) ([]Process, error) {
	members, err := groupProcesses(root, pgid)
	if err != nil || anyLive(members) {
		return members, err
	}
	return groupProcesses(root, pgid)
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

// releasedReads bounds how often a stat line of a released process is read.
const releasedReads = 3

// readStat reads the stat line of pid. A process that was released (reaped)
// under the reader has a line whose group is -1. The kernel takes the id away
// before it prints that, so the next read says what the id means now: normally
// nothing (vanished). It is not skipped at once, because an exec by another
// than the main thread also releases a process, the old main thread, and the id
// then names the live new one.
func readStat(root string, pid int) (procEntry, error) {
	entry := procEntry{pid: pid, dir: root + "/" + strconv.Itoa(pid)}
	for range releasedReads {
		data, err := os.ReadFile(entry.dir + "/stat")
		if err != nil {
			return procEntry{}, err
		}
		entry.stat = string(data)
		if !statReleased(entry.stat) {
			break
		}
	}
	return entry, nil
}

// statReleased reports whether /proc/<pid>/stat was printed for a process that
// had already left its group. A line without a group is not such a line.
func statReleased(stat string) bool {
	fields := statFields(stat)
	return len(fields) >= 3 && fields[2] == "-1"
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
	return scanStats(root, func(pgrp int) bool { return pgrp == pgid })
}

// scanStats is groupStats for the groups keep accepts.
func scanStats(root string, keep func(pgrp int) bool) ([]procEntry, error) {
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
		switch pgrp := statGroup(entry.stat); {
		case pgrp == unknownGroup:
			unreadable = fmt.Errorf("%s/stat: no process group", entry.dir)
		case keep(pgrp):
			members = append(members, entry)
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
