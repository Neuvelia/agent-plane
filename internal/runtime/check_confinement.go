package runtime

import (
	"context"
	"errors"
	"fmt"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// A loop's test_command Gate with confinement: required (F3.9f, ADR-0068) runs
// held to fixed limits or not at all. Preflight asks the executor whether this
// machine can hold it, before run_started; the executor's Gate applies the
// limits to every run of the check: baseline, golden proof and attempts.

const (
	// CodeConfinementFailed is the node's diagnostic code when the limits could
	// not be applied at the start of its check.
	CodeConfinementFailed = "E_CONFINEMENT_FAILED"

	// CheckCleanupNote ends the reason of a confined check whose private
	// directory could not be removed. It is no part of what two failures are
	// compared by.
	CheckCleanupNote = "; private directory: not removed"

	codeConfinementUnavailable = "E_CONFINEMENT_UNAVAILABLE"
	codeNoLocalhost            = "W_CONFINEMENT_LOCALHOST"
)

// CheckConfinement is what this machine can do for one confined check.
type CheckConfinement struct {
	// Root is the check's cwd, absolute and without symbolic links.
	Root string
	// Localhost says that the check can have a localhost of its own.
	Localhost bool
}

// CheckConfiner is an optional capability of an Executor: it holds a loop's
// test_command Gate to confinement: required. An executor without it, or one
// that is not an ObservedExecutor, fails such a run in preflight.
type CheckConfiner interface {
	// PreflightCheckConfinement does for the check that runs in cwd what a
	// launch does, up to the command. It starts nothing of the graph. An error
	// names the missing element, is safe to show and stops the run.
	PreflightCheckConfinement(ctx context.Context, cwd string) (CheckConfinement, error)
}

// checkConfinements is what preflight established for the confined checks.
type checkConfinements struct {
	// roots holds the resolved cwd of each node's check.
	roots    map[string]string
	warnings []graph.Diagnostic
}

// preflightCheckConfinement asks about every node of definition whose check
// asks to be confined, in ID order. A cancelled run is left to record its
// cancel: a check it still starts is confined or does not start.
func preflightCheckConfinement(ctx context.Context, definition *graph.Definition, executor Executor) (checkConfinements, error) {
	checks := checkConfinements{roots: map[string]string{}}
	for _, id := range sortedDefinitionIDs(definition) {
		loop := definition.Nodes[id].Loop
		if !loop.CheckConfinementRequired() {
			continue
		}
		answer, err := askConfinement(ctx, executor, configText(loop.Gate.Config, "cwd"))
		if ctx.Err() != nil {
			return checks, nil
		}
		if err != nil {
			return checks, confinementUnavailable(definition.ID, id, err)
		}
		checks.roots[id] = answer.Root
		if !answer.Localhost {
			checks.warnings = append(checks.warnings, noLocalhost(definition.ID, id))
		}
	}
	return checks, nil
}

func askConfinement(ctx context.Context, executor Executor, cwd string) (CheckConfinement, error) {
	confiner, ok := executor.(CheckConfiner)
	if _, observed := executor.(ObservedExecutor); !ok || !observed {
		return CheckConfinement{}, errors.New("this runner cannot confine a check")
	}
	return confiner.PreflightCheckConfinement(ctx, cwd)
}

func confinementLocation(node string) graph.DiagnosticLocation {
	return graph.DiagnosticLocation{NodeID: node, Path: "nodes." + node + ".loop.gate.config." + graph.GateConfinementKey}
}

func confinementUnavailable(graphID, node string, err error) error {
	return &run.PreflightError{Diagnostics: graph.ValidationResult{Diagnostics: []graph.Diagnostic{{
		Severity: graph.SeverityError, Code: codeConfinementUnavailable, GraphID: graphID, Location: confinementLocation(node),
		Message:    fmt.Sprintf("node %q: its check cannot be held to confinement: required: %v", node, err),
		Suggestion: "run on Linux 6.2 or newer with Landlock and unprivileged user namespaces, with HOME set, a cwd outside the credential locations and the runner's TMPDIR outside that cwd",
	}}}}
}

func noLocalhost(graphID, node string) graph.Diagnostic {
	return graph.Diagnostic{
		Severity: graph.SeverityWarning, Code: codeNoLocalhost, GraphID: graphID, Location: confinementLocation(node),
		Message:    fmt.Sprintf("node %q: its confined check runs with localhost: unavailable", node),
		Suggestion: "a test that starts a local server fails on this machine; the network limit holds",
	}
}

// announce shows what preflight found, as its last step before run_started.
func (p runPreparation) announce(options Options) error {
	if err := p.policy.announce(options.Policy.Report); err != nil {
		return err
	}
	if len(p.checks.warnings) == 0 || options.PreflightWarnings == nil {
		return nil
	}
	if err := options.PreflightWarnings(p.checks.warnings); err != nil {
		return fmt.Errorf("show preflight warnings: %w", err)
	}
	return nil
}

// checkRootFor is the resolved directory of the node's confined check, when
// node is that Gate in the directory the graph names. A Gate moved into a
// worktree names its directory itself.
func (m *runMachine) checkRootFor(id string, node graph.NodeDefinition) string {
	loop := m.definition.Nodes[id].Loop
	if node.Type != nodeTypeGate || loop == nil || configText(node.Config, "cwd") != configText(loop.Gate.Config, "cwd") {
		return ""
	}
	return m.checkRoots[id]
}

// unconfinedStart reports a check that could not be confined.
func unconfinedStart(err error) bool {
	var coded interface{ DiagnosticCode() string }
	return errors.As(err, &coded) && coded.DiagnosticCode() == CodeConfinementFailed
}
