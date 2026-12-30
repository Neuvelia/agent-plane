package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/adaptertest"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

const fakeLogin = "sk-fake-login-value"

// loginAdapter is a mock that accepts one login variable.
type loginAdapter struct {
	*adaptertest.MockAdapter
	variable string
}

func (a loginAdapter) AcceptsSecret(variable string) bool { return variable == a.variable }

func secretAgentNode(t *testing.T, env map[string]any) graph.NodeDefinition {
	t.Helper()
	node := agentGraph(t.TempDir()).Nodes["work"]
	node.Config["secret_env"] = env
	return node
}

func runSecretAgent(t *testing.T, adapter agent.AgentAdapter, node graph.NodeDefinition, granted secrets.Env) error {
	t.Helper()
	executor := agent.Executor{Adapters: map[agent.AdapterID]agent.AgentAdapter{"test-adapter": adapter}}
	inputs := map[string]graph.Value{"task": graph.NewStringValue("task")}
	_, _, err := executor.ExecuteNodeObserved(context.Background(), "work", node, inputs, runtime.ExecutionObservation{SecretEnv: granted})
	return err
}

func mockAdapter() *adaptertest.MockAdapter {
	return &adaptertest.MockAdapter{AdapterID: "test-adapter", Report: agent.CapabilityReport{Available: true}, Output: agent.AgentExecutionOutput{Summary: "done"}}
}

func twoLogins() (map[string]any, secrets.Env) {
	config := map[string]any{"FIRST_KEY": "first", "SECOND_KEY": "second"}
	return config, secrets.NewEnv([]secrets.Binding{
		{Variable: "FIRST_KEY", Secret: "first", Value: secrets.NewValue(fakeLogin)},
		{Variable: "SECOND_KEY", Secret: "second", Value: secrets.NewValue(fakeLogin + "-2")},
	})
}

// roadmap: F3.8-AC4
func TestAgentInputHoldsOnlyTheAcceptedSecret(t *testing.T) {
	config, granted := twoLogins()
	mock := mockAdapter()
	if err := runSecretAgent(t, loginAdapter{mock, "SECOND_KEY"}, secretAgentNode(t, config), granted); err != nil {
		t.Fatal(err)
	}
	input, _ := mock.LastInput()
	if got := input.SecretEnv.Names(); !reflect.DeepEqual(got, []string{"SECOND_KEY"}) {
		t.Fatalf("delivered = %v", got)
	}
	encoded, err := json.Marshal(input)
	if err != nil || strings.Contains(string(encoded), fakeLogin) || strings.Contains(string(encoded), "SECOND_KEY") {
		t.Fatalf("serialized input = %s, %v", encoded, err)
	}
}

// roadmap: F3.8-AC5
func TestAgentAdapterWithoutTheCapabilityReceivesNothing(t *testing.T) {
	config, granted := twoLogins()
	mock := mockAdapter()
	if err := runSecretAgent(t, mock, secretAgentNode(t, config), granted); err != nil {
		t.Fatal(err)
	}
	if input, _ := mock.LastInput(); len(input.SecretEnv.Names()) != 0 {
		t.Fatalf("delivered = %v", input.SecretEnv.Names())
	}
}

// roadmap: F3.8-AC4
func TestAgentDoesNotStartWithoutEveryGrant(t *testing.T) {
	config, _ := twoLogins()
	partial := secrets.NewEnv([]secrets.Binding{{Variable: "SECOND_KEY", Secret: "second", Value: secrets.NewValue(fakeLogin)}})
	for name, granted := range map[string]secrets.Env{"none": {}, "one of two": partial} {
		mock := mockAdapter()
		err := runSecretAgent(t, loginAdapter{mock, "SECOND_KEY"}, secretAgentNode(t, config), granted)
		var typed *agent.ExecutionError
		if !errors.As(err, &typed) || typed.Kind != agent.ErrorInvalidInput || strings.Contains(err.Error(), fakeLogin) {
			t.Errorf("%s: err = %v", name, err)
		}
		if _, called := mock.LastInput(); called {
			t.Errorf("%s: the agent started", name)
		}
	}
}

// roadmap: F3.8-AC5
func TestExecutorAcceptsSecretOnlyForTheNodesRegisteredAdapter(t *testing.T) {
	executor := agent.Executor{Adapters: map[agent.AdapterID]agent.AgentAdapter{"test-adapter": loginAdapter{mockAdapter(), "LOGIN_KEY"}}}
	node := secretAgentNode(t, map[string]any{"LOGIN_KEY": "login"})
	if !executor.AcceptsSecret(node, "LOGIN_KEY") || executor.AcceptsSecret(node, "login_key") {
		t.Fatal("the adapter's own answer must decide")
	}
	node.Config["adapter"] = "absent"
	if executor.AcceptsSecret(node, "LOGIN_KEY") {
		t.Fatal("an unregistered adapter accepts nothing")
	}
}

// roadmap: F3.8-AC5
func TestExecutorAcceptsNoSecretForAnAdapterUnderAnotherID(t *testing.T) {
	executor := agent.Executor{Adapters: map[agent.AdapterID]agent.AgentAdapter{"other": loginAdapter{mockAdapter(), "LOGIN_KEY"}}}
	node := secretAgentNode(t, map[string]any{"LOGIN_KEY": "login"})
	node.Config["adapter"] = "other"
	if executor.AcceptsSecret(node, "LOGIN_KEY") {
		t.Fatal("the registered adapter has another id than the node names")
	}
}

// roadmap: F3.8-AC4
func TestAgentInputHoldsNoGrantTheNodeDoesNotAssign(t *testing.T) {
	_, granted := twoLogins()
	mock := mockAdapter()
	node := secretAgentNode(t, map[string]any{"FIRST_KEY": "first"})
	if err := runSecretAgent(t, loginAdapter{mock, "SECOND_KEY"}, node, granted); err != nil {
		t.Fatal(err)
	}
	if input, _ := mock.LastInput(); len(input.SecretEnv.Names()) != 0 {
		t.Fatalf("delivered = %v", input.SecretEnv.Names())
	}
}

func TestAgentSecretEnvConfigIsCheckedWithoutQuotingIt(t *testing.T) {
	const pasted = "LOGIN=sk-fake-pasted"
	for name, config := range map[string]any{
		"not a mapping":    []any{"login"},
		"not a string":     map[string]any{"LOGIN_KEY": 7},
		"bad variable":     map[string]any{pasted: "login"},
		"bad secret name":  map[string]any{"LOGIN_KEY": pasted},
		"duplicate":        map[string]any{"LOGIN_KEY": "login", "login_key": "login"},
		"environment_refs": map[string]any{"api_token": "login"},
	} {
		node := agentGraph(t.TempDir()).Nodes["work"]
		node.Config["environment_refs"] = []any{"API_TOKEN"}
		node.Config["secret_env"] = config
		err := (agent.Executor{}).ValidateNodeConfig("work", node)
		if err == nil || strings.Contains(err.Error(), "sk-fake") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
