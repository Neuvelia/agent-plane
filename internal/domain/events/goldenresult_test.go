package events

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// F1.4c, ADR-0067 decision 6: schema 28 adds the golden proof to baseline_check.

func goldenEvent(golden *GoldenResult) Event {
	e := baselineEvent(BaselineCheckPayload{Classification: BaselineRed, ExitCode: intOf(1), Check: baselineCheckOf(1), Golden: golden})
	e.SchemaVersion = SchemaGoldenResult
	return e
}

func TestSchemaGoldenResultFollowsWorkspaceView(t *testing.T) {
	if SchemaVersion < SchemaGoldenResult || SchemaGoldenResult != SchemaWorkspaceView+1 {
		t.Fatalf("SchemaVersion = %d, SchemaGoldenResult = %d", SchemaVersion, SchemaGoldenResult)
	}
}

// roadmap: F1.4c-AC4
func TestGoldenResultRoundTripsAndNeedsSchema28(t *testing.T) {
	for name, golden := range map[string]GoldenResult{
		"green":            {Classification: GoldenGreen, ExitCode: intOf(0), Check: baselineCheckOf(0)},
		"unproven":         {Classification: GoldenCheckUnproven, ExitCode: intOf(3), Reason: "still red", Check: baselineCheckOf(3)},
		"unproven by 127":  {Classification: GoldenCheckUnproven, ExitCode: intOf(127), Reason: "broken", Check: baselineCheckOf(127)},
		"unproven unbegun": {Classification: GoldenCheckUnproven, Reason: "could not start"},
		"broken":           {Classification: GoldenBroken, Reason: "git could not apply the patch"},
	} {
		t.Run(name, func(t *testing.T) {
			event := goldenEvent(&golden)
			encoded, err := json.Marshal(event)
			if err != nil {
				t.Fatal(err)
			}
			var decoded Event
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(decoded.Payload, event.Payload) {
				t.Fatalf("payload = %+v, want %+v", decoded.Payload, event.Payload)
			}
			older := strings.Replace(string(encoded), `"event_schema_version":28`, fmt.Sprintf(`"event_schema_version":%d`, SchemaGoldenResult-1), 1)
			if err := json.Unmarshal([]byte(older), &decoded); err == nil || !strings.Contains(err.Error(), "requires schema 28") {
				t.Fatalf("schema 27 error = %v", err)
			}
		})
	}
}

func TestGoldenResultRejectsInconsistentFacts(t *testing.T) {
	otherKind := baselineCheckOf(1)
	otherKind.Kind = CheckCommand
	for name, golden := range map[string]GoldenResult{
		"unknown classification":     {Classification: "proven", ExitCode: intOf(0), Check: baselineCheckOf(0)},
		"green without a check":      {Classification: GoldenGreen},
		"green with a red exit":      {Classification: GoldenGreen, ExitCode: intOf(1), Check: baselineCheckOf(1)},
		"green with a reason":        {Classification: GoldenGreen, ExitCode: intOf(0), Reason: "x", Check: baselineCheckOf(0)},
		"unproven with exit 0":       {Classification: GoldenCheckUnproven, ExitCode: intOf(0), Reason: "x", Check: baselineCheckOf(0)},
		"unproven without a reason":  {Classification: GoldenCheckUnproven, ExitCode: intOf(1), Check: baselineCheckOf(1)},
		"broken with a check":        {Classification: GoldenBroken, Reason: "x", ExitCode: intOf(1), Check: baselineCheckOf(1)},
		"broken without a reason":    {Classification: GoldenBroken},
		"an oversized reason":        {Classification: GoldenBroken, Reason: strings.Repeat("x", MaxBaselineReason+1)},
		"a check without exit code":  {Classification: GoldenCheckUnproven, Reason: "x", Check: baselineCheckOf(1)},
		"an exit code without check": {Classification: GoldenCheckUnproven, Reason: "x", ExitCode: intOf(1)},
		"exit code differs":          {Classification: GoldenCheckUnproven, Reason: "x", ExitCode: intOf(2), Check: baselineCheckOf(1)},
		"another check kind":         {Classification: GoldenCheckUnproven, Reason: "x", ExitCode: intOf(1), Check: otherKind},
	} {
		if goldenEvent(&golden).Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestOnlyARedBaselineHoldsAGoldenResult(t *testing.T) {
	for _, p := range []BaselineCheckPayload{
		{Classification: BaselineGreen, ExitCode: intOf(0), Reason: "x", Check: baselineCheckOf(0)},
		{Classification: BaselineCheckBroken, Reason: "x"},
	} {
		p.Golden = &GoldenResult{Classification: GoldenBroken, Reason: "x"}
		e := baselineEvent(p)
		e.SchemaVersion = SchemaGoldenResult
		if e.Validate() == nil {
			t.Errorf("%s baseline with a golden proof: accepted", p.Classification)
		}
	}
}

func TestBaselineCheckOfOlderSchemasStillDecodes(t *testing.T) {
	for schema := SchemaBaselineCheck; schema < SchemaGoldenResult; schema++ {
		e := baselineEvent(BaselineCheckPayload{Classification: BaselineRed, ExitCode: intOf(1), Check: baselineCheckOf(1)})
		e.SchemaVersion = schema
		encoded, err := json.Marshal(e)
		var decoded Event
		if err == nil {
			err = json.Unmarshal(encoded, &decoded)
		}
		if err != nil || decoded.Payload.(BaselineCheckPayload).Golden != nil {
			t.Fatalf("schema %d: %v", schema, err)
		}
	}
}

func TestClonedGoldenResultSharesNothing(t *testing.T) {
	original := goldenEvent(&GoldenResult{Classification: GoldenCheckUnproven, ExitCode: intOf(1), Reason: "x", Check: baselineCheckOf(1)}).Payload.(BaselineCheckPayload)
	cloned := ClonePayload(original).(BaselineCheckPayload)
	*cloned.Golden.ExitCode = 9
	cloned.Golden.Check.Evidence[0].Stderr[0] = 'X'
	if *original.Golden.ExitCode != 1 || original.Golden.Check.Evidence[0].Stderr[0] != 'l' {
		t.Fatal("the clone shares memory with the original")
	}
}
