package runexport_test

import (
	"bytes"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// roadmap: F3.10-AC2
func TestExportRequiresJSONUsagePort(t *testing.T) {
	unknown := mustBuild(t, acceptedAgentRun(usageEvent("ag", "a1", "usage", `{}`)))
	for _, kind := range []string{"string", "artifact_ref", "number", "boolean"} {
		t.Run(kind, func(t *testing.T) {
			// A non-JSON port can carry text that looks like provider metadata.
			event := usageEvent("ag", "a1", "usage", `{"input_tokens":0,"provider_cost":"0.02","model_name":"private"}`)
			payload := event.Payload.(events.ValueRecordedPayload)
			payload.Type = kind
			event.Payload = payload
			got := mustBuild(t, acceptedAgentRun(event))
			if !bytes.Equal(render(t, jsonWriter, got), render(t, jsonWriter, unknown)) {
				t.Error("JSON should omit usage")
			}
			if !bytes.Equal(render(t, csvWriter, got), render(t, csvWriter, unknown)) {
				t.Error("CSV should leave usage cells empty")
			}
		})
	}
}
