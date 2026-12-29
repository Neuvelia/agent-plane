package diagnostics

import (
	"context"
	"fmt"
	"time"
)

// StoreFacts is what a RunLister read. Its strings are untrusted.
type StoreFacts struct {
	Present, Readable    bool
	Format               *int
	TotalBytes           int64
	StatusCounts         map[string]int
	MinSchema, MaxSchema int
	Recent               []RunFacts
}

// RunFacts is one stored run as read. DurationMS is nil without a
// run_finished event.
type RunFacts struct {
	RunID, Status, GraphVersion string
	StartedAt                   time.Time
	FinishedAt                  *time.Time
	DurationMS                  *int64
	FailureKind, Reason         string
}

// RunLister reads the run store without changing it.
type RunLister interface {
	Inspect(ctx context.Context, recent int) (StoreFacts, error)
}

// CapabilityDetector reports what this machine can run. Its strings are
// untrusted.
type CapabilityDetector interface {
	Detect(ctx context.Context) Capabilities
}

// SelfChecker runs the runner self-check.
type SelfChecker interface {
	SelfCheck(ctx context.Context) SelfCheck
}

// Sources are everything a document is built from.
type Sources struct {
	Runs         RunLister
	Capabilities CapabilityDetector
	SelfCheck    SelfChecker
	Now          func() time.Time
	Runtime      Runtime
	OS           OS
}

// Build reads the sources and keeps only what the allowlist admits. It fails
// when the store cannot be inspected at all or ctx ends, so a cancelled command
// never presents a partial document.
func Build(ctx context.Context, src Sources) (Document, error) {
	facts, err := src.Runs.Inspect(ctx, RecentRuns)
	if err != nil {
		return Document{}, fmt.Errorf("inspect the run store: %w", err)
	}
	doc := Document{
		DiagnosticsVersion: Version,
		GeneratedAt:        utc(src.Now()),
		Runtime:            checkRuntime(src.Runtime),
		OS:                 OS{Name: matching(platformPattern, src.OS.Name), Arch: matching(platformPattern, src.OS.Arch)},
		Capabilities:       checkCapabilities(src.Capabilities.Detect(ctx)),
		SelfCheck:          checkSelfCheck(src.SelfCheck.SelfCheck(ctx)),
		Store:              storeHealth(facts),
	}
	if err := ctx.Err(); err != nil {
		return Document{}, err
	}
	return doc, nil
}
