package events

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

func decodePayload(data json.RawMessage, target any) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("event payload must be an object")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

// payloadDecoder strictly decodes the payload of one event type.
type payloadDecoder func(data json.RawMessage) (Payload, error)

// decodeAs is the payloadDecoder of the payload type P.
func decodeAs[P Payload](data json.RawMessage) (Payload, error) {
	var payload P
	if err := decodePayload(data, &payload); err != nil {
		return nil, err
	}
	return payload, nil
}

// UnmarshalJSON strictly decodes an event envelope and its typed payload.
func (e *Event) UnmarshalJSON(data []byte) error {
	var wire struct {
		SchemaVersion int             `json:"event_schema_version"`
		Type          Type            `json:"type"`
		Timestamp     time.Time       `json:"timestamp"`
		Sequence      uint64          `json:"sequence"`
		RunID         RunID           `json:"run_id"`
		GraphID       string          `json:"graph_id"`
		GraphVersion  string          `json:"graph_version"`
		NodeID        string          `json:"node_id"`
		NodeRunID     NodeRunID       `json:"node_run_id"`
		AttemptID     AttemptID       `json:"attempt_id"`
		Payload       json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if wire.SchemaVersion < 1 || wire.SchemaVersion > SchemaVersion {
		return fmt.Errorf("unsupported event schema version %d", wire.SchemaVersion)
	}
	if len(wire.Payload) == 0 {
		return errors.New("event payload is missing")
	}
	// Checked before the payload is decoded, so a malformed payload does not hide this error.
	if wire.SchemaVersion == 1 && wire.Type == NodeEvidence {
		return errors.New("node_evidence requires event schema 2")
	}
	payload, err := decodePayloadOf(wire.Type, wire.SchemaVersion, wire.Payload)
	if err != nil {
		return err
	}
	decoded := Event{SchemaVersion: wire.SchemaVersion, Type: wire.Type, Timestamp: wire.Timestamp, Sequence: wire.Sequence, RunID: wire.RunID, GraphID: wire.GraphID, GraphVersion: wire.GraphVersion, NodeID: wire.NodeID, NodeRunID: wire.NodeRunID, AttemptID: wire.AttemptID, Payload: payload}
	if err := decoded.Validate(); err != nil {
		return err
	}
	*e = decoded
	return nil
}

// decodePayloadOf decodes data into the payload type of kind. Each event type
// belongs to exactly one family decoder; a family returns nil for a type it
// does not own.
func decodePayloadOf(kind Type, schema int, data json.RawMessage) (Payload, error) {
	// Schema 4 wrote gate_check with its historical shape.
	if kind == GateCheck && schema == 4 {
		return decodeAs[LegacyGateCheckPayload](data)
	}
	for _, family := range [...]func(Type) payloadDecoder{
		runDecoder, nodeDecoder, attemptDecoder, checkDecoder, decisionDecoder, workspaceDecoder, progressDecoder,
	} {
		if decode := family(kind); decode != nil {
			return decode(data)
		}
	}
	return nil, fmt.Errorf("unknown event type %q", kind)
}

func runDecoder(kind Type) payloadDecoder {
	switch kind {
	case RunStarted:
		return decodeAs[RunStartedPayload]
	case RunResumed:
		return decodeAs[RunResumedPayload]
	case RunInterrupted:
		return decodeAs[RunInterruptedPayload]
	case CancelRequested:
		return decodeAs[CancelRequestedPayload]
	case RunFinished:
		return decodeAs[RunFinishedPayload]
	case DeclaredScopeConflicts:
		return decodeAs[DeclaredScopeConflictsPayload]
	case ValueRecorded:
		return decodeAs[ValueRecordedPayload]
	case ArtifactRecorded:
		return decodeAs[ArtifactRecordedPayload]
	}
	return nil
}

func nodeDecoder(kind Type) payloadDecoder {
	switch kind {
	case NodeReady:
		return decodeAs[NodeReadyPayload]
	case NodeStarted:
		return decodeAs[NodeStartedPayload]
	case LogChunk:
		return decodeAs[LogChunkPayload]
	case NodeEvidence:
		return decodeAs[NodeEvidencePayload]
	case NodeFinished:
		return decodeAs[NodeFinishedPayload]
	case NodeTerminated:
		return decodeAs[NodeTerminatedPayload]
	case ProcessTerminated:
		return decodeAs[ProcessTerminatedPayload]
	case ExecutorAbandoned:
		return decodeAs[ExecutorAbandonedPayload]
	}
	return nil
}

func attemptDecoder(kind Type) payloadDecoder {
	switch kind {
	case AttemptStarted:
		return decodeAs[AttemptStartedPayload]
	case AttemptInput:
		return decodeAs[AttemptInputPayload]
	case AttemptFinished:
		return decodeAs[AttemptFinishedPayload]
	case AttemptDiff:
		return decodeAs[AttemptDiffPayload]
	case UsageRecorded:
		return decodeAs[UsageRecordedPayload]
	case ReturnEnvelope:
		return decodeAs[ReturnEnvelopePayload]
	}
	return nil
}

func checkDecoder(kind Type) payloadDecoder {
	switch kind {
	case GateCheck:
		return decodeAs[GateCheckPayload]
	case BaselineCheck:
		return decodeAs[BaselineCheckPayload]
	}
	return nil
}

func decisionDecoder(kind Type) payloadDecoder {
	switch kind {
	case ApprovalRequested:
		return decodeAs[ApprovalRequestedPayload]
	case ApprovalDecided:
		return decodeAs[ApprovalDecidedPayload]
	case PolicyEvaluated:
		return decodeAs[PolicyEvaluatedPayload]
	case PolicyViolation:
		return decodeAs[PolicyViolationPayload]
	}
	return nil
}

func workspaceDecoder(kind Type) payloadDecoder {
	switch kind {
	case WorkspacePrepared:
		return decodeAs[WorkspacePreparedPayload]
	case WorkspaceIntegrated:
		return decodeAs[WorkspaceIntegratedPayload]
	case WorkspaceConflict:
		return decodeAs[WorkspaceConflictPayload]
	case WorkspaceReleased:
		return decodeAs[WorkspaceReleasedPayload]
	case SourceWorkspaceChanged:
		return decodeAs[SourceWorkspaceChangedPayload]
	}
	return nil
}

func progressDecoder(kind Type) payloadDecoder {
	switch kind {
	case TextDelta:
		return decodeAs[TextDeltaPayload]
	case ToolCallStarted, ToolCallFinished:
		return decodeAs[ToolCallPayload]
	case CommandStarted, CommandFinished:
		return decodeAs[CommandPayload]
	case FileChanged:
		return decodeAs[FileChangedPayload]
	case Status:
		return decodeAs[StatusPayload]
	case ProgressOmitted:
		return decodeAs[ProgressOmittedPayload]
	}
	return nil
}
