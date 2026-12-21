package runexport

import (
	"encoding/json"
	"io"
	"time"
)

// SchemaVersion is the export_schema_version written by WriteJSON (ADR-0075
// decision 5). It changes only when a field or column is removed, renamed or
// reordered; appending a member does not change it.
const SchemaVersion = 1

// The document types below fix the JSON key order through field order. They
// hold no maps, so the encoding is deterministic. A pointer without omitempty
// is written as null when unknown; every other optional member is omitted.
type jsonDoc struct {
	ExportSchemaVersion int        `json:"export_schema_version"`
	RunID               string     `json:"run_id"`
	GraphID             string     `json:"graph_id"`
	GraphVersion        string     `json:"graph_version"`
	Status              string     `json:"status"`
	StartedAt           *string    `json:"started_at,omitempty"`
	FinishedAt          *string    `json:"finished_at"`
	DurationMS          *int64     `json:"duration_ms"`
	RuntimeVersion      string     `json:"runtime_version,omitempty"`
	Repo                *jsonRepo  `json:"repo,omitempty"`
	EventSchema         jsonSchema `json:"event_schema"`
	Truncated           bool       `json:"truncated"`
	Nodes               []jsonNode `json:"nodes"`
	// Reason is appended after nodes so v1 documents keep their key order
	// (ADR-0075 decision 5 amendment, #335).
	Reason string `json:"reason,omitempty"`
}

type jsonRepo struct {
	Name   string `json:"name,omitempty"`
	ID     string `json:"id,omitempty"`
	Branch string `json:"branch,omitempty"`
	Commit string `json:"commit,omitempty"`
}

type jsonSchema struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

type jsonNode struct {
	NodeID          string        `json:"node_id"`
	NodeType        string        `json:"node_type,omitempty"`
	Status          string        `json:"status"`
	FailureKind     string        `json:"failure_kind,omitempty"`
	DiagnosticCodes []string      `json:"diagnostic_codes,omitempty"`
	DurationMS      *int64        `json:"duration_ms,omitempty"`
	Attempts        []jsonAttempt `json:"attempts"`
}

type jsonAttempt struct {
	Attempt       int         `json:"attempt"`
	Status        string      `json:"status"`
	DurationMS    *int64      `json:"duration_ms,omitempty"`
	Checks        []jsonCheck `json:"checks"`
	HumanDecision string      `json:"human_decision,omitempty"`
	Usage         *jsonUsage  `json:"usage,omitempty"`
}

type jsonCheck struct {
	CheckID    string `json:"check_id"`
	Kind       string `json:"kind"`
	Verdict    string `json:"verdict"`
	Reason     string `json:"reason,omitempty"`
	DurationMS *int64 `json:"duration_ms,omitempty"`
}

type jsonUsage struct {
	InputTokens  *int64  `json:"input_tokens,omitempty"`
	OutputTokens *int64  `json:"output_tokens,omitempty"`
	ProviderCost *string `json:"provider_cost,omitempty"`
	Currency     *string `json:"currency,omitempty"`
	ModelName    *string `json:"model_name,omitempty"`
}

// WriteJSON writes run as one JSON document: UTF-8, two-space indentation,
// fixed key order, no HTML escaping and a trailing newline. The same Run
// always produces the same bytes.
func WriteJSON(w io.Writer, run Run) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(toJSONDoc(run))
}

func toJSONDoc(r Run) jsonDoc {
	doc := jsonDoc{
		ExportSchemaVersion: SchemaVersion,
		RunID:               r.RunID,
		GraphID:             r.GraphID,
		GraphVersion:        r.GraphVersion,
		Status:              r.Status,
		StartedAt:           formatTime(r.StartedAt),
		FinishedAt:          formatTime(r.FinishedAt),
		DurationMS:          r.DurationMS,
		RuntimeVersion:      r.RuntimeVersion,
		EventSchema:         jsonSchema{Min: r.EventSchema.Min, Max: r.EventSchema.Max},
		Truncated:           r.Truncated,
		Nodes:               make([]jsonNode, 0, len(r.Nodes)),
		Reason:              r.Reason,
	}
	if r.Repo != (Repo{}) {
		doc.Repo = &jsonRepo{Name: r.Repo.Name, ID: r.Repo.ID, Branch: r.Repo.Branch, Commit: r.Repo.Commit}
	}
	for _, n := range r.Nodes {
		doc.Nodes = append(doc.Nodes, toJSONNode(n))
	}
	return doc
}

func formatTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339Nano)
	return &s
}

func toJSONNode(n Node) jsonNode {
	out := jsonNode{
		NodeID:          n.NodeID,
		NodeType:        n.NodeType,
		Status:          n.Status,
		FailureKind:     n.FailureKind,
		DiagnosticCodes: n.DiagnosticCodes,
		DurationMS:      n.DurationMS,
		Attempts:        make([]jsonAttempt, 0, len(n.Attempts)),
	}
	for _, a := range n.Attempts {
		out.Attempts = append(out.Attempts, toJSONAttempt(a))
	}
	return out
}

func toJSONAttempt(a Attempt) jsonAttempt {
	out := jsonAttempt{
		Attempt:       a.Number,
		Status:        a.Status,
		DurationMS:    a.DurationMS,
		Checks:        make([]jsonCheck, 0, len(a.Checks)),
		HumanDecision: a.HumanDecision,
	}
	for _, c := range a.Checks {
		out.Checks = append(out.Checks, jsonCheck(c))
	}
	if u := a.Usage; u != nil {
		out.Usage = &jsonUsage{
			InputTokens: u.InputTokens, OutputTokens: u.OutputTokens,
			ProviderCost: u.ProviderCost, Currency: u.Currency, ModelName: u.ModelName,
		}
	}
	return out
}
