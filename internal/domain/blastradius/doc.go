// Package blastradius computes the blast radius level of an approval request
// (F3.9d, ADR-0078): a pure, total decision table over deterministic facts
// about the nodes a Human node covers. It reads no file system, clock or
// environment and imports only the standard library and other domain packages.
//
// The level is advisory: it never approves, skips a Human node or changes a
// Check Result (F3.9d FR7). Model output is not an input: the closed input type
// has no slot for a model's risk or confidence, and provider-reported changed
// files are ignored (FR2).
package blastradius
