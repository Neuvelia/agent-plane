package confine

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// Landlock has no rule that denies. To leave places out, every directory on the
// way from "/" to one of them gets no rule itself, and each other entry in it
// gets its own. So the rules describe these directories as they are at the
// start: what appears directly in one of them later has no rule and cannot be
// read, and a rule stays with its file or directory when another program
// renames it.

// waypoint is a directory on the way to places that stay unreadable.
type waypoint struct {
	excluded bool // nothing at or below it gets a rule
	next     map[string]*waypoint
}

func (s *shield) tree() *waypoint {
	root := &waypoint{next: map[string]*waypoint{}}
	for _, p := range s.places {
		at := root
		for element := range strings.SplitSeq(strings.Trim(p.path, "/"), "/") {
			if element == "" {
				continue
			}
			if at.next[element] == nil {
				at.next[element] = &waypoint{next: map[string]*waypoint{}}
			}
			at = at.next[element]
		}
		at.excluded = true
	}
	return root
}

// eachDirectory opens every directory on the way to a place, and every place
// that exists, following no symbolic link, and calls do with it.
func (s *shield) eachDirectory(do func(fd int, at *waypoint) error) error {
	root, err := unix.Open("/", directoryFlags, 0)
	if err != nil {
		return fmt.Errorf("open the root directory: %w", err)
	}
	defer func() { _ = unix.Close(root) }()
	return descend(root, s.tree(), do)
}

func descend(fd int, at *waypoint, do func(fd int, at *waypoint) error) error {
	if err := do(fd, at); err != nil || at.excluded {
		return err
	}
	for name, next := range at.next {
		if err := enter(fd, name, next, do); err != nil {
			return err
		}
	}
	return nil
}

func enter(directory int, name string, at *waypoint, do func(fd int, at *waypoint) error) error {
	flags := unix.O_PATH | unix.O_NOFOLLOW | unix.O_CLOEXEC
	if !at.excluded { // a place can be a file as well
		flags |= unix.O_DIRECTORY
	}
	child, err := unix.Openat(directory, name, flags, 0)
	if leftOut(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open a directory on the way to a credential location: %w", err)
	}
	defer func() { _ = unix.Close(child) }()
	return descend(child, at, do)
}

// identify records what the places and the directories on the way to them are,
// before any rule is made.
func (s *shield) identify() error {
	return s.eachDirectory(func(fd int, _ *waypoint) error {
		var stat unix.Stat_t
		if err := unix.Fstat(fd, &stat); err != nil {
			return fmt.Errorf("look at a directory on the way to a credential location: %w", err)
		}
		s.identities[identityOf(&stat)] = true
		return nil
	})
}

// readRules adds the read rules to one ruleset.
type readRules struct {
	ruleset    int
	rights     uint64
	identities map[fileIdentity]bool
}

// allowReads grants reading file contents everywhere except below the places of
// the list.
func (s *shield) allowReads(ruleset int) error {
	rules := readRules{ruleset: ruleset, rights: unix.LANDLOCK_ACCESS_FS_READ_FILE, identities: s.identities}
	return s.eachDirectory(rules.allowEntries)
}

// allowEntries grants every entry of a directory on the way that leads to no
// place of the list.
func (r readRules) allowEntries(directory int, at *waypoint) error {
	if at.excluded {
		return nil
	}
	names, err := listDirectory(directory)
	if err != nil {
		return err
	}
	for _, name := range names {
		if at.next[name] != nil {
			continue
		}
		if err := r.allow(directory, name); err != nil {
			return err
		}
	}
	return nil
}

// leftOut reports an entry that gets no rule because it is not there, is no
// directory to go into, or cannot be reached: without a rule it stays
// unreadable.
func leftOut(err error) bool {
	return errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP) || errors.Is(err, unix.EACCES)
}

// listDirectory returns the names in directory, and none for one that may not
// be listed: its entries then get no rule.
func listDirectory(directory int) ([]string, error) {
	fd, err := unix.Openat(directory, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.EACCES) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list a directory on the way to a credential location: %w", err)
	}
	file := os.NewFile(uintptr(fd), "directory")
	defer func() { _ = file.Close() }()
	names, err := file.Readdirnames(-1)
	if err != nil {
		return nil, errors.New("a directory on the way to a credential location cannot be listed")
	}
	return names, nil
}

// allow adds the rule for one entry. A link gets none, since what it leads to
// is reached by its own path. Neither does a second name of a listed place or of
// a directory on the way to one: a rule belongs to the file, not to the name.
func (r readRules) allow(directory int, name string) error {
	fd, err := unix.Openat(directory, name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if leftOut(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open an entry to grant reading it: %w", err)
	}
	defer func() { _ = unix.Close(fd) }()
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return nil // no rule: it stays unreadable
	}
	if stat.Mode&unix.S_IFMT == unix.S_IFLNK || r.identities[identityOf(&stat)] {
		return nil
	}
	return grant(r.ruleset, fd, r.rights)
}

// maxProofs bounds the files a proof holds open.
const maxProofs = 256

// prepareProof makes, before the restriction, unnamed files in HOME and, where
// the user can, in the listed directories and those on the way to them, by each
// of their paths. They never get a name, so nothing of the user's changes.
func (s *shield) prepareProof() error {
	const flags = unix.O_TMPFILE | unix.O_WRONLY | unix.O_CLOEXEC
	fd, err := unix.Open(s.home, flags, 0o600)
	if err != nil {
		return fmt.Errorf("the restriction cannot be proven, since no file can be made in HOME: %w", err)
	}
	s.addProof(fd)
	return s.eachDirectory(func(directory int, _ *waypoint) error {
		if len(s.proofs) == maxProofs {
			return nil
		}
		// Many of them belong to root, are read-only or are no directory.
		if fd, err := unix.Openat(directory, ".", flags, 0o600); err == nil {
			s.addProof(fd)
		}
		return nil
	})
}

func (s *shield) addProof(fd int) {
	s.proofs = append(s.proofs, os.NewFile(uintptr(fd), "proof"))
}

// verify proves the restriction by trying it: the files of prepareProof, which
// the runner's user owns, cannot be opened for reading, and a file in the
// granted directory open can.
func (s *shield) verify(open int) error {
	for _, proof := range s.proofs {
		fd, err := unix.Open(fmt.Sprintf("/proc/self/fd/%d", proof.Fd()), unix.O_RDONLY|unix.O_CLOEXEC, 0)
		switch {
		case err == nil:
			_ = unix.Close(fd)
			return errors.New("reading a file in HOME, or in a directory on the way to a credential location, was not refused")
		case !errors.Is(err, unix.EACCES):
			return fmt.Errorf("the restriction could not be confirmed: %w", err)
		}
	}
	if err := readProbe(open); err != nil {
		return fmt.Errorf("the scratch directory is not readable: %w", err)
	}
	return nil
}

func readProbe(directory int) error {
	written, err := unix.Openat(directory, probeName, unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	_ = unix.Close(written)
	read, err := unix.Openat(directory, probeName, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err == nil {
		_ = unix.Close(read)
	}
	return errors.Join(err, unix.Unlinkat(directory, probeName, 0))
}
