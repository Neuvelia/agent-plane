// Package confine starts a Shell command so that the kernel lets it, and every
// process it starts, write only below given directories (F3.9 requirement 13,
// F3.9b T8, ADR-0094, Landlock) and reach no network (requirement 14, T9,
// ADR-0096, user and network namespaces). It works on Linux alone.
//
// Landlock restricts the calling thread and is inherited over exec, so the
// runner cannot apply it to a child from outside. It starts itself again as a
// small helper (RunHelper) that restricts itself, proves the restriction and
// then replaces itself with the command. The runner hands the helper open
// directories, never paths, so no path is resolved a second time, and the
// command with its environment over a pipe, so the node's environment cannot
// affect the helper before the restriction is in place.
//
// The restriction covers creating, writing, truncating, renaming, linking and
// removing files. The helper also gives up the controlling terminal, and from
// Landlock version 5 the kernel refuses commands to devices, so the command
// cannot type into the user's shell.
//
// The network limit starts the helper in new user and network namespaces, under
// the user's own user and group IDs. No network interface is up there, so IP
// (loopback included) and abstract Unix sockets reach nothing. The helper gives
// up every capability it has in the namespaces, takes no socket on a standard
// stream and no other descriptor, and gives up the terminal. A Unix socket with
// a file path stays reachable, and so does what is not part of a network
// namespace, such as the vsock of a virtual machine.
//
// The write restriction does not cover reading, the network, file metadata (mode, owner, times,
// extended attributes, the flags of chattr), signals to the user's other
// processes, the runner included, or a program outside the node's own processes
// that is asked to act on its behalf (tmux, Docker, the user's systemd). A bind
// mount or hard link inside a granted directory leads outside, and a granted
// repository root includes .git and its hooks. Before version 5 a command with
// CAP_SYS_ADMIN can still type into a terminal it opens by name.
//
// It is imported by the composition root alone, as hostprobe is.
package confine

// Limits are what Confine takes from a command. At least one has to be set.
type Limits struct {
	// Writes, when set, holds the command's writes.
	Writes *WriteLimit
	// Offline takes the network away.
	Offline bool
}

// WriteLimit names the directories a command may write to: Directories are
// slash-separated and relative to Root ("." is Root itself).
type WriteLimit struct {
	Root        string
	Directories []string
}

// MinimumABI is the first Landlock version that also refuses to truncate a file
// outside the granted directories (Linux 6.2). An older one is not used: it
// would leave a way to destroy a file the policy protects.
const MinimumABI = 3
