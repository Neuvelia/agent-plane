package events

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// F1.4c, ADR-0067 decision 6: schema 23 adds baseline_check.

func baselineCheckOf(exitCode int) *CheckResult {
	verdict := CheckRed
	if exitCode == 0 {
		verdict = CheckGreen
	}
	return &CheckResult{
		Version: 1, Scope: CheckScope{CheckedInputs: []string{"task"}}, CheckID: "tests", Kind: CheckTestCommand, Verdict: verdict, Reason: fmt.Sprintf("command exited %d", exitCode),
		Evidence: []GateEvidence{{Kind: EvidenceKind(CheckTestCommand), Source: EvidenceSource(CheckTestCommand), ExitCode: &exitCode, Stderr: []byte("line\n")}},
	}
}

func baselineEvent(p BaselineCheckPayload) Event {
	return Event{SchemaVersion: SchemaBaselineCheck, Type: BaselineCheck, Sequence: 3, RunID: "r", GraphID: "g", NodeID: "n", NodeRunID: "nr", Payload: p}
}

func intOf(n int) *int { return &n }

func TestSchemaBaselineCheckFollowsAttemptTier(t *testing.T) {
	if SchemaVersion < SchemaBaselineCheck || SchemaBaselineCheck != SchemaAttemptTier+1 {
		t.Fatalf("SchemaVersion = %d, SchemaBaselineCheck = %d", SchemaVersion, SchemaBaselineCheck)
	}
}

func TestBaselineCheckRoundTripsForEveryClassification(t *testing.T) {
	for name, p := range map[string]BaselineCheckPayload{
		"red":         {Classification: BaselineRed, ExitCode: intOf(2), Check: baselineCheckOf(2)},
		"green":       {Classification: BaselineGreen, ExitCode: intOf(0), Reason: "already passes", Check: baselineCheckOf(0)},
		"exit 126":    {Classification: BaselineCheckBroken, ExitCode: intOf(126), Reason: "broken", Check: baselineCheckOf(126)},
		"exit 127":    {Classification: BaselineCheckBroken, ExitCode: intOf(127), Reason: "broken", Check: baselineCheckOf(127)},
		"not started": {Classification: BaselineCheckBroken, Reason: "could not start"},
	} {
		t.Run(name, func(t *testing.T) {
			encoded, err := json.Marshal(baselineEvent(p))
			if err != nil {
				t.Fatal(err)
			}
			var decoded Event
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(decoded.Payload, p) {
				t.Fatalf("payload = %+v, want %+v", decoded.Payload, p)
			}
			older := strings.Replace(string(encoded), `"event_schema_version":23`, `"event_schema_version":22`, 1)
			if err := json.Unmarshal([]byte(older), &decoded); err == nil || !strings.Contains(err.Error(), "requires schema 23") {
				t.Fatalf("schema 22 error = %v", err)
			}
		})
	}
}

func TestBaselineCheckRejectsInconsistentFacts(t *testing.T) {
	otherKind := baselineCheckOf(1)
	otherKind.Kind = CheckCommand
	for name, p := range map[string]BaselineCheckPayload{
		"unknown classification":          {Classification: "satisfied", ExitCode: intOf(0), Check: baselineCheckOf(0)},
		"red with exit 0":                 {Classification: BaselineRed, ExitCode: intOf(0), Check: baselineCheckOf(0)},
		"red with exit 127":               {Classification: BaselineRed, ExitCode: intOf(127), Check: baselineCheckOf(127)},
		"red without a check":             {Classification: BaselineRed},
		"red with a reason":               {Classification: BaselineRed, Reason: "x", ExitCode: intOf(1), Check: baselineCheckOf(1)},
		"green without a check":           {Classification: BaselineGreen, Reason: "x"},
		"green without a reason":          {Classification: BaselineGreen, ExitCode: intOf(0), Check: baselineCheckOf(0)},
		"broken with exit 1":              {Classification: BaselineCheckBroken, Reason: "x", ExitCode: intOf(1), Check: baselineCheckOf(1)},
		"broken with an oversized reason": {Classification: BaselineCheckBroken, Reason: strings.Repeat("x", MaxBaselineReason+1)},
		"check without an exit code":      {Classification: BaselineRed, Check: baselineCheckOf(1)},
		"exit code without a check":       {Classification: BaselineCheckBroken, Reason: "x", ExitCode: intOf(127)},
		"exit code differs":               {Classification: BaselineRed, ExitCode: intOf(2), Check: baselineCheckOf(1)},
		"another check kind":              {Classification: BaselineRed, ExitCode: intOf(1), Check: otherKind},
	} {
		if baselineEvent(p).Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	valid := BaselineCheckPayload{Classification: BaselineRed, ExitCode: intOf(1), Check: baselineCheckOf(1)}
	withAttempt, withoutNode := baselineEvent(valid), baselineEvent(valid)
	withAttempt.AttemptID, withoutNode.NodeRunID = "a", ""
	if withAttempt.Validate() == nil || withoutNode.Validate() == nil {
		t.Error("accepted a baseline_check of an attempt or without a node run")
	}
}

func TestBaselineCheckRejectsUnknownFields(t *testing.T) {
	line := `{"event_schema_version":23,"type":"baseline_check","timestamp":"2026-11-01T09:00:01Z","sequence":3,"run_id":"r","graph_id":"g","graph_version":"v","node_id":"n","node_run_id":"nr","payload":{"classification":"check_broken","reason":"x","golden_check":{}}}`
	var e Event
	if json.Unmarshal([]byte(line), &e) == nil {
		t.Fatal("accepted an unknown payload field")
	}
}

func TestClonedBaselineCheckSharesNothing(t *testing.T) {
	original := BaselineCheckPayload{Classification: BaselineRed, ExitCode: intOf(1), Check: baselineCheckOf(1)}
	cloned := ClonePayload(original).(BaselineCheckPayload)
	*cloned.ExitCode = 9
	cloned.Check.Evidence[0].Stderr[0] = 'X'
	if *original.ExitCode != 1 || original.Check.Evidence[0].Stderr[0] != 'l' {
		t.Fatal("the clone shares memory with the original")
	}
}
