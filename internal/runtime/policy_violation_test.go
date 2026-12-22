package runtime

import (
	"fmt"
	"strings"
	"testing"

	"agentplane/internal/domain/events"
)

// Requirement 18: evidence passes through the run's redactor, is bounded,
// sorted and unique, and the Check Result counts what it could not keep.
func TestViolationEvidenceIsRedactedBoundedAndSorted(t *testing.T) {
	const secret = "s3cr3t-launch-value"
	template := &logRedactor{secrets: [][]byte{[]byte(secret)}, maxLen: len(secret), marker: []byte("[REDACTED]")}
	raw := []string{"/opt/" + secret + "/tool", "/b", "/a", "/a", strings.Repeat("x", events.MaxPolicyEvidenceBytes+1), ""}
	for i := 0; i < events.MaxPolicyEvidence+3; i++ {
		raw = append(raw, fmt.Sprintf("/many/%03d", i))
	}
	violation := boundedViolation(events.PolicyViolationPayload{Permission: events.PolicyPermissionCommands, Reason: events.PolicyReasonLaunchRefused, Evidence: raw}, events.PolicyOutcomeBlocked, pathRedactor(template))
	if err := violation.Validate(); err != nil {
		t.Fatalf("violation does not validate: %v", err)
	}
	for _, entry := range violation.Evidence {
		if strings.Contains(entry, secret) {
			t.Fatalf("evidence holds the secret: %q", entry)
		}
	}
	// 2 dropped (too long, empty) + entries beyond the bound.
	kept := len(violation.Evidence)
	if kept != events.MaxPolicyEvidence || violation.Omitted == 0 || violation.Evidence[0] != "/a" {
		t.Fatalf("evidence = %d entries (first %q), omitted %d", kept, violation.Evidence[0], violation.Omitted)
	}
	check := executionPolicyCheck(violation)
	if err := check.Validate(); err != nil {
		t.Fatalf("check does not validate: %v", err)
	}
	last := check.Evidence[len(check.Evidence)-1]
	if check.Verdict != events.CheckRed || len(check.Evidence) != maxPolicyCheckEvidence+1 || last.Omitted != violation.Omitted+uint64(kept-maxPolicyCheckEvidence) {
		t.Fatalf("check = %s with %d evidence, last omitted %d", check.Verdict, len(check.Evidence), last.Omitted)
	}
}

func TestShellOffViolationCheckHasOneEvidenceEntry(t *testing.T) {
	violation := boundedViolation(events.PolicyViolationPayload{Permission: events.PolicyPermissionShell, Reason: events.PolicyReasonLaunchRefused, Evidence: []string{}}, events.PolicyOutcomeBlocked, func(s string) string { return s })
	check := executionPolicyCheck(violation)
	if err := check.Validate(); err != nil || len(check.Evidence) != 1 || check.Scope.CheckedInputs[0] != events.PolicyPermissionShell {
		t.Fatalf("check = %+v / %v", check, err)
	}
}
