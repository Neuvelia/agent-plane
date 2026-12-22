//go:build linux

package proctree

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// procMount is one line of /proc/self/mountinfo, as far as it matters here.
type procMount struct {
	point, filesystem, options string
}

// procMounts reads the mounts on /proc and on /proc/loadavg. It fails on such a
// line that does not parse, because it might be the one that matters.
func procMounts(root string) ([]procMount, error) {
	data, err := os.ReadFile(root + "/self/mountinfo")
	if err != nil {
		return nil, fmt.Errorf("reading the mounts of /proc: %w", err)
	}
	return parseProcMounts(string(data))
}

func parseProcMounts(mountinfo string) ([]procMount, error) {
	var mounts []procMount
	for _, line := range strings.Split(mountinfo, "\n") {
		mount, filesystem, _ := strings.Cut(line, " - ")
		fields := strings.Split(mount, " ")
		if len(fields) < 5 || (fields[4] != procRoot && fields[4] != procRoot+"/loadavg") {
			continue
		}
		// type, source, options: the source may be empty, so split on every space.
		source := strings.Split(filesystem, " ")
		if len(source) != 3 {
			return nil, fmt.Errorf("unexpected mount line %q", line)
		}
		mounts = append(mounts, procMount{point: fields[4], filesystem: source[0], options: source[2]})
	}
	return mounts, nil
}

// checkNothingHidden refuses a /proc mounted with hidepid. The mount option is
// read because no single process can stand for the others: which ones are hidden
// depends on the user and the dumpable flag of each.
func checkNothingHidden(root string) error {
	mounts, err := procMounts(root)
	if err != nil {
		return err
	}
	return checkHidepid(mounts)
}

// checkHidepid judges every procfs mounted on /proc, because mountinfo does not
// say plainly which of several is visible. The kernel shows hidepid only when it
// is on.
func checkHidepid(mounts []procMount) error {
	found := false
	for _, mount := range mounts {
		if mount.point != procRoot || mount.filesystem != "proc" {
			continue
		}
		found = true
		for _, option := range strings.Split(mount.options, ",") {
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

// lastPID reads the id that this pid namespace gave out last, the last field of
// /proc/loadavg. Every new process and thread moves it, those of nested
// namespaces included. Equal values mean that none was created in between,
// unless the ids went all the way round or a privileged process chose the id
// itself (clone3 set_tid).
//
// Containers may mount an emulated loadavg (lxcfs) that does not follow the
// kernel, so any mount on it is refused.
func lastPID(root string) (int, error) {
	mounts, err := procMounts(root)
	if err != nil {
		return 0, err
	}
	for _, mount := range mounts {
		if mount.point != procRoot {
			return 0, fmt.Errorf("%s is not the kernel's: %s is mounted on it", mount.point, mount.filesystem)
		}
	}
	data, err := os.ReadFile(root + "/loadavg")
	if err != nil {
		return 0, fmt.Errorf("reading the last process id: %w", err)
	}
	return parseLastPID(string(data))
}

func parseLastPID(loadavg string) (int, error) {
	fields := strings.Fields(loadavg)
	if len(fields) != 5 {
		return 0, fmt.Errorf("unexpected loadavg %q", loadavg)
	}
	pid, err := strconv.Atoi(fields[4])
	if err != nil || pid < 1 {
		return 0, fmt.Errorf("unexpected last process id in loadavg %q", loadavg)
	}
	return pid, nil
}
