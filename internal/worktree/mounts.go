package worktree

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// maxNamedMounts bounds how many mount points one message names.
const maxNamedMounts = 8

// unmountAdvice deliberately contains no command with a mount point in it: that
// path is untrusted text and would be pasted into a shell. The command that
// deletes comes last, after the condition that makes it safe.
const unmountAdvice = "Unmount everything mounted there yourself (umount), check with mount that nothing is left, and only then delete the worktree with git worktree remove --force"

// refuseMounts fails when a mount lies inside the worktree or over its root.
// Git deletes recursively and crosses mount points, so it would delete the files
// behind one (#434). A table that cannot be read refuses as well: keeping a
// worktree costs disk space, deleting through a mount costs the user's files.
//
// The answer holds only for the moment of the call; call it directly before Git.
func (m *Manager) refuseMounts(h *Handle) error {
	points, err := m.mountPoints()
	if err != nil {
		return fail(CodeMountTable, "cannot tell whether something is mounted inside the worktree, because the list of mounts is not readable; nothing was deleted. "+unmountAdvice, err)
	}
	inside := mountsInside(h.path, points)
	if len(inside) == 0 {
		return nil
	}
	return fail(CodeMounted, "something is mounted inside the worktree, at "+nameMounts(inside)+", and deleting the worktree would delete the files behind it; nothing was deleted. "+unmountAdvice, nil)
}

// removeFailure describes a failed Git removal. A mount that appeared after the
// check makes Git fail with a busy directory; the general advice to delete by
// force would then finish off the files behind it.
func (m *Manager) removeFailure(h *Handle, cause error) error {
	points, err := m.mountPoints()
	if err != nil {
		points = nil // the check before Git could read it: report Git's failure
	}
	if inside := mountsInside(h.path, points); len(inside) > 0 {
		return fail(CodeMounted, "git could not remove the worktree, and something was mounted inside it meanwhile, at "+nameMounts(inside)+"; files behind it may already be deleted. "+unmountAdvice, cause)
	}
	return fail(CodeRemove, "git could not remove the worktree; delete the directory manually", cause)
}

// mountsInside returns the mount points at root or below it, the last mounted
// first, which is the order to unmount them in. A stack of mounts on one
// directory yields one entry each. Mounts above root are normal: /tmp is often
// one.
func mountsInside(root string, points []string) []string {
	var inside []string
	for _, point := range points {
		if within(comparableMount(root), comparableMount(point)) {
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
