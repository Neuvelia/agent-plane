// Package agent defines the provider-neutral coding-agent execution boundary.
package agent

import (
	"context"
	"encoding/json"
	"github.com/Neuvelia/tarmind/internal/domain/run"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

type AdapterID string

// AgentAdapter is implemented by a coding-agent provider outside execution-core.
// Execute must honor ctx and wrap its cancellation cause when cancellation ends work.
// An adapter that knows what a call used returns that Usage beside its error too:
// a failed or cancelled attempt spent it (F3.10a, ADR-0107). Usage is one final
// total per call, not a per-turn count: only the first report of a call counts.
type AgentAdapter interface {
	ID() AdapterID
	Detect(context.Context) (CapabilityReport, error)
	Execute(context.Context, AgentExecutionInput) (AgentExecutionOutput, error)
}

// Optional capability flags use nil for unknown and non-nil false for known lack of support.
// For Streaming, StructuredOutput and UsageReporting alone, an adapter claims true
// only for what a run of its real CLI has shown, and false only for what its own
// code does not do (ADR-0109).
type CapabilityReport struct {
	CorrectionFeedback *bool   `json:"correction_feedback,omitempty"`
	Available          bool    `json:"available"`
	DisplayName        string  `json:"display_name,omitempty"`
	Version            *string `json:"version,omitempty"`
	Cancellation       *bool   `json:"cancellation,omitempty"`
	Streaming          *bool   `json:"streaming,omitempty"`
	// StructuredOutput is true when the CLI is given a JSON Schema for its final
	// answer and the answer is read from the CLI's structured result.
	StructuredOutput *bool `json:"structured_output,omitempty"`
	UsageReporting   *bool `json:"usage_reporting,omitempty"`
	Workspace        *bool `json:"workspace,omitempty"`
}

// SecretAdapter is an optional capability of an adapter that accepts a login
// secret from secret_env (ADR-0101): it names the variables it accepts, and
// reads them from AgentExecutionInput.SecretEnv into the environment of its CLI
// process and nowhere else. The answer must not depend on any value.
type SecretAdapter interface {
	AgentAdapter
	AcceptsSecret(variable string) bool
}

// AgentExecutionInput contains only explicitly authored references, not resolved
// files, environment values or hidden repository context. SecretEnv is the one
// exception that holds values.
type AgentExecutionInput struct {
	Feedback        *run.CorrectionFeedback `json:"feedback,omitempty"`
	Task            string                  `json:"task"`
	Workspace       string                  `json:"workspace"`
	AllowedPaths    []string                `json:"allowed_paths,omitempty"`
	ContextRefs     []string                `json:"context_refs,omitempty"`
	EnvironmentRefs []string                `json:"environment_refs,omitempty"`
	// SecretEnv holds the node's secret_env values its adapter accepts. It is
	// never serialized.
	SecretEnv secrets.Env      `json:"-"`
	RunID     events.RunID     `json:"run_id,omitempty"`
	NodeRunID events.NodeRunID `json:"node_run_id,omitempty"`
	AttemptID events.AttemptID `json:"attempt_id,omitempty"`
}

type FileProvenance string

const (
	ProvenanceReported FileProvenance = "reported"
	ProvenanceObserved FileProvenance = "observed"
)

type ChangedFile struct {
	Path       string         `json:"path"`
	Provenance FileProvenance `json:"provenance"`
}

type ArtifactReference struct {
	Ref  string `json:"ref"`
	Name string `json:"name,omitempty"`
}

// Nil fields distinguish unknown usage from provider-reported zero.
type UsageMetadata struct {
	InputTokens  *int64  `json:"input_tokens,omitempty"`
	OutputTokens *int64  `json:"output_tokens,omitempty"`
	ModelName    *string `json:"model_name,omitempty"`
	ProviderCost *string `json:"provider_cost,omitempty"`
	Currency     *string `json:"currency,omitempty"`
}

type AgentExecutionOutput struct {
	Summary      string              `json:"summary,omitempty"`
	ChangedFiles []ChangedFile       `json:"changed_files,omitempty"`
	Artifacts    []ArtifactReference `json:"artifacts,omitempty"`
	// RawMetadata is validated JSON that execution-core passes through without interpretation.
	// Adapters must not intentionally put secrets in it.
	RawMetadata json.RawMessage `json:"raw_metadata,omitempty"`
	Usage       *UsageMetadata  `json:"usage,omitempty"`
}

// ProgressAdapter reports only safe observable statuses; the base adapter remains compatible.
type ProgressAdapter interface {
	ExecuteWithProgress(context.Context, AgentExecutionInput, func(string, []byte)) (AgentExecutionOutput, error)
}

// NormalizedProgressAdapter supplies public observable progress, with runtime
// correlation/redaction and no provider-specific fields. Legacy adapters remain valid.
type NormalizedProgressAdapter interface {
	ExecuteWithNormalizedProgress(context.Context, AgentExecutionInput, func(events.Type, events.Payload)) (AgentExecutionOutput, error)
}
