//go:build unix

package model

import "syscall"

// openNonBlocking makes opening a named pipe without a writer return at once.
const openNonBlocking = syscall.O_NONBLOCK
