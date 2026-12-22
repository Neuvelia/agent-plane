// Package resume plans how an interrupted run continues (F3.3, ADR-0070). Build
// is a pure function of the recorded events, the facts a caller gathered about
// files, the graph and refs, and the operator's node flags. It performs no I/O
// and emits nothing: a caller that receives a Plan appends run_resumed and
// executes it; a caller that receives an error appends nothing.
//
// Work whose side effects are uncertain is never planned to run without the
// operator naming it with --retry, and accepted work is never planned to run.
package resume
