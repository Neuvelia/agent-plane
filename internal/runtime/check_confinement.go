package runtime

import (
	"context"
	"errors"
	"fmt"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// A loop's test_command Gate with confinement: required (F3.9f, ADR-0068), or
// of a node whose enforced policy limits its writes or its network, runs held or
// not at all. Preflight asks the executor about it before run_started; the
// executor's Gate applies the limits to every run of the check: baseline, golden
// proof and attempts.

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

// CheckAsk is what one check asks to be held to.
type CheckAsk struct {
	// Cwd is the check's directory as the graph names it.
	Cwd string
	// Required says that the check has confinement: required, so the whole
	// profile is asked for. Without it the node's policy asks, and whether this
	// machine can hold the policy was decided with its permissions.
	Required bool
	// NoNetwork says that the check loses its network.
	NoNetwork bool
}

// CheckConfinement is what this machine can do for one confined check.
type CheckConfinement struct {
	// Root is the check's cwd, absolute and without symbolic links.
	Root string
	// Localhost says that the check can have a localhost of its own.
	Localhost bool
}

// CheckConfiner is an optional capability of an Executor: it holds a loop's
// test_command Gate to confinement: required and to the node's enforced policy.
// An executor without it, or one that is not an ObservedExecutor, fails such a
// run in preflight.
type CheckConfiner interface {
	// PreflightCheckConfinement resolves the check's cwd and, for a check with
	// confinement: required, does what a launch does, up to the command. It
	// starts nothing of the graph. An error names the missing element, is safe
	// to show and stops the run.
	PreflightCheckConfinement(ctx context.Context, ask CheckAsk) (CheckConfinement, error)
}

// checkConfinements is what preflight established for the confined checks.
type checkConfinements struct {
	// roots holds the resolved cwd of each node's check.
	roots    map[string]string
	warnings []graph.Diagnostic
}

// preflightCheckConfinement asks about every node of definition whose check is
// to be confined, in ID order: by its own key, or by the launcher rules in
// launch. A cancelled run is left to record its cancel: a check it still starts
// is confined or does not start.
func preflightCheckConfinement(ctx context.Context, definition *graph.Definition, executor Executor, launch map[string]LaunchRestrictions) (checkConfinements, error) {
	checks := checkConfinements{roots: map[string]string{}}
	for _, id := range sortedDefinitionIDs(definition) {
		ask, confined := checkAsk(definition.Nodes[id], launch[id].Enforce)
		if !confined {
			continue
		}
		answer, err := askConfinement(ctx, executor, ask)
		if ctx.Err() != nil {
			return checks, nil
		}
		if err != nil {
			return checks, confinementRefused(definition.ID, id, ask, err)
		}
		checks.roots[id] = answer.Root
		if ask.NoNetwork && !answer.Localhost {
			checks.warnings = append(checks.warnings, noLocalhost(definition.ID, id, ask))
		}
	}
	return checks, nil
}

// checkAsk is what the node's test_command Gate asks for, when it asks for
// anything.
func checkAsk(node graph.NodeDefinition, rules LaunchRules) (CheckAsk, bool) {
	if !hasCommandGate(node) {
		return CheckAsk{}, false
	}
	required := node.Loop.CheckConfinementRequired()
	ask := CheckAsk{Cwd: configText(node.Loop.Gate.Config, "cwd"), Required: required, NoNetwork: required || rules.Network == graph.ToggleOff}
	return ask, required || rules.Confines()
}

func askConfinement(ctx context.Context, executor Executor, ask CheckAsk) (CheckConfinement, error) {
	confiner, ok := executor.(CheckConfiner)
	if !ok || !confinesChecks(executor) {
		return CheckConfinement{}, errors.New("this runner cannot confine a check")
	}
	return confiner.PreflightCheckConfinement(ctx, ask)
}

// confinementRefused is the preflight error of a check that cannot be held:
// the profile's own code, or the policy's when only the policy asked.
func confinementRefused(graphID, node string, ask CheckAsk, err error) error {
	if ask.Required {
		return confinementUnavailable(graphID, node, err)
	}
	return policyFailure(graphID, []permissions.Fault{undeliverable(node, "loop.gate",
		fmt.Sprintf("node %q: its test_command Gate cannot be held to the policy: %v", node, err))})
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

func noLocalhost(graphID, node string, ask CheckAsk) graph.Diagnostic {
	location := confinementLocation(node)
	if !ask.Required {
		location.Path = "nodes." + node + ".config.policy.network"
	}
	return graph.Diagnostic{
		Severity: graph.SeverityWarning, Code: codeNoLocalhost, GraphID: graphID, Location: location,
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
