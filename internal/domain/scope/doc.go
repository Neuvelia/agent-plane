// Package scope holds the one scope matcher shared by the changed-files Gate
// (F1.8, ADR-0016) and execution policy (F3.9). Normalize turns scope rules
// into the canonical form and Allows decides whether one observed path is
// inside them. ValidatePattern is the strict path-form check, and
// NormalizePolicy combines it with Normalize for policy patterns.
// It reads no file system and imports only the standard library and the events
// package that owns the unit scope grammar.
package scope
