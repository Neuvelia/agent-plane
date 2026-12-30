package runtime

import (
	"fmt"
	"sort"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// codeAgentOutputSecret fails an Agent node whose output holds a secret it was
// assigned (F3.8 requirement 21, ADR-0099).
const codeAgentOutputSecret = "agent_output_holds_secret"

// secretOutputStep is what a person can do about such an output.
const secretOutputStep = "Replace the key if the output was shown anywhere, tell the agent not to repeat its key, then run the graph again; a short or common value can also match ordinary text"

// secretOutputError says which output holds which secret. It carries names
// only, never a value or a part of one.
type secretOutputError struct{ port, secret, variable string }

func (e secretOutputError) Error() string {
	output := "the name of an output"
	if e.port != "" {
		output = fmt.Sprintf("output %q", graph.ShownName(e.port))
	}
	assigned := "a variable"
	if secrets.ValidEnvIdentifier(e.variable) {
		assigned = "variable " + e.variable
	}
	return fmt.Sprintf("%s holds the value of secret %q, assigned as %s; the output is not accepted. %s", output, graph.ShownName(e.secret), assigned, secretOutputStep)
}

// DiagnosticCode is what node_finished carries.
func (secretOutputError) DiagnosticCode() string { return codeAgentOutputSecret }

// checkAgentOutputs fails a successful attempt of an Agent node whose outputs
// spell the value of a secret the node is assigned. It runs in the worker
// before anything reads the outputs: the loop's Gate, acceptance and every
// consumer, so the flow rule may let such an Agent feed another one. Every
// grant of the node counts, also one the adapter of this tier did not receive.
// The attempt ends the node: it has no Check Result, so no retry follows.
func (m *runMachine) checkAgentOutputs(id string, node graph.NodeDefinition, work completedNode) completedNode {
	if work.err != nil || work.blocked != nil || m.definition.Nodes[id].Type != nodeTypeAgent {
		return work
	}
	if err := findSecretInOutputs(m.secretEnvFor(id, node), work.outputs); err != nil {
		work.err, work.outputs = err, nil
	}
	return work
}

// findSecretInOutputs reports the first granted variable, in Env order, whose
// value an output spells. A value is searched exactly as results are redacted:
// the forms of secrets.Forms, and the decoded strings and keys of a JSON
// document. The whole value of a port is searched, whatever a consumer selects.
func findSecretInOutputs(env secrets.Env, outputs map[string]graph.Value) error {
	for _, variable := range env.Names() {
		granted := env.Select(func(name string) bool { return name == variable })
		for _, target := range granted.Targets() {
			template, err := newRedactionSet(nil, []resolvedSecret{{name: target.Name(), value: target.Value().Reveal()}})
			if err != nil {
				return err // fail closed: an output that cannot be searched is not accepted
			}
			if port, found := spellingOutput(newResultRedactor(template), outputs); found {
				return secretOutputError{port: port, secret: target.Name(), variable: variable}
			}
		}
	}
	return nil
}

// spellingOutput returns the first output, by name, whose name or value redactor
// would change. The port is empty when the name itself spells the value.
func spellingOutput(redactor *resultRedactor, outputs map[string]graph.Value) (string, bool) {
	names := make([]string, 0, len(outputs))
	for name := range outputs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if redactor.text(name) != name {
			return "", true
		}
		if _, outcome := redactor.value(outputs[name]); outcome != valueUnchanged {
			return name, true
		}
	}
	return "", false
}
