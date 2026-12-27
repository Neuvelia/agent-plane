//go:build unix

package store

import "syscall"

// openPlainFile (processes.jsonl and run.lock) refuses a symlink swapped in
// after the Lstat, and does not wait for a writer if it was a FIFO.
const openPlainFile = syscall.O_NOFOLLOW | syscall.O_NONBLOCK

// recordsProcesses says whether runs get an owned-process record here.
const recordsProcesses = true
