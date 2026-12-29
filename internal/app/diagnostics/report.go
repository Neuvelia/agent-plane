// Package diagnostics builds the F3.11 document a person attaches to a public
// issue (ADR-0076). The document is an allowlist: its types hold only closed
// vocabularies, fixed formats and numbers, and every string that comes from the
// store, the environment or a tool is checked before it is copied into them.
package diagnostics

import "time"

// Version is diagnostics_version, the version of the Document contract.
const Version = 1

// RecentRuns is how many of the newest runs the document lists.
const RecentRuns = 20

// Document is the whole diagnostics file. A field that is not declared here
// cannot be emitted.
type Document struct {
	DiagnosticsVersion int          `json:"diagnostics_version"`
	GeneratedAt        *time.Time   `json:"generated_at"`
	Runtime            Runtime      `json:"runtime"`
	OS                 OS           `json:"os"`
	Capabilities       Capabilities `json:"capabilities"`
	SelfCheck          SelfCheck    `json:"self_check"`
	Store              Store        `json:"store"`
}

// Runtime describes the build of the engine.
type Runtime struct {
	Version   string `json:"version"`
	GoVersion string `json:"go_version"`
}

// OS is the platform the engine was built for.
type OS struct {
	Name string `json:"name"`
	Arch string `json:"arch"`
}

// Capabilities has the shape of the ADR-0025 report without max_concurrency,
// which only `serve` has.
type Capabilities struct {
	Version   int        `json:"version"`
	CheckedAt *time.Time `json:"checked_at"`
	Engine    Engine     `json:"engine"`
	Tools     []Tool     `json:"tools"`
}

// Engine is the engine row of the capability report.
type Engine struct {
	Version string `json:"version"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
}

// Tool is one row of the capability report.
type Tool struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Status  string `json:"status"`
	Version string `json:"version"`
	Reason  string `json:"reason"`
}

// Self-check reason codes, the closed set of a failed self-check.
const (
	SelfCheckRunNotSucceeded = "run_not_succeeded"
	SelfCheckRetryMissing    = "retry_not_observed"
	SelfCheckInternal        = "internal"
)

// SelfCheck is the result of the runner self-check.
type SelfCheck struct {
	Passed bool   `json:"passed"`
	Reason string `json:"reason,omitempty"`
}

// Store is the health of the run store. Readable is absent without a store, and
// the details are present only for a readable one.
type Store struct {
	Present  bool  `json:"present"`
	Readable *bool `json:"readable,omitempty"`
	*Health
}

// Health is what a readable store reports. StoreFormat is null when store.json
// cannot be read.
type Health struct {
	StoreFormat     *int            `json:"store_format"`
	TotalBytes      int64           `json:"total_bytes"`
	RunsByStatus    StatusCounts    `json:"runs_by_status"`
	InterruptedRuns int             `json:"interrupted_runs"`
	UnreadableRuns  int             `json:"unreadable_runs"`
	EventSchemas    *SchemaVersions `json:"event_schema_versions"`
	RecentRuns      []Run           `json:"recent_runs"`
}

// StatusCounts counts runs by the closed set of statuses.
type StatusCounts struct {
	Running     int `json:"running"`
	Interrupted int `json:"interrupted"`
	Succeeded   int `json:"succeeded"`
	Failed      int `json:"failed"`
	Cancelled   int `json:"cancelled"`
	Corrupt     int `json:"corrupt"`
	Unsupported int `json:"unsupported"`
	Unknown     int `json:"unknown"`
}

// SchemaVersions bounds the event schema versions seen in the store.
type SchemaVersions struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

// Run is one of the newest runs: identifiers, timings and error codes only.
type Run struct {
	RunID        string     `json:"run_id"`
	Status       string     `json:"status"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
	DurationMS   *int64     `json:"duration_ms,omitempty"`
	GraphVersion string     `json:"graph_version,omitempty"`
	FailureKind  string     `json:"failure_kind,omitempty"`
	Reason       string     `json:"reason,omitempty"`
}
