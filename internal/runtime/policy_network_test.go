package runtime_test

import (
	"context"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// launchSpy records the launcher rules the runtime hands a Shell node.
type launchSpy struct {
	launchRunner
	got *[]runtime.LaunchRestrictions
}

func (s launchSpy) ExecuteNodeObserved(_ context.Context, _ string, _ graph.NodeDefinition, _ map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	*s.got = append(*s.got, o.Launch)
	return map[string]graph.Value{}, nil, nil
}

func (s launchSpy) ExecuteNode(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value) (map[string]graph.Value, error) {
	values, _, err := s.ExecuteNodeObserved(ctx, id, n, in, runtime.ExecutionObservation{})
	return values, err
}

// The launcher gets network: off in enforce mode alone, where a namespace can
// be made; an audit run hands it nothing about the network.
//
// roadmap: F3.9-AC15
func TestNetworkOffIsHandedToTheLauncherInEnforceModeOnly(t *testing.T) {
	for name, tc := range map[string]struct {
		mode    graph.PolicyMode
		network string
		want    graph.Toggle
		state   string
	}{
		"enforce off": {graph.PolicyModeEnforce, "off", graph.ToggleOff, events.PolicyStatePrevented},
		"enforce on":  {graph.PolicyModeEnforce, "on", "", events.PolicyStateUnenforceable},
		"audit off":   {graph.PolicyModeAudit, "off", "", events.PolicyStateUnobserved},
	} {
		t.Run(name, func(t *testing.T) {
			var sink []events.Event
			var got []runtime.LaunchRestrictions
			options := launchOptions(tc.mode, &sink)
			options.Policy.Prober = fakeFacts{permissions.Facts{UserNamespaces: true}}
			options.Policy.Mechanisms = permissions.Mechanisms{ShellNetworkIsolation: true}
			options.Policy.Paths = linkedRoots{}
			def := launchGraph(map[string]graph.NodeDefinition{"a": {Type: "shell", Config: graph.NodeConfig{"command": "/bin/true", "policy": map[string]any{"network": tc.network}}}})
			result, err := runtime.Run(context.Background(), def, nil, launchSpy{got: &got}, options)
			if err != nil || result.State != run.RunSucceeded {
				t.Fatalf("run = %v, %v", result.State, err)
			}
			if len(got) != 1 || got[0].Enforce.Network != tc.want || got[0].Record.Network != "" {
				t.Fatalf("launch = %+v, want enforced network %q", got, tc.want)
			}
			for _, permission := range policyEvents(t, sink)["a"].Permissions {
				if permission.Name == events.PolicyPermissionNetwork && (permission.State != tc.state || permission.Applied != (tc.want == graph.ToggleOff)) {
					t.Errorf("network = %+v, want %s", permission, tc.state)
				}
			}
		})
	}
}
