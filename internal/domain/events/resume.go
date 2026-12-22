package events

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// SchemaResume is the first event schema (21, ADR-0070, F3.3 T2) with three
// additions made for resuming an interrupted run: the run_resumed event, the
// optional node_finished.value_ref, and the terminal reason
// uncertain_side_effect. A reader of schema 20 or older rejects a newer log as
// an unsupported schema (ADR-0027 decision 3).
const SchemaResume = 21

// RunResumed is appended first by a new process that continues an interrupted
// run. It is a run-scoped fact: it carries no node correlation. Nothing emits
// it before the resume entry point exists (F3.3 T4b).
const RunResumed Type = "run_resumed"

// ReasonUncertainSideEffect is the terminal reason of a node (and of the run it
// ends) that was started, never reached a terminal event and is not replayed on
// resume (F3.3 FR3). It is valid only on a failed node_finished or run_finished
// with failure_kind needs_intervention (an uncertain node entered running, so
// never on node_terminated) and is deliberately not part of ValidReason, the
// cancel-cause vocabulary.
const ReasonUncertainSideEffect = "uncertain_side_effect"

// MaxRuntimeVersion bounds run_resumed.runtime_version in bytes.
const MaxRuntimeVersion = MaxRunContextText

// failureNeedsIntervention is the failure_kind a node or run gets when it
// needs an operator (run.FailureNeedsIntervention; events cannot import run).
const failureNeedsIntervention = "needs_intervention"

var valueRefPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// RunResumedPayload records the classification a resume made: the new
// process's runtime version and the node IDs in each class. It holds IDs only,
// never a value or a path. Every list is present (empty when no node is in
// it) and holds each node ID at most once. Kept, Pending, Uncertain and Waiting
// are disjoint (a node has one class); Retried is a subset of Uncertain (an
// uncertain node runs again only with --retry).
type RunResumedPayload struct {
	RuntimeVersion string   `json:"runtime_version"`
	Kept           []string `json:"kept"`
	Pending        []string `json:"pending"`
	Uncertain      []string `json:"uncertain"`
	Retried        []string `json:"retried"`
	Waiting        []string `json:"waiting"`
}

func (RunResumedPayload) eventPayload() {}

// Clone returns a copy that shares no slice with p.
func (p RunResumedPayload) Clone() RunResumedPayload {
	p.Kept = append([]string{}, p.Kept...)
	p.Pending = append([]string{}, p.Pending...)
	p.Uncertain = append([]string{}, p.Uncertain...)
	p.Retried = append([]string{}, p.Retried...)
	p.Waiting = append([]string{}, p.Waiting...)
	return p
}

// Validate checks the version text and the node lists.
func (p RunResumedPayload) Validate() error {
	version := p.RuntimeVersion
	if version == "" || len(version) > MaxRuntimeVersion || !utf8.ValidString(version) || strings.ContainsAny(version, "\x00\n") {
		return errors.New("invalid run_resumed runtime version")
	}
	classes := []nodeList{{"kept", p.Kept}, {"pending", p.Pending}, {"uncertain", p.Uncertain}, {"waiting", p.Waiting}}
	all := append(append([]nodeList{}, classes...), nodeList{"retried", p.Retried})
	for _, l := range all {
		if err := validateNodeIDList(l.name, l.ids); err != nil {
			return err
		}
	}
	return validateResumeClasses(classes, p.Uncertain, p.Retried)
}

type nodeList struct {
	name string
	ids  []string
}

// validateResumeClasses checks the cross-list rules in fixed list order: no
// node is in two classes, and every retried node is uncertain.
func validateResumeClasses(classes []nodeList, uncertain, retried []string) error {
	owner := map[string]string{}
	for _, l := range classes {
		for _, id := range l.ids {
			if first, dup := owner[id]; dup {
				return fmt.Errorf("run_resumed node %q is in %s and %s", id, first, l.name)
			}
			owner[id] = l.name
		}
	}
	for _, id := range retried {
		if owner[id] != "uncertain" {
			return fmt.Errorf("run_resumed retried node %q is not uncertain", id)
		}
	}
	return nil
}

// validateNodeIDList requires a list (not null) of distinct, non-empty UTF-8
// node IDs. A graph node ID has no length bound, so none is applied here.
func validateNodeIDList(name string, list []string) error {
	if list == nil {
		return fmt.Errorf("run_resumed %s must be a list", name)
	}
	seen := make(map[string]bool, len(list))
	for _, id := range list {
		if strings.TrimSpace(id) == "" || !utf8.ValidString(id) {
			return fmt.Errorf("run_resumed %s holds an invalid node ID", name)
		}
		if seen[id] {
			return fmt.Errorf("run_resumed %s repeats node %q", name, id)
		}
		seen[id] = true
	}
	return nil
}

func validateRunResumed(e Event, p RunResumedPayload) error {
	if e.SchemaVersion != 0 && e.SchemaVersion < SchemaResume {
		return fmt.Errorf("run_resumed requires schema %d", SchemaResume)
	}
	if e.NodeID != "" || e.NodeRunID != "" || e.AttemptID != "" {
		return errors.New("run_resumed must not carry node correlation")
	}
	return p.Validate()
}

// validateNodeFinished checks the terminal reason and the optional value_ref of
// a node_finished.
func validateNodeFinished(e Event, p NodeFinishedPayload) error {
	if err := validateTerminalReason(e, p.Status, p.FailureKind, p.Reason); err != nil {
		return err
	}
	return validateValueRef(e, p)
}

// validateValueRef accepts an absent value_ref everywhere and a present one
// only from SchemaResume, on a succeeded node: the content hash of each
// accepted output port, never the value (F3.3 FR4). Hashes are lowercase hex
// SHA-256 of the private value file; ports are graph identifiers.
func validateValueRef(e Event, p NodeFinishedPayload) error {
	if p.ValueRef == nil {
		return nil
	}
	if e.SchemaVersion != 0 && e.SchemaVersion < SchemaResume {
		return fmt.Errorf("node_finished value_ref requires schema %d", SchemaResume)
	}
	if p.Status != "succeeded" || len(p.ValueRef) == 0 {
		return errors.New("value_ref is only valid, and then non-empty, on a succeeded node")
	}
	for port, hash := range p.ValueRef {
		if !validPortIdentifier(port) || !valueRefPattern.MatchString(hash) {
			return errors.New("invalid value_ref entry")
		}
	}
	return nil
}

// validateUncertainReason checks the schema-21 terminal reason: it needs the
// schema and a needs_intervention failure on a failed node or run.
func validateUncertainReason(e Event, status, failureKind string) error {
	if e.SchemaVersion != 0 && e.SchemaVersion < SchemaResume {
		return fmt.Errorf("terminal reason %s requires schema %d", ReasonUncertainSideEffect, SchemaResume)
	}
	if status != "failed" || failureKind != failureNeedsIntervention {
		return errors.New("uncertain_side_effect is only valid on a failed needs_intervention terminal")
	}
	return nil
}

func cloneValueRef(ref map[string]string) map[string]string {
	if ref == nil {
		return nil
	}
	copied := make(map[string]string, len(ref))
	for port, hash := range ref {
		copied[port] = hash
	}
	return copied
}
