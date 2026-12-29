package runtime_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// F3.3 T5: a value can be a secret for the resuming process only. The recorded
// request is shown with it masked; the event is not rewritten.
func TestResumeMasksTheRecordedRequestItShows(t *testing.T) {
	c := liveRun(t, approvalGraph()).until(t, events.ApprovalRequested, "ask")
	recorded := ofType(c.log, events.ApprovalRequested, "ask")[0].Payload.(events.ApprovalRequestedPayload)
	before := recorded
	before.Context = slices.Clone(recorded.Context)
	value := recorded.Context[0].Value
	provider, log := &deciders{}, &failingLog{}
	options := baseOptions(log, c.values)
	options.Decisions, options.LogRedactions = provider, []string{"ship", value}
	r := c.resumption(t, c.facts(), resume.Selection{Retry: uncertainNodes(t, c)})
	if _, err := runtime.Resume(context.Background(), c.definition, r, &scripted{}, options); err != nil {
		t.Fatal(err)
	}
	if len(provider.asked) != 1 {
		t.Fatalf("asked %+v", provider.asked)
	}
	shown := provider.asked[0]
	if strings.Contains(shown.Prompt, "ship") || shown.Prompt == "" || strings.Contains(shown.Context[0].Value, value) {
		t.Errorf("shown %q %+v", shown.Prompt, shown.Context)
	}
	if !reflect.DeepEqual(recorded, before) || len(ofType(log.accepted, events.ApprovalRequested, "ask")) != 0 {
		t.Errorf("the recorded request changed: %+v", recorded)
	}
}
