// Package confine starts a Shell command so that the kernel lets it, and every
// process it starts, write only below given directories (F3.9 requirement 13,
// F3.9b T8, ADR-0094). It uses Landlock and works on Linux alone.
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
// removing files. It does not cover reading, the network, file metadata (mode,
// owner, times) or a program outside the node's own processes that is asked to
// write on its behalf.
//
// It is imported by the composition root alone, as hostprobe is.
package confine

// MinimumABI is the first Landlock version that also refuses to truncate a file
// outside the granted directories (Linux 6.2). An older one is not used: it
// would leave a way to destroy a file the policy protects.
const MinimumABI = 3
