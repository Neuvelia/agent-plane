package worktree

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Neuvelia/tarmind/internal/canonpath"
)

// maxNamedMounts bounds how many mount points one message names.
const maxNamedMounts = 8

// The advice deliberately contains no command with a mount point in it: that path
// is untrusted text and would be pasted into a shell. What deletes comes last,
// after the condition that makes it safe.
const (
	unmountAdvice  = "Unmount everything mounted there yourself (umount, or fusermount3 -u for FUSE), check with mount that nothing is left, and only then "
	unlistedAdvice = "Find out from a place that can list mounts, such as the host of this container, whether something is mounted there, because the mount command may show nothing here either. Unmount it, and only then "
	deleteAdvice   = "delete the worktree with git worktree remove --force"
	// Git drops the registration before it reports a busy directory.
	leftoverAdvice = "delete what is left of the directory by hand; git worktree remove works only while git worktree list still shows it"
)

// mountTableError says why the list of mounts is not usable. It is fixed text.
type mountTableError string

func (e mountTableError) Error() string { return string(e) }

const (
	errMountFormat mountTableError = "the list of mounts has an unknown format"
	errMountSize   mountTableError = "the list of mounts is too large"
	errMountEmpty  mountTableError = "the list of mounts is empty"
)

// unlistedReason describes err without the text of the operating system.
func unlistedReason(err error) string {
	var table mountTableError
	switch {
	case errors.As(err, &table):
		return string(table)
	case errors.Is(err, fs.ErrNotExist):
		return "the list of mounts does not exist (is /proc mounted?)"
	case errors.Is(err, fs.ErrPermission):
		return "reading the list of mounts is not permitted"
	}
	return "the list of mounts cannot be read"
}

// refuseMounts fails when a mount lies inside the worktree or its Git directory,
// or over the root of either. Git deletes both recursively and crosses mount
// points, so it would delete the files behind one (#434). A table that cannot be
// read refuses as well: keeping a worktree costs disk space, deleting through a
// mount costs the user's files. The answer holds only for the moment of the call.
func (m *Manager) refuseMounts(h *Handle) error {
	inside, err := m.mountsIn(h)
	if err != nil {
		return fail(CodeMountTable, "cannot tell whether something is mounted inside the worktree, because "+unlistedReason(err)+"; nothing is deleted while that is so. "+unlistedAdvice+deleteAdvice, err)
	}
	if len(inside) == 0 {
		return nil
	}
	return fail(CodeMounted, "something is mounted inside the worktree or its Git directory, at "+nameMounts(inside)+", and deleting the worktree would delete the files behind it; nothing is deleted while that is so. "+unmountAdvice+deleteAdvice, nil)
}

// mountsIn lists the mounts in the two directories that Git deletes.
func (m *Manager) mountsIn(h *Handle) ([]string, error) {
	points, err := m.mountPoints()
	if err != nil {
		return nil, err
	}
	roots := []string{h.path}
	if h.metadata != "" { // none for an adopted empty directory
		roots = append(roots, h.metadata)
	}
	return mountsInside(points, roots...), nil
}

// metadataDir returns the canonical Git directory that the .git file of the new
// worktree at path names. Git can be configured to write it relative to path.
func metadataDir(path string, pointer []byte) (string, error) {
	name, found := strings.CutPrefix(strings.TrimRight(string(pointer), "\r\n"), "gitdir: ")
	if !found {
		return "", errors.New("the .git file names no directory")
	}
	name = filepath.FromSlash(name)
	if !filepath.IsAbs(name) {
		name = filepath.Join(path, name)
	}
	return canonpath.Resolve(name)
}

// mountsInside returns the mount points at one of roots or below it, the last
// mounted first, which is the order to unmount them in. A stack of mounts on one
// directory yields one entry each. Mounts above a root are normal: /tmp is often
// one.
func mountsInside(points []string, roots ...string) []string {
	var inside []string
	for _, point := range points {
		if slices.ContainsFunc(roots, func(root string) bool { return mountedIn(root, point) }) {
			inside = append(inside, point)
		}
	}
	slices.Reverse(inside)
	return inside
}

// nameMounts quotes the mount points: whoever mounted chose the names, which may
// hold control characters.
func nameMounts(points []string) string {
	named := points[:min(len(points), maxNamedMounts)]
	quoted := make([]string, len(named))
	for i, point := range named {
		quoted[i] = strconv.Quote(point)
	}
	text := strings.Join(quoted, ", ")
	if more := len(points) - len(named); more > 0 {
		text += fmt.Sprintf(" and %d more", more)
	}
	return text
}
