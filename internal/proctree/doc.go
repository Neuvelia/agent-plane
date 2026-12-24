// Package proctree starts a child process and owns its whole process tree.
//
// Terminate follows one contract on every platform: request a graceful stop,
// wait a bounded grace, force, verify the tree is empty, and report how it
// ended. Terminate signals only a tree this process created (a Unix process
// group or a Windows Job Object the package made), never a process found by PID
// or name. The one exception is TerminateRecorded: a group that an earlier
// runner recorded, proven again before every signal (ADR-0083, Linux and macOS).
package proctree
