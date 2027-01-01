package resume

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The preconditions on processes (ADR-0083 decision 7): a free run lock does not
// prove that nobody executes the run any more.

// ProcessRecordState says what the caller found of the run's owned-process
// record. The zero value means that it did not look, which is never "nothing is
// alive".
type ProcessRecordState int

const (
	// ProcessRecordNotObserved is the zero value: Build fails on it.
	ProcessRecordNotObserved ProcessRecordState = iota
	// ProcessRecordRead means the record was read; Findings holds what it says.
	ProcessRecordRead
	// ProcessRecordAbsent means the run has no record.
	ProcessRecordAbsent
	// ProcessRecordUnreadable means there is a record that cannot be used.
	ProcessRecordUnreadable
	// ProcessRecordNotKept means this platform writes no record (Windows).
	ProcessRecordNotKept
)

// ProcessFindingKind is one thing a record that was read says.
type ProcessFindingKind int

const (
	// FindingLiveRunner means a recorded runner is alive.
	FindingLiveRunner ProcessFindingKind = iota + 1
	// FindingStoppableOrphan means a confirmed process that
	// `runs orphans --terminate` can stop.
	FindingStoppableOrphan
	// FindingOrphan means a confirmed process that the command leaves alone.
	FindingOrphan
	// FindingLeaderGone means a group lives on without its recorded leader.
	FindingLeaderGone
	// FindingUnidentified means a process may have been started and has no identity.
	FindingUnidentified
	// FindingUnverifiableProcess means a recorded process cannot be compared.
	FindingUnverifiableProcess
	// FindingUnverifiableRunner means a recorded runner cannot be compared.
	FindingUnverifiableRunner
	// FindingIncompleteRecord means the record of this boot misses processes.
	FindingIncompleteRecord
)

// ProcessFinding is one finding and the process it is about.
type ProcessFinding struct {
	Kind ProcessFindingKind
	// PID is 0 when no process is known.
	PID int
}

// ProcessFacts is what the caller learned about the processes of the run, under
// the run lock. A process that is gone or belongs to another boot is no finding.
type ProcessFacts struct {
	Record   ProcessRecordState
	Findings []ProcessFinding
}

// WarningCode identifies what a resume cannot rule out.
type WarningCode string

// The warnings of a resume, in the order a plan lists them: those about
// processes, the one about secrets, then those about retried nodes. A plan that
// only finishes the run has those about unrecorded graph outputs instead of the
// last two groups.
const (
	WarnUnverifiableRunner  WarningCode = "unverifiable_runner"
	WarnLeaderGone          WarningCode = "leader_gone"
	WarnUnidentified        WarningCode = "unidentified"
	WarnUnverifiableProcess WarningCode = "unverifiable_process"
	WarnRecordIncomplete    WarningCode = "record_incomplete"
	WarnNoRecord            WarningCode = "no_record"
	WarnRecordUnreadable    WarningCode = "record_unreadable"
	WarnRecordNotKept       WarningCode = "record_not_kept"
	WarnSecretsNotCompared  WarningCode = "secrets_not_compared"
	WarnLeftoversRestored   WarningCode = "leftovers_restored"
	WarnLeftoversIncomplete WarningCode = "leftovers_incomplete"
	WarnDecisionNotFinished WarningCode = "decision_not_finished"
	// WarnDecisionFromRecord names a decision taken over from the log.
	WarnDecisionFromRecord WarningCode = "decision_from_record"
	// WarnOutputUnrecorded names a graph output that has no recorded value.
	WarnOutputUnrecorded WarningCode = "graph_output_unrecorded"
)

// Warning is one finding that does not stop a resume. Text names the finding and
// the remaining risk for the operator; it holds the run ID, process ids, node
// IDs and, quoted and not redacted, workspace paths.
type Warning struct {
	Code WarningCode
	// PIDs are the processes the finding is about, sorted; never nil.
	PIDs []int
	Text string
}

type findingWarning struct {
	kind ProcessFindingKind
	code WarningCode
	text string
}

// findingWarnings is every finding that only warns, in the order of the codes.
var findingWarnings = []findingWarning{
	{FindingUnverifiableRunner, WarnUnverifiableRunner, "a recorded runner cannot be verified (another pid namespace, or a value or line that cannot be read): a runner that lost its log may still be alive where it cannot be seen, and this resume would then run next to it"},
	{FindingLeaderGone, WarnLeaderGone, "a recorded process group has members but no longer its leader: they may be processes of this run that still write, or those of another program"},
	{FindingUnidentified, WarnUnidentified, "a process may have been started that cannot be identified: it may still be running"},
	{FindingUnverifiableProcess, WarnUnverifiableProcess, "a recorded process cannot be verified: it may still be running"},
	{FindingIncompleteRecord, WarnRecordIncomplete, "the process record of this boot is incomplete: processes it does not list may still be running"},
}

var recordWarnings = map[ProcessRecordState]Warning{
	ProcessRecordAbsent:     {Code: WarnNoRecord, Text: "the run has no process record: a runner or a process that still executes it cannot be seen"},
	ProcessRecordUnreadable: {Code: WarnRecordUnreadable, Text: "the process record cannot be used: a runner or a process that still executes the run cannot be seen"},
	ProcessRecordNotKept:    {Code: WarnRecordNotKept, Text: "this platform keeps no process record: a runner that lost its log and is still alive cannot be seen, and this resume would then run next to it"},
}

// checkProcesses refuses a resume next to a live runner or process, the runner
// first, and returns what the record cannot rule out. Nothing is stopped.
func checkProcesses(runID string, facts ProcessFacts) ([]Warning, error) {
	if facts.Record != ProcessRecordRead {
		warning, known := recordWarnings[facts.Record]
		if !known {
			return nil, errors.New("resume: the owned-process record of the run was not looked at")
		}
		warning.PIDs = []int{}
		return []Warning{warning}, nil
	}
	if runners, found := pidsOf(facts.Findings, FindingLiveRunner); found {
		return nil, refuseRunnerAlive(runners)
	}
	if refusal := refuseOrphans(runID, facts.Findings); refusal != nil {
		return nil, refusal
	}
	return processWarnings(facts.Findings), nil
}

// pidsOf returns the processes of the findings of kind, sorted and each once,
// and whether there is such a finding at all.
func pidsOf(findings []ProcessFinding, kind ProcessFindingKind) (pids []int, found bool) {
	pids = []int{}
	for _, finding := range findings {
		if finding.Kind != kind {
			continue
		}
		found = true
		if finding.PID > 0 {
			pids = append(pids, finding.PID)
		}
	}
	slices.Sort(pids)
	return slices.Compact(pids), found
}

func pidList(pids []int) string {
	texts := make([]string, len(pids))
	for i, pid := range pids {
		texts[i] = strconv.Itoa(pid)
	}
	return "pid " + strings.Join(texts, ", ")
}

func refuseRunnerAlive(pids []int) *Refusal {
	return &Refusal{
		Code: CodeRunnerAlive, PIDs: pids,
		Detail: "a runner of this run is still alive (" + pidList(pids) + "): wait for it to end or stop it. A server that lost the log of the run and could not close its process record counts until it exits, so stopping that server clears this",
	}
}

// refuseOrphans names the command only for the processes it can stop: advice
// that leads nowhere is worse than none.
func refuseOrphans(runID string, findings []ProcessFinding) *Refusal {
	stoppable, canStop := pidsOf(findings, FindingStoppableOrphan)
	others, cannot := pidsOf(findings, FindingOrphan)
	if !canStop && !cannot {
		return nil
	}
	detail := "processes of this run are still alive."
	if canStop {
		detail += fmt.Sprintf(" Stop %s with `tarmind runs orphans %s --terminate`.", pidList(stoppable), runID)
	}
	if cannot {
		detail += fmt.Sprintf(" `runs orphans --terminate` does not stop %s (its runner cannot be verified, it shares the process group of this command, or that group cannot be read): stop it yourself, or resume after it has ended.", pidList(others))
	}
	all := slices.Concat(stoppable, others)
	slices.Sort(all)
	return &Refusal{Code: CodeOrphanAlive, PIDs: slices.Compact(all), Detail: detail}
}

func processWarnings(findings []ProcessFinding) []Warning {
	warnings := []Warning{}
	for _, w := range findingWarnings {
		pids, found := pidsOf(findings, w.kind)
		if !found {
			continue
		}
		text := w.text
		if len(pids) > 0 {
			text += " (" + pidList(pids) + ")"
		}
		warnings = append(warnings, Warning{Code: w.code, PIDs: pids, Text: text})
	}
	return warnings
}

// recordedDecisionWarnings names each decision this resume takes over from the
// log: that of a node that ended and so is not asked again.
func recordedDecisionWarnings(h *history, classes map[string]class) []Warning {
	warnings := []Warning{}
	for _, id := range slices.Sorted(maps.Keys(classes)) {
		node := h.nodes[id]
		if node.decision == "" || (classes[id] != classKept && classes[id] != classSettled) {
			continue
		}
		warnings = append(warnings, Warning{
			Code: WarnDecisionFromRecord, PIDs: []int{},
			Text: fmt.Sprintf("node %q is not asked again: the run record holds the decision %s, recorded at %s", id, node.decision, node.decidedAt.UTC().Format(time.RFC3339)),
		})
	}
	return warnings
}

// decisionWarnings names each retried node that already holds a decision: the
// retry asks again, and the person may not expect that.
func decisionWarnings(retried []string, decided map[string]string) []Warning {
	warnings := []Warning{}
	for _, id := range retried {
		if decision, ok := decided[id]; ok {
			warnings = append(warnings, Warning{
				Code: WarnDecisionNotFinished, PIDs: []int{},
				Text: fmt.Sprintf("node %q was already decided (%s), but its end is not recorded; the retry asks for a decision again", id, decision),
			})
		}
	}
	return warnings
}

// secretsWarning says what a resume cannot know about secrets (F3.3-Q15): it
// stores nothing to compare their values with.
func secretsWarning() Warning {
	return Warning{
		Code: WarnSecretsNotCompared, PIDs: []int{},
		Text: "the values of secrets are not compared with those of the first process: if one was changed since, the old value may be in stored outputs, is no longer redacted and can reach the local log and the output of this command (stdout, --json). The files an interrupted step left in a shared workspace are searched for the present values only",
	}
}
