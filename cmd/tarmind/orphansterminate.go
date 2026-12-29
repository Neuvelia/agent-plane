package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/Neuvelia/tarmind/internal/app/orphans"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/store"
)

// terminationOutcome is what `runs orphans --terminate` did to one group. The
// first four are stored in a resolved line.
type terminationOutcome string

const (
	outcomeGraceful      = terminationOutcome(store.ProcessGraceful)
	outcomeForced        = terminationOutcome(store.ProcessForced)
	outcomeAlreadyExited = terminationOutcome(store.ProcessAlreadyExited)
	outcomeLeaked        = terminationOutcome(store.ProcessLeaked)
	// outcomeLeaderGone: the group could no longer be proven to be ours.
	outcomeLeaderGone = terminationOutcome(orphans.LeaderGone)
	// outcomeUnverifiable: a signal could not be sent (ADR-0083 decision 6).
	outcomeUnverifiable = terminationOutcome(orphans.Unverifiable)
	// outcomeRefused: the group is one that is never signalled, or that cannot
	// be ruled out.
	outcomeRefused terminationOutcome = "refused"
	// outcomeNotAttempted: the command was interrupted before a signal.
	outcomeNotAttempted terminationOutcome = "not_attempted"
)

// stored reports whether an outcome gets a resolved line.
func (o terminationOutcome) stored() bool {
	return o == outcomeGraceful || o == outcomeForced || o == outcomeAlreadyExited || o == outcomeLeaked
}

// emptied reports whether the group is known to have no member left.
func (o terminationOutcome) emptied() bool {
	return o == outcomeGraceful || o == outcomeForced || o == outcomeAlreadyExited
}

// cliTermination is the answer of `runs orphans --terminate`.
type cliTermination struct {
	RunID string `json:"run_id"`
	// Record is false when the run has no process record.
	Record bool `json:"record"`
	// Complete is false when processes may exist that are not listed.
	Complete  bool                 `json:"complete"`
	Groups    []cliTerminatedGroup `json:"groups"`
	LeftAlone []cliLeftAlone       `json:"left_alone"`
}

type cliTerminatedGroup struct {
	PID     int                `json:"pid"`
	Outcome terminationOutcome `json:"outcome"`
	Entries []cliProcessEntry  `json:"entries"`
}

type cliLeftAlone struct {
	cliProcessEntry
	Reason orphans.SkipReason `json:"reason"`
}

// orphanTerminator is what the command needs besides the record. Tests replace
// stop and protected, so that nothing is signalled.
type orphanTerminator struct {
	reporter  processReporter
	stop      func(context.Context, proctree.Identity, proctree.Policy) (proctree.Outcome, error)
	protected func() ([]int, error)
}

func newOrphanTerminator(runStore store.Store) orphanTerminator {
	return orphanTerminator{reporter: newProcessReporter(runStore), stop: proctree.TerminateRecorded, protected: commandProcessGroups}
}

// commandProcessGroups names the groups of this command and of its parent.
func commandProcessGroups() ([]int, error) {
	self, err := proctree.ReadProcess(os.Getpid())
	if err != nil {
		return nil, err
	}
	groups := []int{self.Group}
	if os.Getppid() < 1 { // the parent is outside this pid namespace
		return groups, nil
	}
	parent, err := proctree.ReadProcess(os.Getppid())
	switch {
	case errors.Is(err, proctree.ErrNoProcess):
		return groups, nil
	case err != nil:
		return nil, err
	}
	return append(groups, parent.Group), nil
}

// terminateOrphans stops the confirmed groups of one run (ADR-0083 decision 5).
// The run lock is held from before the record is read until the command ends.
func terminateOrphans(ctx context.Context, t orphanTerminator, request orphansRequest, stdout, stderr io.Writer) int {
	fail := func(code int, kind string, err error) int {
		return commandError(orphansName, "error", kind, err, nil, request.jsonMode, stdout, stderr, code)
	}
	locked, err := t.reporter.store.LockProcessRecord(request.runID)
	switch {
	case errors.Is(err, store.ErrNoRun) || !store.ValidRunID(request.runID):
		return fail(exitRun, "input", explainUnknownRun(err, request.runID, t.reporter.store.Dir))
	case errors.Is(err, store.ErrRunLocked):
		return fail(exitInternal, "run_locked", fmt.Errorf("run_locked: run %s is held by a runner or another command; nothing was signalled", request.runID))
	case err != nil:
		return fail(exitInternal, "internal", err)
	}
	defer func() { _ = locked.Close() }() // the process ends; so does the lock
	selection, answer, err := t.selectTargets(ctx, locked, request.runID)
	switch {
	case ctx.Err() != nil:
		return interruptedCommand(orphansName, ctx.Err(), request.jsonMode, stdout, stderr)
	case err != nil:
		return fail(exitInternal, "internal", err)
	case selection.RunnerAlive:
		return fail(exitInternal, "runner_alive", fmt.Errorf("runner_alive: a runner of run %s is still executing it; nothing was signalled", request.runID))
	}
	answer.Groups = t.terminateTargets(ctx, locked, selection.Targets, request.policy, stderr)
	return writeTermination(answer, terminationCode(ctx, answer), request.jsonMode, stdout, stderr)
}

// selectTargets classifies the record under the lock. A run without a record has
// nothing to select.
func (t orphanTerminator) selectTargets(ctx context.Context, locked *store.LockedRecord, runID string) (orphans.Selection, cliTermination, error) {
	answer := cliTermination{RunID: runID, Groups: []cliTerminatedGroup{}, LeftAlone: []cliLeftAlone{}}
	stored, err := locked.Segments()
	if errors.Is(err, fs.ErrNotExist) {
		return orphans.Selection{}, answer, nil
	}
	if err != nil {
		return orphans.Selection{}, answer, err
	}
	reports, err := t.reporter.classifier.Classify(ctx, recordSegments(stored))
	if err != nil {
		return orphans.Selection{}, answer, err
	}
	protected, protectedErr := t.protected()
	selection := orphans.Select(reports, protected)
	if protectedErr != nil && len(selection.Targets) > 0 {
		return orphans.Selection{}, answer, fmt.Errorf("the process group of this command cannot be read, so nothing is signalled: %w", protectedErr)
	}
	answer.Record, answer.Complete = true, true
	for _, segment := range reports {
		answer.Complete = answer.Complete && segment.Complete
	}
	for _, skipped := range selection.Skipped {
		answer.LeftAlone = append(answer.LeftAlone, cliLeftAlone{cliProcessEntry: processEntry(skipped.Entry), Reason: skipped.Reason})
	}
	return selection, answer, nil
}

// terminateTargets takes the groups one after the other and records each result
// at once. After an interrupt no further group is started.
func (t orphanTerminator) terminateTargets(ctx context.Context, locked *store.LockedRecord, targets []orphans.Target, policy proctree.Policy, stderr io.Writer) []cliTerminatedGroup {
	groups := []cliTerminatedGroup{}
	warned := false
	for _, target := range targets {
		group := cliTerminatedGroup{PID: target.Leader.PID, Outcome: outcomeNotAttempted}
		if ctx.Err() == nil {
			out, err := t.stop(ctx, proctree.Identity(target.Leader), policy)
			group.Outcome = outcomeOf(out, err)
		}
		for _, e := range target.Entries {
			group.Entries = append(group.Entries, processEntry(e))
			if !group.Outcome.stored() {
				continue
			}
			if err := locked.Resolve(e.Number, store.ProcessOutcome(group.Outcome)); err != nil && !warned {
				warned = true
				_, _ = fmt.Fprintf(stderr, "warning: what was done could not be recorded: %v\n", err) // a lost line has nowhere to go
			}
		}
		groups = append(groups, group)
	}
	return groups
}

// outcomeOf maps the answer of proctree.TerminateRecorded.
func outcomeOf(out proctree.Outcome, err error) terminationOutcome {
	var leak *proctree.LeakError
	switch {
	case err == nil:
		return terminationOutcome(out.Method)
	case errors.As(err, &leak):
		return outcomeLeaked
	case errors.Is(err, proctree.ErrProofLost):
		return outcomeLeaderGone
	case errors.Is(err, proctree.ErrRefused):
		return outcomeRefused
	case errors.Is(err, context.Canceled):
		return outcomeNotAttempted
	}
	return outcomeUnverifiable
}

// terminationCode is 130 after an interrupt, 1 while a confirmed group may have a
// member left, and 0 otherwise.
func terminationCode(ctx context.Context, answer cliTermination) int {
	if ctx.Err() != nil {
		return exitInterrupted
	}
	for _, group := range answer.Groups {
		if !group.Outcome.emptied() {
			return exitInternal
		}
	}
	for _, e := range answer.LeftAlone {
		if e.State == orphans.Confirmed {
			return exitInternal
		}
	}
	return exitOK
}
