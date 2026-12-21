package events

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// SchemaBlastRadius is the first event schema (20, ADR-0078 decision 3, F3.9d
// T3) whose approval_requested may carry blast_radius: the level the engine
// computed for the request and the reasons behind it. A log written before it
// decodes with the field absent ("not computed"); a reader of schema 19 or
// older rejects a newer log as an unsupported schema (ADR-0027 decision 3).
const SchemaBlastRadius = 20

// MaxBlastRadiusReasons bounds the reasons of one request like the approval
// context items (F3.9d FR6); the rest are counted in omitted_reasons.
const MaxBlastRadiusReasons = MaxApprovalContextItems

// BlastRadiusLevel is the recorded level, from the closed set L1 < L2 < L3.
type BlastRadiusLevel string

// The three v0 levels (ADR-0078 decision 1).
const (
	BlastRadiusL1 BlastRadiusLevel = "L1"
	BlastRadiusL2 BlastRadiusLevel = "L2"
	BlastRadiusL3 BlastRadiusLevel = "L3"
)

// BlastRadiusCode is a reason code from the closed list of F3.9d FR6.
type BlastRadiusCode string

// Reason codes: one per row of the F3.9d FR1 table plus computation_failed.
const (
	BlastRadiusReadOnly           BlastRadiusCode = "read_only"
	BlastRadiusContained          BlastRadiusCode = "contained"
	BlastRadiusWritesInScope      BlastRadiusCode = "writes_in_scope"
	BlastRadiusScopeViolation     BlastRadiusCode = "scope_violation"
	BlastRadiusScopeUndeclared    BlastRadiusCode = "scope_undeclared"
	BlastRadiusSecretAssigned     BlastRadiusCode = "secret_assigned"
	BlastRadiusEnvironmentRef     BlastRadiusCode = "environment_ref"
	BlastRadiusPermissionDeclared BlastRadiusCode = "permission_declared"
	BlastRadiusPermissionUnknown  BlastRadiusCode = "permission_unknown"
	BlastRadiusFactsMissing       BlastRadiusCode = "facts_missing"
	BlastRadiusComputationFailed  BlastRadiusCode = "computation_failed"
)

var blastRadiusCodes = map[BlastRadiusCode]bool{
	BlastRadiusReadOnly: true, BlastRadiusContained: true, BlastRadiusWritesInScope: true,
	BlastRadiusScopeViolation: true, BlastRadiusScopeUndeclared: true, BlastRadiusSecretAssigned: true,
	BlastRadiusEnvironmentRef: true, BlastRadiusPermissionDeclared: true, BlastRadiusPermissionUnknown: true,
	BlastRadiusFactsMissing: true, BlastRadiusComputationFailed: true,
}

// BlastRadiusReason names the covered node a level came from and the table row
// that matched. Path is set only on scope_violation: a workspace-relative,
// redacted path bounded like an approval context value. Never a value.
type BlastRadiusReason struct {
	Code   BlastRadiusCode `json:"code"`
	NodeID string          `json:"node_id"`
	Path   string          `json:"path,omitempty"`
}

// BlastRadius is the advisory level of one approval request (F3.9d FR6). It
// only adds attention: it never approves, skips a Human node or changes a
// Check Result (FR7).
type BlastRadius struct {
	Level          BlastRadiusLevel    `json:"level"`
	Reasons        []BlastRadiusReason `json:"reasons"`
	OmittedReasons int                 `json:"omitted_reasons,omitempty"`
}

// Clone returns a copy that shares no slice with b; nil stays nil.
func (b *BlastRadius) Clone() *BlastRadius {
	if b == nil {
		return nil
	}
	copied := *b
	copied.Reasons = append([]BlastRadiusReason{}, b.Reasons...)
	return &copied
}

// Validate checks the closed level and code sets and the bounds.
func (b BlastRadius) Validate() error {
	if b.Level != BlastRadiusL1 && b.Level != BlastRadiusL2 && b.Level != BlastRadiusL3 {
		return fmt.Errorf("unknown blast radius level %q", b.Level)
	}
	if b.Reasons == nil {
		return errors.New("blast radius reasons must be a list")
	}
	if len(b.Reasons) > MaxBlastRadiusReasons || b.OmittedReasons < 0 {
		return errors.New("blast radius reasons exceed limit")
	}
	for _, reason := range b.Reasons {
		if err := reason.validate(); err != nil {
			return err
		}
	}
	return nil
}

func (r BlastRadiusReason) validate() error {
	if !blastRadiusCodes[r.Code] {
		return fmt.Errorf("unknown blast radius reason code %q", r.Code)
	}
	// A graph node ID has no length bound (graph identifier rule), so only
	// presence and UTF-8 are checked: a bound here would make a valid graph's
	// approval_requested invalid at emission.
	if strings.TrimSpace(r.NodeID) == "" || !utf8.ValidString(r.NodeID) {
		return errors.New("blast radius reason requires a node ID")
	}
	if r.Path == "" {
		return nil
	}
	if r.Code != BlastRadiusScopeViolation || len(r.Path) > MaxApprovalContextValue || !utf8.ValidString(r.Path) {
		return errors.New("invalid blast radius reason path")
	}
	return nil
}

// validateBlastRadiusSchema accepts an absent blast_radius on every schema and
// a present one only from SchemaBlastRadius.
func validateBlastRadiusSchema(e Event, p ApprovalRequestedPayload) error {
	if p.BlastRadius == nil {
		return nil
	}
	if e.SchemaVersion != 0 && e.SchemaVersion < SchemaBlastRadius {
		return fmt.Errorf("approval_requested blast_radius requires schema %d", SchemaBlastRadius)
	}
	return nil
}
