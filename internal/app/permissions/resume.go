package permissions

import (
	"errors"
	"fmt"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// ErrWeakerPolicy refuses a resume that would run in a weaker policy mode than
// the log records.
var ErrWeakerPolicy = errors.New("the run was evaluated in enforce mode and this resume would only audit; the launch manifest does not match the log")

// CheckResumedMode returns ErrWeakerPolicy when log holds a policy_evaluated in
// enforce mode and the effective mode of runner over definition is weaker
// (F3.3 FR4). The launch manifest is untrusted, and the log is the second
// witness of the mode. A log without such an event cannot show a change.
func CheckResumedMode(log []events.Event, definition *graph.Definition, runner graph.PolicyMode) error {
	policy, err := graph.ReadGraphPolicy(definition.Policy)
	if err != nil {
		return fmt.Errorf("read graph policy: %w", err)
	}
	if graph.EffectiveMode(runner, policy.Mode) == graph.PolicyModeEnforce {
		return nil
	}
	for _, e := range log {
		if evaluated, ok := e.Payload.(events.PolicyEvaluatedPayload); ok && evaluated.Mode == events.PolicyModeEnforce {
			return ErrWeakerPolicy
		}
	}
	return nil
}
