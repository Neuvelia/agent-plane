package events

import (
	"encoding/json"
	"strings"
	"testing"
)

func selectedValue(text string) ValueRecordedPayload {
	return ValueRecordedPayload{NodeRunID: "nr", Port: "count", Type: "number", SizeBytes: int64(len(text)), SHA256: digest(text), Value: textPtr(text), Select: "/result/count"}
}

// roadmap: F2.3b-AC10
func TestSelectedValueRoundTripsInSchema16(t *testing.T) {
	original := valueEvent(SchemaSelectedValue, "consume", "nr", "", selectedValue("42"))
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Event
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("%s: %v", data, err)
	}
	if got := decoded.Payload.(ValueRecordedPayload); got.Select != "/result/count" || *got.Value != "42" {
		t.Fatalf("decoded = %+v", got)
	}
	plain, _ := json.Marshal(valueEvent(SchemaSelectedValue, "work", "nr", "a", outputValue("x")))
	if strings.Contains(string(plain), `"select"`) {
		t.Fatalf("an unselected value must not carry select: %s", plain)
	}
}

func TestSelectedValueRejectsInvalidShapes(t *testing.T) {
	withPort := func(port string) ValueRecordedPayload { p := selectedValue("42"); p.Port = port; return p }
	withSelect := func(pointer string) ValueRecordedPayload { p := selectedValue("42"); p.Select = pointer; return p }
	artifact := selectedValue("a")
	artifact.Type = "artifact_ref"
	attempt := selectedValue("42")
	attempt.AttemptID = "a"
	cases := map[string]Event{
		"older schema":   valueEvent(SchemaSelectedValue-1, "consume", "nr", "", selectedValue("42")),
		"no node":        valueEvent(SchemaSelectedValue, "", "", "", withSelect("/n")),
		"attempt":        valueEvent(SchemaSelectedValue, "consume", "nr", "a", attempt),
		"graph input":    valueEvent(SchemaSelectedValue, "consume", "nr", "", withPort("inputs.count")),
		"not a pointer":  valueEvent(SchemaSelectedValue, "consume", "nr", "", withSelect("count")),
		"long pointer":   valueEvent(SchemaSelectedValue, "consume", "nr", "", withSelect("/"+strings.Repeat("a", MaxSelectBytes))),
		"artifact value": valueEvent(SchemaSelectedValue, "consume", "nr", "", artifact),
	}
	for name, event := range cases {
		if err := event.Validate(); err == nil {
			t.Errorf("%s: Validate() = nil, want an error", name)
		}
	}
}
