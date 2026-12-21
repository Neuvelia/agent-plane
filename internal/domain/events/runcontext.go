package events

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var repoIDPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

// SchemaRunContext is the first event schema (15, ADR-0044) that carries:
//   - the optional provenance fields of run_started (repo_name, repo_id, repo_branch,
//     repo_commit, runtime_version; F2.9, F3.6);
//   - the gate_check kind test_command (F1.4b, ADR-0042);
//   - executor_abandoned (F3.4, ADR-0044).
//
// An older schema never carries them, so a reader of schema 14 rejects a newer
// log with "unsupported event schema version" instead of an unknown field.
const SchemaRunContext = 15

// SchemaAbandonAnyCause is the first event schema (17, ADR-0061, amending
// ADR-0044) whose executor_abandoned reason may be any cancel reason
// (interrupt, user_cancel, sibling_failed as well as the two timeouts). Schema
// 16 belongs to the F2.3b change (#257), which must merge first; a renumber is
// this one constant. A reader of schema 15 or 16 rejects the new reasons, so it
// reports a newer log as an unsupported schema.
const SchemaAbandonAnyCause = 17

// ExecutorAbandoned records that the scheduler stopped waiting for an executor
// that did not return within the abandon bound after a typed cancellation.
// Its goroutine, and any process it owns, may still be running after the run
// ends; the event makes that visible instead of a silent clean cancel.
const ExecutorAbandoned Type = "executor_abandoned"

// MaxRunContextText bounds each run_started provenance field in bytes.
const MaxRunContextText = 256

// ExecutorAbandonedPayload names the cancel reason that the executor ignored
// and the bound the scheduler waited. It holds no paths or command lines.
type ExecutorAbandonedPayload struct {
	Reason  string `json:"reason"`
	BoundMS int64  `json:"bound_ms"`
}

func (ExecutorAbandonedPayload) eventPayload() {}

func requireRunContextSchema(e Event, what string) error {
	if e.SchemaVersion != 0 && e.SchemaVersion < SchemaRunContext {
		return fmt.Errorf("%s requires schema %d", what, SchemaRunContext)
	}
	return nil
}

// validateRunStarted rejects provenance fields below schema 15 and bounds them,
// and max_concurrency below schema 19. repo_name is a base name, never a path.
func validateRunStarted(e Event, p RunStartedPayload) error {
	if err := validateRunMaxConcurrency(e, p); err != nil {
		return err
	}
	fields := []string{p.RepoName, p.RepoID, p.RepoBranch, p.RepoCommit, p.RuntimeVersion}
	if strings.Join(fields, "") == "" {
		return nil
	}
	if err := requireRunContextSchema(e, "run_started provenance"); err != nil {
		return err
	}
	return CheckRunProvenance(p)
}

// CheckRunProvenance reports whether the provenance fields of p are well
// formed (bounded, valid UTF-8, no NUL or newline, repo_name a base name,
// repo_id 16 lowercase hex digits). A producer of best-effort provenance uses
// it to drop a field instead of failing the run (ADR-0044).
func CheckRunProvenance(p RunStartedPayload) error {
	fields := []string{p.RepoName, p.RepoID, p.RepoBranch, p.RepoCommit, p.RuntimeVersion}
	for _, text := range fields {
		if len(text) > MaxRunContextText || !utf8.ValidString(text) || strings.ContainsAny(text, "\x00\n") {
			return errors.New("invalid run_started provenance field")
		}
	}
	if strings.ContainsAny(p.RepoName, `/\`) {
		return errors.New("run_started repo_name must be a base name")
	}
	if p.RepoID != "" && !repoIDPattern.MatchString(p.RepoID) {
		return errors.New("run_started repo_id must be 16 lowercase hex digits")
	}
	return nil
}

func validateExecutorAbandoned(e Event, p ExecutorAbandonedPayload) error {
	if err := requireRunContextSchema(e, string(ExecutorAbandoned)); err != nil {
		return err
	}
	if e.NodeID == "" || e.NodeRunID == "" {
		return errors.New("executor_abandoned requires node and node-run IDs")
	}
	if err := validateAbandonReason(e, p.Reason); err != nil {
		return err
	}
	if p.BoundMS < 0 || p.BoundMS > MaxProcessMS {
		return errors.New("executor_abandoned bound_ms out of range")
	}
	return nil
}

// validateAbandonReason accepts every cancel reason, but the three that are not
// timeouts only from schema 17 (ADR-0061); an older reader rejects them.
func validateAbandonReason(e Event, reason string) error {
	if !ValidReason(reason) {
		return fmt.Errorf("invalid executor_abandoned reason %q", reason)
	}
	if !isTimeoutReason(reason) && e.SchemaVersion != 0 && e.SchemaVersion < SchemaAbandonAnyCause {
		return fmt.Errorf("executor_abandoned reason %q requires schema %d", reason, SchemaAbandonAnyCause)
	}
	return nil
}

// isTimeoutReason reports whether reason is one of the two timeout reasons,
// the only executor_abandoned reasons valid before schema 17.
func isTimeoutReason(reason string) bool {
	return reason == ReasonNodeTimeout || reason == ReasonRunTimeout
}
