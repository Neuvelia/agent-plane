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
// A check may ask for a localhost of its own beside the network limit: the
// loopback of the new namespace is brought up, so it reaches what it started
// itself and no service of the machine. A system that withholds the capability
// for that starts the command without it.
//
// The network limit starts the helper in new user and network namespaces, under
// the user's own user and group IDs. No network interface is up there, so IP
// (loopback included) and abstract Unix sockets reach nothing. The helper gives
// up every capability it has in the namespaces, takes no socket on a standard
// stream and no other descriptor, and gives up the terminal. A Unix socket with
// a file path stays reachable, and so does what is not part of a network
// namespace, such as the vsock of a virtual machine.
//
// The credential limit adds reading of file contents to the write rules: it is
// granted everywhere except below the places of the list, which are taken
// whether or not they exist, together with what a listed link leads to. Names
// stay visible. A command whose directory, or a granted directory, contains or
// lies below a listed place is refused. The rules belong to files and
// directories as they are at the start: what appears later directly in a
// directory that leads to a listed place (HOME and its parents, for one) cannot
// be read, and what another program renames out of such a directory keeps its
// rule, also under a listed name.
//
// A file system can be mounted more than once. Every other path the mount table
// gives for a listed place at the start is a listed place too, the layers of an
// overlay included, and no rule is made for a file or directory that is a listed
// place, or on the way to one, whatever it is called. Where the table cannot be
// read or does not tell the paths, nothing starts. Not known are mounts made
// after the start, an overlay beside HOME whose layers the table does not name by
// their present path, and another file system that shows the same files by itself
// (a network share mounted a second time as its own file system, FUSE).
//
// A symbolic link that is an entry of the list is followed; one that lies inside
// a listed directory is not. What it leads to is covered only where it lies in a
// listed place itself. A hard link that exists deeper beside the list leads to
// its file.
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
	// Credentials, when set, holds the command's reading. It needs Writes.
	Credentials *CredentialLimit
	// Offline takes the network away.
	Offline bool
	// Localhost gives a command without a network the loopback of its own
	// namespace, where the system allows it. It needs Offline.
	Localhost bool
}

// WriteLimit names the directories a command may write to: Directories are
// slash-separated and relative to Root ("." is Root itself).
type WriteLimit struct {
	Root        string
	Directories []string
	// Cwd is the command's directory as the preflight resolved it, when Root is
	// another directory. Empty means Root.
	Cwd string
	// BuildCache points the build cache that needs a writable place (GOCACHE)
	// into the private temporary directory, unless the command's environment
	// names one (F3.9f requirement 5).
	BuildCache bool
}

// CredentialLimit makes the files of the fixed credential list below a HOME
// unreadable (F3.9f, ADR-0068). The list is the package's own.
type CredentialLimit struct {
	// Home is the runner's HOME: absolute and leading to a directory.
	Home string
}

// MinimumABI is the first Landlock version that also refuses to truncate a file
// outside the granted directories (Linux 6.2). An older one is not used: it
// would leave a way to destroy a file the policy protects.
const MinimumABI = 3
