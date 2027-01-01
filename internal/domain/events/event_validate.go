package events

import (
	"errors"
	"fmt"
)

// payloadFamily checks an event whose payload belongs to one family of events.
// It returns the event type of the payload and true, or false when the payload
// is not of this family. The type is empty when the payload fits several event
// types and the event has none of them.
type payloadFamily func(e Event) (Type, bool, error)

// Validate checks the event envelope before it becomes a serialized fact.
func (e Event) Validate() error {
	if err := validateEnvelopeSchema(e); err != nil {
		return err
	}
	payloadType, err := validatePayload(e)
	if err != nil {
		return err
	}
	if e.Type != payloadType {
		return fmt.Errorf("event %q has payload for %q", e.Type, payloadType)
	}
	return validateProgress(e.Type, e.Payload)
}

func validateEnvelopeSchema(e Event) error {
	if e.SchemaVersion < 0 || e.SchemaVersion > SchemaVersion {
		return fmt.Errorf("unsupported event schema version %d", e.SchemaVersion)
	}
	if beforeSchema(e, 3) && (IsNormalized(e.Type) || e.Type == ProgressOmitted) {
		return errors.New("progress requires event schema 3")
	}
	if beforeSchema(e, 2) && e.Type == NodeEvidence {
		return errors.New("node_evidence requires event schema 2")
	}
	if beforeSchema(e, 4) && e.Type == GateCheck {
		return errors.New("gate_check requires event schema 4")
	}
	return nil
}

// beforeSchema reports whether e is stamped with a schema older than first. An
// event that is not stamped yet (0) is of the current schema.
func beforeSchema(e Event, first int) bool {
	return e.SchemaVersion != 0 && e.SchemaVersion < first
}

// validatePayload runs the checks of the payload's family and returns the event
// type the payload belongs to.
func validatePayload(e Event) (Type, error) {
	for _, family := range [...]payloadFamily{
		validateRunPayload, validateNodePayload, validateAttemptPayload, validateCheckPayload,
		validateDecisionPayload, validateWorkspacePayload, validateProgressPayload,
	} {
		if payloadType, known, err := family(e); known {
			return payloadType, err
		}
	}
	return "", fmt.Errorf("event %q has no supported payload", e.Type)
}

func validateRunPayload(e Event) (Type, bool, error) {
	switch p := e.Payload.(type) {
	case RunStartedPayload:
		return RunStarted, true, validateRunStarted(e, p)
	case RunResumedPayload:
		return RunResumed, true, validateRunResumed(e, p)
	case RunInterruptedPayload:
		return RunInterrupted, true, validateRunInterrupted(e, p)
	case CancelRequestedPayload:
		return CancelRequested, true, validateCancelRequested(e, p)
	case RunFinishedPayload:
		return RunFinished, true, validateTerminalReason(e, p.Status, p.FailureKind, p.Reason)
	case DeclaredScopeConflictsPayload:
		return DeclaredScopeConflicts, true, validateDeclaredScopeConflicts(e, p)
	case ValueRecordedPayload:
		return ValueRecorded, true, validateValueRecorded(e, p)
	case ArtifactRecordedPayload:
		return ArtifactRecorded, true, validateArtifactRecorded(e, p)
	}
	return "", false, nil
}

func validateNodePayload(e Event) (Type, bool, error) {
	switch p := e.Payload.(type) {
	case NodeReadyPayload:
		return NodeReady, true, nil
	case NodeStartedPayload:
		return NodeStarted, true, nil
	case LogChunkPayload:
		return LogChunk, true, nil
	case NodeEvidencePayload:
		return NodeEvidence, true, nil
	case NodeFinishedPayload:
		return NodeFinished, true, validateNodeFinished(e, p)
	case NodeTerminatedPayload:
		return NodeTerminated, true, validateTerminalReason(e, p.Status, p.FailureKind, p.Reason)
	case ProcessTerminatedPayload:
		return ProcessTerminated, true, validateProcessTerminated(e, p)
	case ExecutorAbandonedPayload:
		return ExecutorAbandoned, true, validateExecutorAbandoned(e, p)
	}
	return "", false, nil
}

func validateAttemptPayload(e Event) (Type, bool, error) {
	switch p := e.Payload.(type) {
	case AttemptStartedPayload:
		return AttemptStarted, true, validateAttempt(e)
	case AttemptInputPayload:
		return AttemptInput, true, validateAttempt(e)
	case AttemptFinishedPayload:
		return AttemptFinished, true, validateAttempt(e)
	case AttemptDiffPayload:
		return AttemptDiff, true, validateWith(e, validateAttemptDiffEnvelope, p)
	case UsageRecordedPayload:
		return UsageRecorded, true, validateUsageRecorded(e, p)
	case ReturnEnvelopePayload:
		return ReturnEnvelope, true, validateReturnEnvelope(e, p)
	}
	return "", false, nil
}

func validateCheckPayload(e Event) (Type, bool, error) {
	switch p := e.Payload.(type) {
	case LegacyGateCheckPayload:
		if e.SchemaVersion != 4 {
			return GateCheck, true, errors.New("legacy gate_check requires schema 4")
		}
		return GateCheck, true, p.Validate()
	case GateCheckPayload:
		return GateCheck, true, validateGateCheck(e, p)
	case BaselineCheckPayload:
		return BaselineCheck, true, validateBaselineCheck(e, p)
	}
	return "", false, nil
}

// validateDecisionPayload covers what a person or the execution policy decided.
func validateDecisionPayload(e Event) (Type, bool, error) {
	switch p := e.Payload.(type) {
	case ApprovalRequestedPayload:
		return ApprovalRequested, true, validateApprovalRequested(e, p)
	case ApprovalDecidedPayload:
		return ApprovalDecided, true, validateWith(e, validateApproval, p)
	case PolicyEvaluatedPayload:
		return PolicyEvaluated, true, validateWith(e, validatePolicy, p)
	case PolicyViolationPayload:
		return PolicyViolation, true, validatePolicyViolation(e, p)
	}
	return "", false, nil
}

func validateWorkspacePayload(e Event) (Type, bool, error) {
	switch p := e.Payload.(type) {
	case WorkspacePreparedPayload:
		return WorkspacePrepared, true, validateWith(e, validateWorkspace, p)
	case WorkspaceIntegratedPayload:
		return WorkspaceIntegrated, true, validateWith(e, validateWorkspace, p)
	case WorkspaceConflictPayload:
		return WorkspaceConflict, true, validateWith(e, validateWorkspace, p)
	case WorkspaceReleasedPayload:
		return WorkspaceReleased, true, validateWith(e, validateWorkspace, p)
	case SourceWorkspaceChangedPayload:
		return SourceWorkspaceChanged, true, validateWith(e, validateWorkspace, p)
	}
	return "", false, nil
}

// validateProgressPayload only finds the type; validateProgress checks the
// content once the type is known to match.
func validateProgressPayload(e Event) (Type, bool, error) {
	switch e.Payload.(type) {
	case TextDeltaPayload:
		return TextDelta, true, nil
	case ToolCallPayload:
		return oneOf(e.Type, ToolCallStarted, ToolCallFinished), true, nil
	case CommandPayload:
		return oneOf(e.Type, CommandStarted, CommandFinished), true, nil
	case FileChangedPayload:
		return FileChanged, true, nil
	case StatusPayload:
		return Status, true, nil
	case ProgressOmittedPayload:
		return ProgressOmitted, true, nil
	}
	return "", false, nil
}

// oneOf returns kind when it is started or finished, else no type.
func oneOf(kind, started, finished Type) Type {
	if kind == started || kind == finished {
		return kind
	}
	return ""
}

// validateWith checks the envelope first and the payload's own rules after it.
func validateWith(e Event, envelope func(Event) error, p interface{ Validate() error }) error {
	if err := envelope(e); err != nil {
		return err
	}
	return p.Validate()
}

func validateDeclaredScopeConflicts(e Event, p DeclaredScopeConflictsPayload) error {
	if beforeSchema(e, 7) {
		return errors.New("declared conflicts require schema 7")
	}
	return p.Validate()
}

func validateReturnEnvelope(e Event, p ReturnEnvelopePayload) error {
	if err := returnEnvelopeSchema(e, p); err != nil {
		return err
	}
	if err := p.Validate(); err != nil {
		return err
	}
	if p.SourceRunID != e.RunID || p.SourceNodeID != e.NodeID || p.SourceNodeRunID != e.NodeRunID || p.AttemptID != e.AttemptID || p.SourceGraphVersion != e.GraphVersion {
		return errors.New("return envelope source does not match event")
	}
	return nil
}

func returnEnvelopeSchema(e Event, p ReturnEnvelopePayload) error {
	if beforeSchema(e, 7) {
		return errors.New("return envelope requires schema 7")
	}
	if len(p.Evidence) == 0 {
		return nil
	}
	switch p.Evidence[0].Kind {
	case EvidenceKind(CheckChangedFilesScope):
		if beforeSchema(e, 8) {
			return errors.New("changed-files return envelope requires schema 8")
		}
	case EvidenceKind(CheckTestCommand):
		return requireRunContextSchema(e, "test_command return envelope")
	}
	return nil
}

func validateGateCheck(e Event, p GateCheckPayload) error {
	if err := gateCheckSchema(e, p.Kind); err != nil {
		return err
	}
	return p.Validate()
}

// gateCheckSchema checks that the event's schema has Check Results of kind.
func gateCheckSchema(e Event, kind CheckKind) error {
	if beforeSchema(e, 5) {
		return errors.New("full check result requires schema 5")
	}
	if kind == CheckChangedFilesScope && beforeSchema(e, 8) {
		return errors.New("changed-files scope requires schema 8")
	}
	if kind == CheckTestCommand {
		return requireRunContextSchema(e, "test_command check")
	}
	if isPolicyCheckKind(kind) && beforeSchema(e, SchemaPolicy) {
		return fmt.Errorf("%s check requires schema %d", kind, SchemaPolicy)
	}
	return nil
}

func validateApprovalRequested(e Event, p ApprovalRequestedPayload) error {
	if err := validateApproval(e); err != nil {
		return err
	}
	if err := validateBlastRadiusSchema(e, p); err != nil {
		return err
	}
	return p.Validate()
}

func validatePolicyViolation(e Event, p PolicyViolationPayload) error {
	if err := validatePolicy(e); err != nil {
		return err
	}
	if err := validatePolicyViolationSchema(e, p); err != nil {
		return err
	}
	return p.Validate()
}
