// Package model holds the parts of the tool-less "model" Agent adapter (F1.6b,
// ADR-0066) that need no wiring. Client builds a prompt from the task, the named
// files and the previous Check Result, refuses remote egress without consent or
// with a resolved secret in it, makes one chat completion over HTTP and returns
// the reply. Apply parses that reply, plans the new file contents and writes
// them inside an exact list of allowed files. The reply is untrusted input. It
// is parsed and written, never executed.
//
// The package-private adapter combines Client and Apply. Nothing in the product calls this
// package, and registration, endpoint flags, graph config, events and Check
// Results are still missing.
package model
