package model

import (
	"context"
	"slices"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// adapter binds one tier's endpoint and consent. It remains package-private
// until the preflight and registration decisions in F1.6b are settled.
type adapter struct {
	client   Client
	endpoint Endpoint
	model    string
	key      secrets.Value
	egress   Egress
	secrets  []secrets.ScanTarget
}

// ID identifies the tool-less adapter independently of the selected model.
func (adapter) ID() agent.AdapterID { return "model" }

// Detect describes the configured endpoint without a network probe.
func (a adapter) Detect(ctx context.Context) (agent.CapabilityReport, error) {
	if ctx.Err() != nil {
		return agent.CapabilityReport{}, callError(ctx, ClassCanceled)
	}
	if a.endpoint.isZero() || !validModelName(a.model) || !validKey(a.key.Reveal()) {
		return agent.CapabilityReport{DisplayName: string(a.ID())}, nil
	}
	return agent.CapabilityReport{
		Available: true, DisplayName: string(a.ID()) + " (" + a.endpoint.Name() + ")",
		Workspace: new(true), CorrectionFeedback: new(true), Cancellation: new(true), Streaming: new(false),
		UsageReporting: new(true),
	}, nil
}

// Execute checks cancellation before committing edits. Once started, Apply
// must finish its transaction or rollback even if the caller cancels.
func (a adapter) Execute(ctx context.Context, input agent.AgentExecutionInput) (agent.AgentExecutionOutput, error) {
	if ctx.Err() != nil {
		return agent.AgentExecutionOutput{}, callError(ctx, ClassCanceled)
	}
	completion, err := a.client.Complete(ctx, Call{
		Endpoint: a.endpoint, Model: a.model, Key: a.key, Egress: a.egress, Secrets: a.secrets, Input: input,
	})
	// An unusable response can still be billed. Keep the provider facts even
	// when no changes can be published.
	output := agent.AgentExecutionOutput{Usage: completion.Usage}
	if err != nil {
		return output, err
	}
	if ctx.Err() != nil {
		return output, callError(ctx, ClassCanceled)
	}
	result, err := Apply(input.Workspace, input.AllowedPaths, completion.Reply)
	if err != nil {
		return output, editFailure(err)
	}
	output.ChangedFiles = reportedFiles(result)
	return output, nil
}

// A temporary file that could not be removed is also an observable write.
func reportedFiles(result Result) []agent.ChangedFile {
	paths := slices.Concat(result.Changed, result.Leftovers)
	slices.Sort(paths)
	files := make([]agent.ChangedFile, len(paths))
	for index, path := range paths {
		files[index] = agent.ChangedFile{Path: path, Provenance: agent.ProvenanceReported}
	}
	return files
}
