//go:build !unix

package store

// openPlainFile adds nothing here: no process record is written on Windows, and
// the reader still compares the opened file with the one it inspected.
const openPlainFile = 0

// recordsProcesses is false on Windows: the Job Object already ends the children
// with the runner (ADR-0083 decision 8). The other platforms have no run lock, so
// no run can be stored there.
const recordsProcesses = false
