package cliproc_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

func contract(f *failRecorder) cliproc.ResultContract {
	return cliproc.ResultContract{MaxBytes: 256, Missing: "MISSING", Fields: "FIELDS", Fail: f.fail}
}

func TestResultContractAcceptsSummaryAndArtifacts(t *testing.T) {
	var f failRecorder
	out, err := contract(&f).Parse(json.RawMessage(`{"summary":"done","artifacts":[{"ref":"a.go"},{"ref":"b.go","name":"B"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := agent.AgentExecutionOutput{Summary: "done", Artifacts: []agent.ArtifactReference{{Ref: "a.go"}, {Ref: "b.go", Name: "B"}}}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("out=%+v", out)
	}
}

func TestResultContractEmptyArtifactsIsNotNil(t *testing.T) {
	var f failRecorder
	out, err := contract(&f).Parse(json.RawMessage(`{"summary":"done","artifacts":[]}`))
	if err != nil || out.Artifacts == nil || len(out.Artifacts) != 0 {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}

// Every rejection fails through the adapter's constructor with the "result"
// code and the adapter's own envelope messages or the shared detail messages.
func TestResultContractRejections(t *testing.T) {
	cases := map[string]struct{ raw, message string }{
		"missing":             {``, "MISSING"},
		"oversized":           {`{"summary":"` + strings.Repeat("x", 300) + `","artifacts":[]}`, "MISSING"},
		"null":                {`null`, "MISSING"},
		"not an object":       {`["summary"]`, "MISSING"},
		"duplicate key":       {`{"summary":"a","summary":"b","artifacts":[]}`, "MISSING"},
		"trailing value":      {`{"summary":"a","artifacts":[]} {}`, "MISSING"},
		"extra field":         {`{"summary":"a","artifacts":[],"usage":1}`, "FIELDS"},
		"no artifacts":        {`{"summary":"a"}`, "FIELDS"},
		"null summary":        {`{"summary":null,"artifacts":[]}`, "final summary must be a nonempty string"},
		"blank summary":       {`{"summary":"  ","artifacts":[]}`, "final summary must be a nonempty string"},
		"numeric summary":     {`{"summary":1,"artifacts":[]}`, "final summary must be a nonempty string"},
		"artifacts object":    {`{"summary":"a","artifacts":{}}`, "final artifacts must be an array"},
		"artifact not object": {`{"summary":"a","artifacts":["a.go"]}`, "artifact requires ref and optional name"},
		"artifact extra key":  {`{"summary":"a","artifacts":[{"ref":"a.go","kind":"file"}]}`, "artifact requires ref and optional name"},
		"artifact no ref":     {`{"summary":"a","artifacts":[{"name":"a"}]}`, "artifact requires ref and optional name"},
		"blank ref":           {`{"summary":"a","artifacts":[{"ref":" "}]}`, "artifact reference must be nonempty"},
		"numeric name":        {`{"summary":"a","artifacts":[{"ref":"a.go","name":1}]}`, "artifact name must be a string"},
		"null name":           {`{"summary":"a","artifacts":[{"ref":"a.go","name":null}]}`, "artifact name must be a string"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var f failRecorder
			_, err := contract(&f).Parse(json.RawMessage(tc.raw))
			var execErr *agent.ExecutionError
			if !errors.As(err, &execErr) || execErr.Kind != "test_result" || f.code != "result" || f.message != tc.message {
				t.Fatalf("err=%v code=%q message=%q, want %q", err, f.code, f.message, tc.message)
			}
		})
	}
}
