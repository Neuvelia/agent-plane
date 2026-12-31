package main

import (
	"encoding/json"
	"fmt"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"io"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/store"
)

type cliError struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
	// The rest is set only for a refused `runs resume`: the E_RESUME_* code and
	// what it names.
	Code   resume.Code `json:"code,omitempty"`
	Nodes  []string    `json:"nodes,omitempty"`
	PIDs   []int       `json:"pids,omitempty"`
	Values []cliValue  `json:"values,omitempty"`
	Paths  []cliPath   `json:"paths,omitempty"`
	Steps  []cliStep   `json:"steps,omitempty"`
}

// cliStep is what --retry of one uncertain node does besides running it.
type cliStep struct {
	NodeID          string `json:"node_id"`
	DeletesWorktree string `json:"deletes_worktree,omitempty"`
	Decision        string `json:"decision,omitempty"`
}

// cliValue is one value a refusal names; NodeID is empty for a graph input.
type cliValue struct {
	NodeID string `json:"node_id,omitempty"`
	Port   string `json:"port"`
	SHA256 string `json:"sha256,omitempty"`
}

// cliPath is one workspace path a refusal names.
type cliPath struct {
	NodeID string `json:"node_id"`
	Path   string `json:"path"`
	// AcceptedBy names, comma separated, the accepted nodes whose work the path
	// may hold; absent when there is none.
	AcceptedBy string `json:"accepted_by,omitempty"`
}

// cliWarning is one thing `runs resume` tells the operator besides the result.
type cliWarning struct {
	Code resume.WarningCode `json:"code"`
	PIDs []int              `json:"pids"`
	Text string             `json:"text"`
}

type cliNode struct {
	AcceptedAttemptID events.AttemptID `json:"accepted_attempt_id,omitempty"`
	NodeID            string           `json:"node_id"`
	NodeRunID         events.NodeRunID `json:"node_run_id"`
	Status            run.NodeState    `json:"status"`
	FailureKind       run.FailureKind  `json:"failure_kind,omitempty"`
	Reason            run.CancelReason `json:"reason,omitempty"`
}

// cliOutput is one graph output. Redacted is set when Value is a masked copy;
// a withheld value is null and keeps its declared Type (F3.8).
type cliOutput struct {
	Name     string          `json:"name"`
	Type     graph.ValueType `json:"type"`
	Value    any             `json:"value"`
	Redacted bool            `json:"redacted,omitempty"`
}

type cliFailure struct {
	NodeID      string             `json:"node_id,omitempty"`
	Kind        run.FailureKind    `json:"kind"`
	Message     string             `json:"message,omitempty"`
	Diagnostics []graph.Diagnostic `json:"diagnostics"`
}

// cliIsolation is the optional F3.1 result object. It is absent, not empty,
// for a run in which no node used isolation, so existing documents are unchanged.
// BaseSHA is absent when only the worktree of a golden patch is listed (F1.4c):
// no isolated node gave the run a base commit.
type cliIsolation struct {
	BaseSHA          string            `json:"base_sha,omitempty"`
	IntegratedRef    string            `json:"integrated_ref,omitempty"`
	IntegratedCommit string            `json:"integrated_commit,omitempty"`
	Units            []cliIsolatedUnit `json:"units"`
	Retained         []cliRetained     `json:"retained"`
	// Views exists only for a run that built a view (F3.1b).
	Views []cliView `json:"views,omitempty"`
}

type cliView struct {
	NodeID string   `json:"node_id"`
	Ref    string   `json:"ref"`
	Commit string   `json:"commit"`
	Units  []string `json:"units"`
}

type cliIsolatedUnit struct {
	NodeID     string `json:"node_id"`
	Ref        string `json:"ref"`
	Commit     string `json:"commit"`
	Integrated bool   `json:"integrated"`
}

type cliRetained struct {
	NodeID        string `json:"node_id"`
	Path          string `json:"path"`
	Reason        string `json:"reason"`
	CleanupAdvice string `json:"cleanup_advice,omitempty"`
}

type cliDocument struct {
	SchemaVersion int                 `json:"cli_schema_version"`
	Command       string              `json:"command"`
	Status        string              `json:"status"`
	Reason        run.CancelReason    `json:"reason,omitempty"`
	GraphID       string              `json:"graph_id,omitempty"`
	GraphVersion  string              `json:"graph_version,omitempty"`
	RunID         events.RunID        `json:"run_id,omitempty"`
	Diagnostics   []graph.Diagnostic  `json:"diagnostics"`
	Nodes         *[]cliNode          `json:"nodes,omitempty"`
	Outputs       *[]cliOutput        `json:"outputs,omitempty"`
	Events        *[]events.Event     `json:"events,omitempty"`
	Artifacts     *[]cliArtifact      `json:"artifacts,omitempty"`
	Isolation     *cliIsolation       `json:"workspace_isolation,omitempty"`
	Usage         *cliUsage           `json:"usage,omitempty"`
	Runs          *[]store.Summary    `json:"runs,omitempty"`
	Prune         *cliPrune           `json:"prune,omitempty"`
	Permissions   *permissions.Report `json:"permissions,omitempty"`
	// Processes is what `runs show` knows about the run's processes, and
	// ProcessReports the answer of `runs orphans` (ADR-0083).
	Processes      *cliProcessReport   `json:"processes,omitempty"`
	ProcessReports *[]cliProcessReport `json:"process_reports,omitempty"`
	// Termination is the answer of `runs orphans --terminate`.
	Termination *cliTermination `json:"termination,omitempty"`
	// Worktrees is the answer of `runs worktrees` (ADR-0095).
	Worktrees *cliWorktrees `json:"worktrees,omitempty"`
	// DiagnosticsBundle is the F3.11 document of `diagnostics --json` without
	// --output. Diagnostics above keeps its meaning.
	DiagnosticsBundle json.RawMessage `json:"diagnostics_bundle,omitempty"`
	Truncated         bool            `json:"truncated,omitempty"`
	ResumeCount       int             `json:"resume_count,omitempty"`
	// Warnings is set by `runs resume` only, empty included.
	Warnings *[]cliWarning `json:"warnings,omitempty"`
	Failure  *cliFailure   `json:"failure"`
	Error    *cliError     `json:"error"`
}

func nonNilDiagnostics(diagnostics []graph.Diagnostic) []graph.Diagnostic {
	if diagnostics == nil {
		return []graph.Diagnostic{}
	}
	return diagnostics
}

func writeJSON(w, stderr io.Writer, document cliDocument, code int) int {
	document.SchemaVersion = 1
	if err := json.NewEncoder(exactBytes(w)).Encode(document); err != nil {
		fmt.Fprintf(stderr, "write JSON output: %v\n", err)
		return exitInternal
	}
	return code
}

func documentForRun(result run.Result, diagnostics []graph.Diagnostic) cliDocument {
	nodes := make([]cliNode, 0, len(result.Nodes))
	outputs := make([]cliOutput, 0, len(result.Outputs))
	events := result.Events
	doc := cliDocument{Command: "run", Status: string(result.State), Reason: result.Reason, GraphID: result.GraphID, GraphVersion: result.GraphVersion, RunID: result.RunID, Diagnostics: nonNilDiagnostics(diagnostics), Nodes: &nodes, Outputs: &outputs, Events: &events}
	for _, node := range result.Nodes {
		entry := cliNode{NodeID: node.NodeID, NodeRunID: node.NodeRunID, AcceptedAttemptID: node.AcceptedAttemptID, Status: node.State, Reason: node.Reason}
		if node.Failure != nil {
			entry.FailureKind = node.Failure.Kind
		}
		nodes = append(nodes, entry)
	}
	for _, output := range result.Outputs {
		outputs = append(outputs, outputForJSON(output))
	}
	doc.Isolation = isolationForJSON(result.Isolation)
	if result.Failure != nil {
		failure := result.Failure
		doc.Failure = &cliFailure{NodeID: failure.NodeID, Kind: failure.Kind, Diagnostics: nonNilDiagnostics(failure.Diagnostics)}
		if failure.Err != nil {
			doc.Failure.Message = failure.Err.Error()
		}
	}
	return doc
}

func outputForJSON(output run.PortValue) cliOutput {
	if output.Withheld != "" {
		return cliOutput{Name: output.Name, Type: output.Withheld, Redacted: true}
	}
	return cliOutput{Name: output.Name, Type: output.Value.Type(), Value: valueForJSON(output.Value), Redacted: output.Redacted}
}

func isolationForJSON(iso *run.IsolationResult) *cliIsolation {
	if iso == nil {
		return nil
	}
	out := &cliIsolation{BaseSHA: iso.BaseSHA, IntegratedRef: iso.IntegratedRef, IntegratedCommit: iso.IntegratedCommit, Units: []cliIsolatedUnit{}, Retained: []cliRetained{}}
	for _, v := range iso.Views {
		out.Views = append(out.Views, cliView{NodeID: v.NodeID, Ref: v.Ref, Commit: v.Commit, Units: append([]string{}, v.Units...)})
	}
	for _, u := range iso.Units {
		out.Units = append(out.Units, cliIsolatedUnit{NodeID: u.NodeID, Ref: u.Ref, Commit: u.Commit, Integrated: u.Integrated})
	}
	for _, r := range iso.Retained {
		out.Retained = append(out.Retained, cliRetained{NodeID: r.NodeID, Path: r.Path, Reason: r.Reason, CleanupAdvice: r.CleanupAdvice})
	}
	return out
}

func valueForJSON(value graph.Value) any {
	switch value.Type() {
	case graph.ValueTypeString:
		v, _ := value.AsString()
		return v
	case graph.ValueTypeNumber:
		v, _ := value.AsNumber()
		return v
	case graph.ValueTypeBoolean:
		v, _ := value.AsBoolean()
		return v
	case graph.ValueTypeJSON:
		v, _ := value.AsJSON()
		return json.RawMessage(v)
	case graph.ValueTypeArtifactRef:
		v, _ := value.AsArtifactRef()
		return v
	default:
		panic(fmt.Sprintf("unexpected graph output value type %q", value.Type()))
	}
}
