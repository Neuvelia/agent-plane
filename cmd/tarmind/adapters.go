package main

import (
	"context"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/gate"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/shell"
	"github.com/Neuvelia/tarmind/internal/store"
)

// Composition belongs at the caller boundary, never inside the scheduler.
type nodeExecutor struct {
	agents agent.Executor
	// policy stops the process trees of Shell and Gate nodes; adapters carry
	// their own copy.
	policy proctree.Policy
	// record is the owned-process record of the run; the zero value has none.
	record processRecorders
	// localhost answers for the machine whether a check gets a localhost; nil
	// asks at every check.
	localhost func(context.Context) error
}

func (e nodeExecutor) ExecuteNode(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value) (map[string]graph.Value, error) {
	values, _, err := e.ExecuteNodeObserved(ctx, id, n, in, runtime.ExecutionObservation{})
	return values, err
}
func (e nodeExecutor) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	if n.Type == "gate" {
		return (gate.Executor{Termination: e.policy, Launcher: gateLauncher{}, Confiner: checkConfiner{}, Recorder: e.record.nodes(store.ProcessGate)}).ExecuteNodeObserved(ctx, id, n, in, o)
	}
	if n.Type == "agent" {
		return e.agents.ExecuteNodeObserved(e.record.agent(ctx, id), id, n, in, o)
	}
	values, err := (shell.Executor{Policy: e.policy, Recorder: e.record.nodes(store.ProcessShell), Confiner: kernelConfiner{}}).Run(ctx, shell.Request{NodeID: id, Node: n, Inputs: in, Observe: o.Log, Attempt: o.AttemptNumber, Secrets: o.SecretEnv, Launch: enforcedLaunch(o.Launch), Audit: auditedLaunch(o.Launch)})
	return values, nil, err
}

// gateLauncher gives a test_command Gate the Shell launcher's checks.
type gateLauncher struct{}

func (gateLauncher) Launch(ctx context.Context, command, cwd string, restrictions runtime.LaunchRestrictions) (string, error) {
	return shell.ResolveLaunch(ctx, command, cwd, enforcedLaunch(restrictions), auditedLaunch(restrictions))
}

// enforcedLaunch hands the launcher the rules the run applies (F3.9a T6a); a
// refusal comes back as an error whose *shell.LaunchRefusal the runtime reads
// through runtime.LaunchViolation.
func enforcedLaunch(restrictions runtime.LaunchRestrictions) shell.LaunchPolicy {
	return shell.LaunchPolicy{Shell: restrictions.Enforce.Shell, Commands: restrictions.Enforce.Commands, Writes: restrictions.Enforce.Writes, WritesRoot: restrictions.Enforce.WritesRoot, Network: restrictions.Enforce.Network}
}

// auditedLaunch hands the launcher the rules an audit run only records.
func auditedLaunch(restrictions runtime.LaunchRestrictions) shell.LaunchAudit {
	audit := shell.LaunchAudit{Shell: restrictions.Record.Shell, Commands: restrictions.Record.Commands}
	if restrictions.Recorded != nil {
		audit.Record = func(refusal *shell.LaunchRefusal) { restrictions.Recorded(refusal) }
	}
	return audit
}

// ReceivesSecret declares that Shell nodes read ExecutionObservation.SecretEnv,
// and that an Agent node receives the variables its registered adapter accepts
// as a login secret; a graph that assigns any other fails preflight (F3.8,
// ADR-0029, ADR-0101).
func (e nodeExecutor) ReceivesSecret(n graph.NodeDefinition, variable string) bool {
	if n.Type == "agent" {
		return e.agents.AcceptsSecret(n, variable)
	}
	return n.Type == shellNodeType
}

// EnforcesLaunch declares that Shell nodes and test_command Gates get the run's
// launcher rules (enforcedLaunch, auditedLaunch, gateLauncher; F3.9a T6a).
func (nodeExecutor) EnforcesLaunch(nodeType string) bool {
	return nodeType == shellNodeType || nodeType == "gate"
}

func (e nodeExecutor) ValidateNodeConfig(id string, n graph.NodeDefinition) error {
	if n.Type == "gate" {
		return (gate.Executor{}).ValidateNodeConfig(id, n)
	}
	if n.Type == shellNodeType {
		return (shell.Executor{}).ValidateNodeConfig(id, n)
	}
	return e.agents.ValidateNodeConfig(id, n)
}
func (e nodeExecutor) PreflightNode(ctx context.Context, id string, n graph.NodeDefinition) error {
	if n.Type == shellNodeType {
		return nil // no provider capability to detect for a local process
	}
	return e.agents.PreflightNode(ctx, id, n)
}
