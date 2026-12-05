package graph

import (
	"encoding/json"
	"strings"
	"testing"
)

// selectingDefinition binds the json output of p to the number input of c
// through pointer, at the given schema version.
func selectingDefinition(version SchemaVersion, fromType, toType ValueType, pointer string) *Definition {
	return &Definition{
		SchemaVersion: version, ID: "select",
		Inputs: map[string]InputDefinition{},
		Nodes: map[string]NodeDefinition{
			"p": {Type: "shell", Outputs: map[string]PortDefinition{"report": {Type: fromType, Required: true}}},
			"c": {Type: "shell", Inputs: map[string]PortDefinition{"count": {Type: toType, Required: true}}},
		},
		Edges:   []EdgeDefinition{{From: "p.outputs.report", To: "c.inputs.count", Select: pointer}},
		Outputs: map[string]OutputDefinition{},
	}
}

func codes(result ValidationResult) []string {
	var out []string
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Severity == SeverityError {
			out = append(out, diagnostic.Code)
		}
	}
	return out
}

// roadmap: F2.3b-AC2
func TestSelectInSchemaV0FailsNamingTheFieldAndVersion(t *testing.T) {
	result := Validate(selectingDefinition(SchemaVersionV0, ValueTypeJSON, ValueTypeNumber, "/result/count"))
	if got := codes(result); len(got) != 1 || got[0] != "E_BINDING_SELECT_SCHEMA_VERSION" {
		t.Fatalf("codes = %v", got)
	}
	diagnostic := result.Diagnostics[0]
	if !strings.Contains(diagnostic.Message, "edges[0].select") || !strings.Contains(diagnostic.Message, "schema_version 1") || *diagnostic.Location.EdgeIndex != 0 {
		t.Fatalf("diagnostic = %+v", diagnostic)
	}
}

// roadmap: F2.3b-AC4
func TestSelectSourceAndTargetTypesAreChecked(t *testing.T) {
	cases := []struct {
		from, to ValueType
		code     string
	}{
		{ValueTypeString, ValueTypeString, "E_BINDING_SELECT_SOURCE_TYPE"},
		{ValueTypeJSON, ValueTypeArtifactRef, "E_BINDING_SELECT_TARGET_TYPE"},
	}
	for _, c := range cases {
		// As with E_BINDING_TYPE_MISMATCH, a refused binding provides nothing,
		// so the required target is also reported unbound.
		result := Validate(selectingDefinition(SchemaVersionV1, c.from, c.to, "/n"))
		got := codes(result)
		if len(got) != 2 || got[0] != c.code || got[1] != "E_REQUIRED_INPUT_UNBOUND" || *result.Diagnostics[0].Location.EdgeIndex != 0 {
			t.Errorf("%s -> %s: codes = %v", c.from, c.to, got)
		}
	}
	for _, target := range []ValueType{ValueTypeString, ValueTypeNumber, ValueTypeBoolean, ValueTypeJSON} {
		if result := Validate(selectingDefinition(SchemaVersionV1, ValueTypeJSON, target, "/n")); !result.Valid() {
			t.Errorf("json -> %s must be valid: %v", target, codes(result))
		}
	}
}

func TestSelectPointerGrammarIsValidated(t *testing.T) {
	result := Validate(selectingDefinition(SchemaVersionV1, ValueTypeJSON, ValueTypeNumber, "count"))
	if got := codes(result); len(got) != 1 || got[0] != "E_BINDING_SELECT_INVALID" {
		t.Fatalf("codes = %v (an invalid pointer still provides the input, so no unbound error)", got)
	}
}

func TestGraphInputBindingSelectIsValidated(t *testing.T) {
	definition := &Definition{
		SchemaVersion: SchemaVersionV0, ID: "select",
		Inputs: map[string]InputDefinition{"config": {Type: ValueTypeJSON, Required: true}},
		Nodes:  map[string]NodeDefinition{"c": {Type: "shell", Inputs: map[string]PortDefinition{"name": {Type: ValueTypeString, Required: true}}}},
		Edges:  []EdgeDefinition{},
		GraphInputBindings: []GraphInputBindingDefinition{
			{From: "inputs.config", To: "c.inputs.name", Select: "/name"},
		},
		Outputs: map[string]OutputDefinition{},
	}
	if got := codes(Validate(definition)); len(got) != 1 || got[0] != "E_BINDING_SELECT_SCHEMA_VERSION" {
		t.Fatalf("v0 codes = %v", got)
	}
	definition.SchemaVersion = SchemaVersionV1
	if result := Validate(definition); !result.Valid() {
		t.Fatalf("v1 codes = %v", codes(result))
	}
}

func resolveSelected(t *testing.T, toType ValueType, pointer, report string) (map[string]Value, ValidationResult) {
	t.Helper()
	plan, result := CompileBindings(selectingDefinition(SchemaVersionV1, ValueTypeJSON, toType, pointer))
	if !result.Valid() {
		t.Fatalf("compile: %v", codes(result))
	}
	source, err := NewJSONValue(json.RawMessage(report))
	if err != nil {
		t.Fatal(err)
	}
	return plan.ResolveNodeInputs("c", nil, map[string]map[string]Value{"p": {"report": source}})
}

// roadmap: F2.3b-AC3
func TestSelectDeliversTheSelectedNumber(t *testing.T) {
	inputs, result := resolveSelected(t, ValueTypeNumber, "/result/count", `{"result": {"count": 42}}`)
	if !result.Valid() {
		t.Fatalf("resolve: %v", result.Diagnostics)
	}
	if number, ok := inputs["count"].AsNumber(); !ok || number != "42" {
		t.Fatalf("count = %q %v", number, ok)
	}
}

// roadmap: F2.3b-AC5
func TestSelectMissingPathIsABindingErrorNamingEdgeAndPointer(t *testing.T) {
	inputs, result := resolveSelected(t, ValueTypeNumber, "/result/count", `{"result": {}}`)
	if inputs != nil || len(result.Diagnostics) != 1 {
		t.Fatalf("resolve = %v, %v", inputs, result.Diagnostics)
	}
	diagnostic := result.Diagnostics[0]
	if diagnostic.Code != "E_BINDING_SELECT_NOT_FOUND" || *diagnostic.Location.EdgeIndex != 0 || !strings.Contains(diagnostic.Message, `"/result/count"`) {
		t.Fatalf("diagnostic = %+v", diagnostic)
	}
	if !strings.Contains(diagnostic.Message, `"/result" holds an object`) {
		t.Fatalf("the message must name where the path stopped and what it found: %s", diagnostic.Message)
	}
}

func TestSelectMissingPathNamesTheObservedKindWithoutTheValue(t *testing.T) {
	cases := map[string]string{
		`{"result": "secret-text"}`: `"/result" holds a string`,
		`{"result": [1]}`:           `"/result" holds an array`,
		`{"result": null}`:          `"/result" holds null`,
		`[1, 2]`:                    `the source value is an array`,
	}
	for report, want := range cases {
		_, result := resolveSelected(t, ValueTypeNumber, "/result/count", report)
		message := result.Diagnostics[0].Message
		if !strings.Contains(message, want) || strings.Contains(message, "secret-text") {
			t.Errorf("%s: message = %s, want %q and no value text", report, message, want)
		}
	}
}

// roadmap: F2.3b-AC6
func TestSelectTypeMismatchNamesObservedAndExpectedTypes(t *testing.T) {
	inputs, result := resolveSelected(t, ValueTypeNumber, "/result/count", `{"result": {"count": "42"}}`)
	if inputs != nil || len(result.Diagnostics) != 1 {
		t.Fatalf("resolve = %v, %v", inputs, result.Diagnostics)
	}
	diagnostic := result.Diagnostics[0]
	if diagnostic.Code != "E_BINDING_SELECT_TYPE_MISMATCH" || !strings.Contains(diagnostic.Message, "found string") || !strings.Contains(diagnostic.Message, "expects number") {
		t.Fatalf("diagnostic = %+v", diagnostic)
	}
}

func TestSelectedInputsListsOnlySelectingBindings(t *testing.T) {
	definition := selectingDefinition(SchemaVersionV1, ValueTypeJSON, ValueTypeNumber, "/n")
	definition.Nodes["c"].Inputs["whole"] = PortDefinition{Type: ValueTypeJSON}
	definition.Edges = append(definition.Edges, EdgeDefinition{From: "p.outputs.report", To: "c.inputs.whole"})
	plan, result := CompileBindings(definition)
	if !result.Valid() {
		t.Fatal(codes(result))
	}
	got := plan.SelectedInputs("c")
	if len(got) != 1 || got[0] != (SelectedInput{InputID: "count", Select: "/n"}) {
		t.Fatalf("SelectedInputs = %+v", got)
	}
}
