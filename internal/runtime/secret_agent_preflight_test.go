package runtime

import (
	"context"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

const loginCanary = "sk-fake-Canary0Login9Value"

// loginReceiver is a hand-written executor whose adapters accept the variables
// listed under their name.
type loginReceiver struct {
	receiverExecutor
	accepts map[string]string
}

func (e *loginReceiver) ReceivesSecret(node graph.NodeDefinition, variable string) bool {
	adapter, _ := node.Config["adapter"].(string)
	return e.accepts[adapter] == variable
}

func (*loginReceiver) ValidateNodeConfig(string, graph.NodeDefinition) error { return nil }

func (*loginReceiver) PreflightNode(context.Context, string, graph.NodeDefinition) error { return nil }

func (e *loginReceiver) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, _ ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	out, err := e.ExecuteNode(ctx, id, n, in)
	return out, nil, err
}

func newLoginReceiver() *loginReceiver {
	return &loginReceiver{accepts: map[string]string{"cheap": "CHEAP_KEY", "strong": "STRONG_KEY"}}
}

func loginDefinition(node graph.NodeDefinition) *graph.Definition {
	def := definition(map[string]graph.NodeDefinition{"work": node})
	def.Secrets = map[string]graph.SecretDefinition{"login": {SecretRef: "env/WORK_LOGIN"}}
	return def
}

func loginNode(adapter, variable string) graph.NodeDefinition {
	return graph.NodeDefinition{Type: "agent", Config: graph.NodeConfig{
		"adapter": adapter, "workspace": "/work", "task": "fix",
		"secret_env": map[string]any{variable: "login"},
	}}
}

// tieredLoginNode is a loop over the adapters "cheap" then "strong".
func tieredLoginNode(variable string) graph.NodeDefinition {
	node := loginNode("", variable)
	delete(node.Config, "adapter")
	node.Config["allowed_paths"] = []any{"src"}
	node.Outputs = map[string]graph.PortDefinition{"raw_metadata": {Type: graph.ValueTypeJSON, Required: true}}
	node.Loop = &graph.LoopDefinition{
		MaxAttempts: 2,
		Tiers:       []graph.LoopTier{{Adapter: "cheap", Attempts: 1}, {Adapter: "strong", Attempts: 1}},
		Gate: graph.LoopGateDefinition{
			Inputs: map[string]graph.PortDefinition{"candidate": {Type: graph.ValueTypeJSON, Required: true}},
			Config: graph.NodeConfig{"check_id": "quality", "kind": "json_predicate", "input": "candidate", "field": []any{"ok"}, "operator": "eq", "expected": true},
		},
		Bindings: []graph.LoopBinding{{From: "candidate.outputs.raw_metadata", To: "gate.inputs.candidate"}},
	}
	return node
}

// roadmap: F3.8-AC5
func TestPreflightAgentVariableNotAccepted(t *testing.T) {
	cases := map[string]graph.NodeDefinition{
		"another adapter's variable": loginNode("cheap", "STRONG_KEY"),
		"adapter accepting nothing":  loginNode("codex", "CHEAP_KEY"),
		"no tier accepts it":         tieredLoginNode("OTHER_KEY"),
	}
	for name, node := range cases {
		t.Run(name, func(t *testing.T) {
			resolver := &fakeResolver{values: map[string]string{"env/WORK_LOGIN": loginCanary}}
			diagnostics := requireSecretPreflightFailure(t, loginDefinition(node), newLoginReceiver(), resolver, "secret_delivery_unsupported")
			d := diagnostics[0]
			if d.Location.NodeID != "work" || !strings.Contains(d.Message, `"login" as variable `) || strings.Contains(d.Message, "codex") {
				t.Errorf("diagnostic = %+v", d)
			}
			if resolver.callCount() != 0 {
				t.Errorf("%d secrets were read", resolver.callCount())
			}
		})
	}
}

// roadmap: F3.8-AC5
func TestPreflightAgentVariableOutsideTheGrammarIsNotShown(t *testing.T) {
	resolver := &fakeResolver{}
	diagnostics := requireSecretPreflightFailure(t, loginDefinition(loginNode("codex", "odd name")), newLoginReceiver(), resolver, "secret_delivery_unsupported")
	if strings.Contains(diagnostics[0].Message, "odd name") {
		t.Errorf("message = %q", diagnostics[0].Message)
	}
}

// roadmap: F3.8-AC5
func TestPreflightAgentVariableAcceptedByOneTier(t *testing.T) {
	for _, variable := range []string{"CHEAP_KEY", "STRONG_KEY"} {
		resolver := &fakeResolver{values: map[string]string{"env/WORK_LOGIN": loginCanary}}
		sink := &persisted{}
		_, err := preflightRun(context.Background(), loginDefinition(tieredLoginNode(variable)), nil, newLoginReceiver(), sink.options(resolver))
		if err != nil || resolver.callCount() != 1 {
			t.Errorf("%s: err=%v reads=%d", variable, err, resolver.callCount())
		}
	}
}
