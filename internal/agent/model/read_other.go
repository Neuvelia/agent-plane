//go:build !unix

package model

// openNonBlocking is nothing here: no file system entry blocks an open for read.
const openNonBlocking = 0
