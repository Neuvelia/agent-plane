package worktree

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

const (
	mountTablePath = "/proc/self/mountinfo"
	// The kernel allows 100000 mounts per namespace by default (fs.mount-max).
	maxMountTable = 64 << 20
	maxMountLine  = 1 << 20
)

// comparableMount returns a path as it is: Linux paths are compared exactly.
func comparableMount(path string) string { return path }

// readMountPoints lists the mount points of this process's mount namespace as
// paths below its root directory, the form of every other path it uses, also in
// a container or chroot. Device numbers would not do: a bind mount from the same
// file system has the same one.
func readMountPoints() ([]string, error) {
	file, err := os.Open(mountTablePath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }() // read-only: a close failure loses nothing
	return parseMountTable(file, maxMountTable)
}

// parseMountTable reads mountinfo (proc_pid_mountinfo(5)). It fails on a line it
// does not understand, because that might be the one that matters, and on an
// empty table, because at least /proc is mounted.
func parseMountTable(table io.Reader, limit int64) ([]string, error) {
	limited := &io.LimitedReader{R: table, N: limit + 1}
	lines := bufio.NewScanner(limited)
	lines.Buffer(nil, maxMountLine)
	var points []string
	for lines.Scan() {
		point, err := parseMountPoint(lines.Text())
		if err != nil {
			return nil, fmt.Errorf("mount table line %d: %w", len(points)+1, err)
		}
		points = append(points, point)
	}
	if err := lines.Err(); err != nil {
		return nil, fmt.Errorf("reading the mount table: %w", err)
	}
	if limited.N == 0 {
		return nil, fmt.Errorf("the mount table is larger than %d bytes", limit)
	}
	if len(points) == 0 {
		return nil, errors.New("the mount table is empty")
	}
	return points, nil
}

// parseMountPoint returns the fifth field of a line. The separator is required,
// so that a truncated line is not taken for a shorter path. A "//deleted" suffix
// stays: the path is still at or below the same directory.
func parseMountPoint(line string) (string, error) {
	mount, _, complete := strings.Cut(line, " - ")
	fields := strings.Split(mount, " ")
	if !complete || len(fields) < 6 || !strings.HasPrefix(fields[4], "/") {
		return "", errors.New("unexpected format")
	}
	return unescapeMount(fields[4])
}

// unescapeMount decodes the octal escapes (\040 for a space). The kernel escapes
// every backslash, so one that starts no escape is an unknown format.
func unescapeMount(field string) (string, error) {
	var path strings.Builder
	for {
		plain, escaped, found := strings.Cut(field, `\`)
		path.WriteString(plain)
		if !found {
			return path.String(), nil
		}
		if len(escaped) < 3 {
			return "", errors.New("unexpected escape")
		}
		value, err := strconv.ParseUint(escaped[:3], 8, 8)
		if err != nil {
			return "", errors.New("unexpected escape")
		}
		path.WriteByte(byte(value))
		field = escaped[3:]
	}
}
