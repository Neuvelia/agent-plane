package permissions

import (
	"errors"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// roadmap: F3.9-AC1
func TestCheckResumedModeRefusesOnlyAWeakerMode(t *testing.T) {
	enforced := []events.Event{{Payload: events.PolicyEvaluatedPayload{Mode: events.PolicyModeEnforce}}}
	audited := []events.Event{{Payload: events.PolicyEvaluatedPayload{Mode: events.PolicyModeAudit}}}
	plain := &graph.Definition{}
	for _, c := range []struct {
		name   string
		log    []events.Event
		runner graph.PolicyMode
		want   error
	}{
		{"enforced then audit", enforced, graph.PolicyModeAudit, ErrWeakerPolicy},
		{"enforced then nothing", enforced, "", ErrWeakerPolicy},
		{"enforced then enforce", enforced, graph.PolicyModeEnforce, nil},
		{"audited then audit", audited, graph.PolicyModeAudit, nil},
		{"audited then enforce", audited, graph.PolicyModeEnforce, nil},
		{"no evaluation", nil, graph.PolicyModeAudit, nil},
	} {
		if err := CheckResumedMode(c.log, plain, c.runner); !errors.Is(err, c.want) {
			t.Fatalf("%s: %v", c.name, err)
		}
	}
}
