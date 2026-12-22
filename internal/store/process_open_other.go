//go:build !unix

package store

// openPlainFile adds nothing here: no process record is written on Windows, and
// the reader still compares the opened file with the one it inspected.
const openPlainFile = 0
