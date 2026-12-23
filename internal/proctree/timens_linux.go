//go:build linux

package proctree

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"syscall"
)

// boottimeClock is how a kernel may name CLOCK_BOOTTIME in timens_offsets.
var boottimeClock = map[string]bool{"boottime": true, "7": true}

// checkTimeNamespace refuses a reader whose process start times are shifted. In
// a time namespace with a boot time offset, /proc/<pid>/stat adds the offset to
// every start time, so they do not compare with those of another runner although
// boot identity and pid namespace are equal (ADR-0083 decision 3). Host then
// cannot be read: nothing is recorded as comparable and nothing is compared.
//
// timens_offsets shows the namespace of future children, so it speaks of this
// process only while ns/time and ns/time_for_children are the same. A kernel
// without time namespaces has none of the three files.
func checkTimeNamespace(root string) error {
	offsets, err := os.ReadFile(root + "/self/timens_offsets")
	own, ownErr := inode(root + "/self/ns/time")
	children, childrenErr := inode(root + "/self/ns/time_for_children")
	if errors.Is(err, fs.ErrNotExist) && errors.Is(ownErr, fs.ErrNotExist) && errors.Is(childrenErr, fs.ErrNotExist) {
		return nil
	}
	if err := errors.Join(err, ownErr, childrenErr); err != nil {
		return fmt.Errorf("reading the time namespace: %w", err)
	}
	if own != children {
		return errors.New("the time namespace of this process is not the one its offsets describe")
	}
	return checkBoottimeOffset(string(offsets))
}

func inode(path string) (uint64, error) {
	var stat syscall.Stat_t
	if err := syscall.Stat(path, &stat); err != nil {
		return 0, &fs.PathError{Op: "stat", Path: path, Err: err}
	}
	return stat.Ino, nil
}

// checkBoottimeOffset needs a "boottime <seconds> <nanoseconds>" line of zeros.
func checkBoottimeOffset(offsets string) error {
	for _, line := range strings.Split(offsets, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || !boottimeClock[fields[0]] {
			continue
		}
		if fields[1] != "0" || fields[2] != "0" {
			return fmt.Errorf("process start times are shifted by a time namespace (boot time offset %s s %s ns)", fields[1], fields[2])
		}
		return nil
	}
	return errors.New("no boot time offset in timens_offsets")
}
