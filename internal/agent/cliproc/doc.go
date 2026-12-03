// Package cliproc holds the provider-neutral helpers that CLI-backed agent
// adapters share: running a child process in an owned process tree and mapping
// its failures to the adapter's diagnostics, a private HOME directory, a
// bounded capture buffer, a strict JSON validity check, the stdin prompt
// layout and the {summary, artifacts} result contract.
package cliproc
