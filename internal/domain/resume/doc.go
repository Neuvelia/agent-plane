// Package resume plans how an interrupted run continues (F3.3, ADR-0070). Build
// is a pure function of the recorded events, the facts a caller gathered about
// files, the graph and refs, and the operator's node flags. It performs no I/O
// and emits nothing: a caller that receives a Plan appends run_resumed and
// executes it; a caller that receives an error appends nothing.
//
// Precondition: the log is complete, meaning every node that started has its
// node_started in it, and no process still executes the run. Build cannot check
// this. The runtime does not guarantee it yet: after a persist error a run keeps
// executing while its log has stopped and its lock is free, so nodes that ran
// look pending. The F3.3 spec requires closing that gap before T4b uses a Plan.
//
// Under that precondition, work whose recorded side effects are uncertain is
// planned to run only when the operator names it with --retry, and work recorded
// as accepted is never planned to run. A plan whose Finish ends the run starts no
// node at all, reads no value or workspace and moves no ref.
package resume
