// Package model holds the deterministic part of the tool-less "model" Agent
// adapter (F1.6b, ADR-0066): it parses a model's edit reply, plans the new file
// contents and writes them inside an exact list of allowed files. The reply is
// untrusted input. It is parsed and written, never executed.
//
// The adapter itself (HTTP, prompts, egress, usage, events and registration) is
// not implemented yet.
package model
