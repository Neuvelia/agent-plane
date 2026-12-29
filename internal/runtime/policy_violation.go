package runtime

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// executionPolicyCheckID is the check_id of the red Check Result that
// accompanies a blocked node (F3.9 requirement 16).
const executionPolicyCheckID = "execution_policy"

// maxPolicyCheckEvidence leaves one of the 32 Check Result evidence slots for
// the entry that counts what did not fit.
const maxPolicyCheckEvidence = 31

// boundedViolation makes an executor's violation recordable (requirement 18):
// every evidence entry passes through the run's redactor, entries that are
// empty, too long or not valid text are counted as omitted instead of kept,
// and the rest is sorted, unique and cut to the event bound.
func boundedViolation(violation events.PolicyViolationPayload, outcome string, redact func(string) string) events.PolicyViolationPayload {
	kept := make([]string, 0, len(violation.Evidence))
	omitted := violation.Omitted
	for _, entry := range violation.Evidence {
		entry = redact(entry)
		if !recordableEvidence(entry) {
			omitted++
			continue
		}
		kept = append(kept, entry)
	}
	slices.Sort(kept)
	kept = slices.Compact(kept)
	if len(kept) > events.MaxPolicyEvidence {
		omitted += uint64(len(kept) - events.MaxPolicyEvidence)
		kept = kept[:events.MaxPolicyEvidence]
	}
	return events.PolicyViolationPayload{Permission: violation.Permission, Reason: violation.Reason, Outcome: outcome, Evidence: kept, Omitted: omitted}
}

func recordableEvidence(entry string) bool {
	return entry != "" && len(entry) <= events.MaxPolicyEvidenceBytes && utf8.ValidString(entry) && !strings.ContainsRune(entry, 0)
}

// executionPolicyCheck is the red Check Result of a blocked node: its reason
// is the violation's, its checked input the permission, and its evidence the
// violation's evidence as paths (already redacted and bounded), with a last
// entry counting what did not fit. A violation without evidence still carries
// one entry, because a red result needs at least one.
func executionPolicyCheck(violation events.PolicyViolationPayload) events.GateCheckPayload {
	evidence := make([]events.GateEvidence, 0, min(len(violation.Evidence), maxPolicyCheckEvidence)+1)
	for _, path := range violation.Evidence[:min(len(violation.Evidence), maxPolicyCheckEvidence)] {
		entry := policyEvidence()
		entry.Path = path
		evidence = append(evidence, entry)
	}
	omitted := violation.Omitted + uint64(len(violation.Evidence)-min(len(violation.Evidence), maxPolicyCheckEvidence))
	if omitted > 0 || len(evidence) == 0 {
		entry := policyEvidence()
		entry.Omitted = omitted
		evidence = append(evidence, entry)
	}
	return events.GateCheckPayload{
		Version: 1, CheckID: executionPolicyCheckID, Kind: events.CheckExecutionPolicy, Verdict: events.CheckRed, Reason: violation.Reason,
		Scope: events.CheckScope{CheckedInputs: []string{violation.Permission}}, Evidence: evidence,
	}
}

func policyEvidence() events.GateEvidence {
	return events.GateEvidence{Kind: events.EvidenceKind(events.CheckExecutionPolicy), Source: events.EvidenceSource(events.CheckExecutionPolicy)}
}
